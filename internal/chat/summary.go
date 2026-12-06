package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cougarchat/internal/provider"
	"cougarchat/internal/store"
)

// When a chat outgrows the model's context window, its older messages are
// condensed into a running summary that's sent in their place (much like
// Claude's apps do). Summaries are saved, so they're made only occasionally:
// a new one keeps about half the budget of recent messages, leaving room for
// the chat to grow before the next one is needed.

// histMsg is one message of the current branch, ready to send.
type histMsg struct {
	src *store.Message
	msg provider.Message
}

// summarizeFunc condenses the previous summary (may be empty) and the given
// messages into an updated summary, returning it and the model that wrote it.
type summarizeFunc func(ctx context.Context, prior string, part []histMsg) (text, model string, err error)

// contextBudget is the estimated token budget for a request: 75% of the
// window, leaving the rest for the reply and any reasoning.
func contextBudget(contextLen int) int {
	if contextLen <= 0 {
		contextLen = 32_000
	}
	return contextLen * 3 / 4
}

// estimateTokens is a rough count: ≈4 characters per token, images ≈1000.
func estimateTokens(m provider.Message) int {
	switch c := m.Content.(type) {
	case string:
		return len(c)/4 + 8
	case []provider.Part:
		n := 8
		for _, p := range c {
			if p.Type == "image_url" {
				n += 1000
			} else {
				n += len(p.Text) / 4
			}
		}
		return n
	}
	return 8
}

func sumTokens(items []histMsg) int {
	n := 0
	for _, it := range items {
		n += estimateTokens(it.msg)
	}
	return n
}

func summaryBlock(text string) string {
	return "Summary of the earlier conversation (older messages were condensed to fit your context window):\n\n" + text
}

// fitContext returns the messages to send: the system prompt, then the branch,
// with older messages replaced by a summary when the branch doesn't fit.
// saved is a new summary for the caller to store; step describes what
// happened for the user to see (nil when nothing was summarized).
func fitContext(ctx context.Context, sysText string, items []histMsg, sums []*store.Summary, contextLen int,
	summarize summarizeFunc) (msgs []provider.Message, saved *store.Summary, step *store.ToolStep) {
	budget := contextBudget(contextLen)
	build := func(summary string, rest []histMsg) []provider.Message {
		sys := sysText
		if summary != "" {
			sys += "\n\n" + summaryBlock(summary)
		}
		out := []provider.Message{{Role: "system", Content: sys}}
		room := budget - estimateTokens(out[0])
		for _, m := range trimToBudget(rest, room) {
			out = append(out, m.msg)
		}
		return out
	}
	sysTok := estimateTokens(provider.Message{Role: "system", Content: sysText})
	if sysTok+sumTokens(items) <= budget {
		return build("", items), nil, nil
	}

	start := 0
	best, prior := bestSummary(items, sums)
	if best >= 0 {
		start = best + 1
		blockTok := estimateTokens(provider.Message{Content: summaryBlock(prior)})
		if sysTok+blockTok+sumTokens(items[start:]) <= budget {
			return build(prior, items[start:]), nil, nil
		}
	}

	// Make a new summary. Keep recent messages worth about half the budget,
	// starting at a user message; summarize what's before them.
	keep := budget/2 - sysTok
	cut, acc := len(items), 0
	for i := len(items) - 1; i > start; i-- {
		e := estimateTokens(items[i].msg)
		if acc+e > keep {
			break
		}
		acc += e
		cut = i
	}
	for cut < len(items) && items[cut].msg.Role != "user" {
		cut++
	}
	if cut >= len(items) {
		// Even the latest message is big: keep just that.
		cut = len(items) - 1
	}
	if cut <= start {
		// Nothing older to condense; fall back to dropping the oldest.
		return build(prior, items[start:]), nil, nil
	}

	text, model, err := summarize(ctx, prior, items[start:cut])
	if err != nil {
		return build(prior, items[start:]), nil, &store.ToolStep{Tool: "summarize",
			Error: "Couldn't summarize earlier messages, so the oldest ones were left out for this reply."}
	}
	saved = &store.Summary{ThroughMessageID: items[cut-1].src.ID, Content: text, ModelName: model}
	return build(text, items[cut:]), saved, &store.ToolStep{Tool: "summarize", Input: model}
}

// bestSummary finds the furthest-reaching saved summary on this branch: the
// index of the last message it covers, or -1.
func bestSummary(items []histMsg, sums []*store.Summary) (int, string) {
	index := make(map[string]int, len(items))
	for i, it := range items {
		index[it.src.ID] = i
	}
	best, prior := -1, ""
	for _, s := range sums {
		if i, ok := index[s.ThroughMessageID]; ok && i >= best {
			best, prior = i, s.Content
		}
	}
	return best, prior
}

// trimToBudget drops the oldest messages until the estimate fits budget
// tokens. The latest message is always kept, and the result never starts
// with an assistant reply.
func trimToBudget(items []histMsg, budget int) []histMsg {
	total := sumTokens(items)
	for len(items) > 1 && total > budget {
		total -= estimateTokens(items[0].msg)
		items = items[1:]
	}
	for len(items) > 1 && items[0].msg.Role == "assistant" {
		items = items[1:]
	}
	return items
}

// summaryRequest is appended as a final user turn, after the messages being
// summarized, so the request starts exactly like the model's previous one and
// providers with prompt caching can reuse it.
const summaryRequest = `[Note from the chat app, not the user] This conversation is getting too long for your context window, so the messages above will be replaced by a summary that you write now.

Write a summary of the conversation so far for your own memory, so you can continue it seamlessly. If the system prompt already contains a summary of even earlier conversation, merge it in. Keep everything you may need later: facts the user shared about themselves or their situation, their preferences and instructions, decisions and conclusions reached, names, numbers and dates, code or text being worked on (quote short important pieces exactly), and open questions or unfinished tasks. Leave out greetings and repetition.

Write in the third person ("The user…", "The assistant…"), in the language of the conversation, in at most about 700 words. Reply with the summary only.`

// summaryMaxTokens is the room left for the summary itself (and any reasoning).
const summaryMaxTokens = 2000

// summarizer condenses messages with the model that wrote the latest reply on
// this branch (prevModel), falling back to the chat's current model. After a
// switch to a smaller model, the previous one can still read the whole older
// part, and its cache is warm. The request is shaped like that model's
// previous one (same system prompt and messages, then summaryRequest).
func (s *Service) summarizer(p StartParams, sys store.SystemSettings, prevModel string, prevUsedTools bool) summarizeFunc {
	return func(ctx context.Context, prior string, part []histMsg) (string, string, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		model, useTools := p.Model, false
		if m := s.usableModelNamed(ctx, sys, prevModel); m != nil {
			model, useTools = m, prevUsedTools && m.SupportsTools
		}
		prov := s.Providers.Get(model.Provider)
		if prov == nil {
			return "", "", fmt.Errorf("unknown provider %q", model.Provider)
		}
		apiKey, err := s.APIKey(ctx, model.Provider)
		if err != nil {
			return "", "", err
		}

		sysText := s.systemPrompt(p, sys, useTools, nil)
		if prior != "" {
			sysText += "\n\n" + summaryBlock(prior)
		}
		// Older images were already sent as text placeholders, so render
		// them that way; it also suits models that can't see images.
		var msgs []histMsg
		for _, it := range part {
			m := it.msg
			if it.src.Role == "user" {
				m = s.userMessage(it.src, it.src.Content, false, false)
			}
			msgs = append(msgs, histMsg{it.src, m})
		}
		// If the summarizing model can't read it all (it shouldn't happen,
		// but models can change), leave out the oldest messages.
		fixed := estimateTokens(provider.Message{Content: sysText}) + estimateTokens(provider.Message{Content: summaryRequest})
		msgs = trimToBudget(msgs, contextBudget(model.ContextLength)-fixed-summaryMaxTokens)

		req := []provider.Message{{Role: "system", Content: sysText}}
		for _, it := range msgs {
			req = append(req, it.msg)
		}
		req = append(req, provider.Message{Role: "user", Content: summaryRequest})
		res, err := prov.ChatStream(ctx, apiKey, provider.ChatRequest{
			Model:           model.Name,
			MaxTokens:       summaryMaxTokens,
			ReasoningEffort: model.EffortFor(""),
			Messages:        req,
		}, func(provider.Delta) {})
		if res != nil && res.Usage != nil {
			s.recordUsage(p.User.ID, &p.Assistant.ID, model, "chat", *res.Usage)
		}
		if err != nil {
			s.Log.Warn("summarizing failed", "conversation", p.Conv.ID, "model", model.Name, "err", err)
			return "", "", err
		}
		text := strings.TrimSpace(thinkRe.ReplaceAllString(res.Content, ""))
		if text == "" {
			return "", "", errors.New("the model returned an empty summary")
		}
		return text, model.Name, nil
	}
}

// usableModelNamed finds an enabled model by provider model name, or nil.
func (s *Service) usableModelNamed(ctx context.Context, sys store.SystemSettings, name string) *store.Model {
	if name == "" {
		return nil
	}
	all, err := s.Store.ListModels(ctx)
	if err != nil {
		return nil
	}
	for _, m := range all {
		if m.Name == name && m.Usable(sys.ZDROnly) {
			return m
		}
	}
	return nil
}
