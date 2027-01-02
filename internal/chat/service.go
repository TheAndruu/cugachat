package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"cugachat/internal/provider"
	"cugachat/internal/provider/custom"
	"cugachat/internal/secrets"
	"cugachat/internal/store"
	"cugachat/internal/textextract"
	"cugachat/internal/tools/fetch"
	"cugachat/internal/tools/search"
)

const (
	MaxGeneration = 15 * time.Minute
	saveEvery     = time.Second
	// Images older than this many user turns are summarized as text, to keep
	// requests small.
	imageTurns = 4
)

const (
	lastToolRoundNote = "[Tool limit reached: no more searches or page reads are available. Write your final answer to the user now, using the results you already have.]"
	toolLimitNote     = "\n\n*Stopped: the model kept searching past the limit without writing an answer. Try Regenerate.*"
	chartGuide        = " When a chart makes numbers clearer, include a fenced code block tagged chart with JSON: {\"type\":\"bar|line|area|pie|doughnut|scatter\",\"title\":\"...\",\"labels\":[...],\"series\":[{\"name\":\"...\",\"values\":[...]}]}. Pie/doughnut use \"values\" instead of series; scatter uses series with \"points\":[[x,y]]. Example:\n```chart\n{\"type\":\"bar\",\"labels\":[\"Q1\",\"Q2\"],\"series\":[{\"values\":[12,15]}]}\n```"
)

type Service struct {
	Store      *store.Store
	Hub        *Hub
	Providers  *provider.Registry
	Secrets    *secrets.Box
	Fetcher    *fetch.Fetcher
	UploadsDir string
	Log        *slog.Logger
	// NewSearch builds the search backend from current settings (overridable in tests).
	NewSearch func(st store.SystemSettings) search.Provider

	titleMu sync.Mutex
	titling map[string]bool // conversations with a title request in flight
}

func (s *Service) claimTitle(convID string) bool {
	s.titleMu.Lock()
	defer s.titleMu.Unlock()
	if s.titling == nil {
		s.titling = map[string]bool{}
	}
	if s.titling[convID] {
		return false
	}
	s.titling[convID] = true
	return true
}

func (s *Service) releaseTitle(convID string) {
	s.titleMu.Lock()
	delete(s.titling, convID)
	s.titleMu.Unlock()
}

func (s *Service) search(st store.SystemSettings) search.Provider {
	if s.NewSearch != nil {
		return s.NewSearch(st)
	}
	return &search.SearXNG{BaseURL: st.SearxngURL, SafeSearch: st.SafeSearch}
}

// APIKey decrypts the stored key for a provider.
func (s *Service) APIKey(ctx context.Context, providerID string) (string, error) {
	pk, err := s.Store.GetProviderKey(ctx, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return "", provider.ErrNoKey
	}
	if err != nil {
		return "", err
	}
	b, err := s.Secrets.Open(pk.KeyEnc)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Connect returns the provider with the given ID and its decrypted API key,
// which is "" for a custom provider without one.
func (s *Service) Connect(ctx context.Context, providerID string) (provider.Chatter, string, error) {
	if p := s.Providers.Get(providerID); p != nil {
		key, err := s.APIKey(ctx, providerID)
		return p, key, err
	}
	c, err := s.Store.GetCustomProvider(ctx, providerID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", errors.New("this model's provider was removed; pick another model")
	}
	if err != nil {
		return nil, "", err
	}
	return s.ConnectCustom(c)
}

// ConnectCustom is Connect for a custom provider that's already loaded.
func (s *Service) ConnectCustom(c *store.CustomProvider) (*custom.Server, string, error) {
	key := ""
	if len(c.KeyEnc) > 0 {
		b, err := s.Secrets.Open(c.KeyEnc)
		if err != nil {
			return nil, "", err
		}
		key = string(b)
	}
	return &custom.Server{Kind: c.Kind, Name: c.Name, BaseURL: c.BaseURL}, key, nil
}

// Patience is how long to wait for an answer that nobody watches being written,
// such as a title or summary. The admin's own server may be slow, or busy
// writing a reply.
func Patience(m *store.Model, usual time.Duration) time.Duration {
	if m.Custom {
		return 10 * time.Minute
	}
	return usual
}

type StartParams struct {
	User      *store.User
	Conv      *store.Conversation
	Assistant *store.Message // the streaming placeholder
	Model     *store.Model
	WebSearch bool
	// ReasoningEffort is what the user picked: "", "none", "low", "medium"
	// or "high". It's mapped to what the model supports before sending;
	// "" means the model's lowest setting.
	ReasoningEffort string
}

// Start launches a generation in the background.
func (s *Service) Start(p StartParams) *Generation {
	return s.Hub.Start(p.Assistant.ID, p.Conv.ID, p.User.ID, MaxGeneration, func(ctx context.Context, g *Generation) {
		s.run(ctx, g, p)
	})
}

// turnState accumulates one assistant reply and persists it periodically.
type turnState struct {
	mu        sync.Mutex
	content   strings.Builder
	reasoning strings.Builder
	steps     []store.ToolStep
	lastSave  time.Time
}

func (t *turnState) snapshot() (string, string, []store.ToolStep) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.content.String(), t.reasoning.String(), append([]store.ToolStep{}, t.steps...)
}

func (s *Service) run(ctx context.Context, g *Generation, p StartParams) {
	ts := &turnState{steps: []store.ToolStep{}}
	finish := func(status, errMsg string) {
		content, reasoning, steps := ts.snapshot()
		// Use a fresh context: the generation's may already be cancelled.
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.Store.FinishAssistant(sctx, p.Assistant.ID, content, reasoning, steps, status, errMsg); err != nil {
			s.Log.Error("save reply", "err", err)
		}
		msg, err := s.Store.GetMessage(sctx, p.Assistant.ID)
		if err != nil {
			msg = &store.Message{ID: p.Assistant.ID, Status: status, Error: errMsg, Content: content}
		}
		g.emit(Event{Type: "done", Data: msg})
	}

	err := s.generate(ctx, g, p, ts)
	switch {
	case err == nil:
		finish("done", "")
		go s.learnContext(p.Model) // the chat is free for the next message meanwhile
	case ctx.Err() != nil && s.Hub.ShuttingDown():
		finish("interrupted", "The server restarted while this reply was being written.")
	case errors.Is(ctx.Err(), context.Canceled):
		finish("stopped", "")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		finish("error", "The reply took too long and was cut off.")
	default:
		s.Log.Warn("generation failed", "conversation", p.Conv.ID, "model", p.Model.Name, "err", err, "cause", errors.Unwrap(err))
		finish("error", err.Error())
	}
}

// learnContext asks a custom provider which context it's running a model with.
// Ollama and LM Studio only say while it's loaded, as it is after a reply.
func (s *Service) learnContext(m *store.Model) {
	if !m.Custom {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	prov, key, err := s.Connect(ctx, m.Provider)
	if err != nil {
		return
	}
	srv, ok := prov.(*custom.Server)
	if !ok {
		return
	}
	n := srv.LoadedContext(ctx, key, m.Name)
	if n <= 0 || (m.Detected.ContextLength != nil && *m.Detected.ContextLength == n) {
		return
	}
	if err := s.Store.SetDetectedContext(ctx, m.ID, n); err != nil {
		s.Log.Warn("save detected context", "model", m.Name, "err", err)
	}
}

func (s *Service) generate(ctx context.Context, g *Generation, p StartParams, ts *turnState) error {
	sys, err := s.Store.GetSystemSettings(ctx)
	if err != nil {
		return err
	}
	prov, apiKey, err := s.Connect(ctx, p.Model.Provider)
	if err != nil {
		return err
	}
	all, err := s.Store.ListMessages(ctx, p.Conv.ID)
	if err != nil {
		return err
	}
	path := store.PathTo(all, p.Assistant.ID)
	if len(path) < 2 {
		return errors.New("conversation history is missing")
	}
	history := path[:len(path)-1] // drop the placeholder
	lastUser := history[len(history)-1]

	// A forked chat already has history but starts untitled, so its first new
	// prompt also gets a title. Claim it so a quick follow-up doesn't start a
	// second title request while the first is still running.
	if p.Conv.Title == "" && s.claimTitle(p.Conv.ID) {
		go s.makeTitle(p, lastUser, sys, g)
	}

	webOn := p.WebSearch && sys.WebSearchEnabled
	useTools := webOn && p.Model.SupportsTools
	var extraSystem []string

	// Links pasted in the latest message are fetched up front: the user
	// clearly wants the model to read them.
	gate := newFetchGate()
	var jobs []toolJob
	var pages []*fetch.Page
	skipped := 0
	if sys.FetchEnabled {
		links := extractURLs(lastUser.Content)
		if len(links) > maxPastedLinks {
			skipped = len(links) - maxPastedLinks
			links = links[:maxPastedLinks]
			s.addStep(g, ts, store.ToolStep{Tool: "skip_links", Input: strconv.Itoa(skipped)})
		}
		pages = make([]*fetch.Page, len(links))
		for i, u := range links {
			jobs = append(jobs, toolJob{parallel: true, run: func() toolResult {
				step, page := s.runFetch(ctx, gate, u)
				pages[i] = page
				return toolResult{step: step}
			}})
		}
	}
	if webOn && !useTools {
		// The model can't call tools, so search once on its behalf.
		q := searchQueryFrom(lastUser.Content)
		jobs = append(jobs, toolJob{run: func() toolResult {
			step, text := s.runSearch(ctx, sys, q)
			return toolResult{step, text}
		}})
	}
	runJobs(jobs, func(_ int, r toolResult) {
		s.addStep(g, ts, r.step)
		if r.text != "" {
			extraSystem = append(extraSystem, "Web search results for the user's latest message (cite as [n] with links where relevant):\n\n"+r.text)
		}
	})
	fetched := pastedPages(pages, p.Model.ContextLength)
	if skipped > 0 {
		fetched = append(fetched, fmt.Sprintf("[Note from the chat app: only the first %d links in this message were opened. The other %d were not read.]", maxPastedLinks, skipped))
	}

	items := s.historyItems(p, history, fetched, true)
	sums, err := s.Store.ListSummaries(ctx, p.Conv.ID)
	if err != nil {
		s.Log.Warn("load summaries", "conversation", p.Conv.ID, "err", err)
	}
	// Summaries are written by the model behind the latest reply (see summarizer).
	prevProvider, prevModel, prevTools := "", "", false
	for i := len(history) - 1; i >= 0; i-- {
		if m := history[i]; m.Role == "assistant" && m.ModelName != "" {
			prevProvider, prevModel, prevTools = m.Provider, m.ModelName, m.WebSearch && sys.WebSearchEnabled
			break
		}
	}
	msgs, saved, step := fitContext(ctx, s.systemPrompt(p, sys, useTools, extraSystem), items, sums,
		p.Model.ContextLength, s.summarizer(p, sys, prevProvider, prevModel, prevTools))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if saved != nil {
		if _, err := s.Store.SaveSummary(ctx, p.Conv.ID, saved.ThroughMessageID, saved.Content, saved.ModelName); err != nil {
			s.Log.Error("save summary", "conversation", p.Conv.ID, "err", err)
		}
	}
	if step != nil {
		s.addStep(g, ts, *step)
	}
	var tools []provider.Tool
	if useTools {
		tools = toolDefs(sys.FetchEnabled)
	}

	maxRounds := toolRounds(sys)
	var usage provider.Usage
	for round := 0; ; round++ {
		if round > 0 {
			ts.mu.Lock()
			if ts.content.Len() > 0 {
				ts.content.WriteString("\n\n")
				g.emit(Event{Type: "delta", Data: "\n\n"})
			}
			ts.mu.Unlock()
		}
		// The last round must produce the answer: tools stay defined (the
		// history holds tool calls) but the model may not call them.
		final := len(tools) > 0 && round >= maxRounds
		toolChoice := ""
		if final {
			toolChoice = "none"
		}
		res, err := prov.ChatStream(ctx, apiKey, provider.ChatRequest{Model: p.Model.Name, Messages: msgs, Tools: tools,
			ToolChoice: toolChoice, ReasoningEffort: p.Model.EffortFor(p.ReasoningEffort)},
			func(d provider.Delta) {
				ts.mu.Lock()
				ts.content.WriteString(d.Content)
				ts.reasoning.WriteString(d.Reasoning)
				save := time.Since(ts.lastSave) > saveEvery
				if save {
					ts.lastSave = time.Now()
				}
				ts.mu.Unlock()
				if d.Reasoning != "" {
					g.emit(Event{Type: "reasoning", Data: d.Reasoning})
				}
				if d.Content != "" {
					g.emit(Event{Type: "delta", Data: d.Content})
				}
				if save {
					c, r, st := ts.snapshot()
					_ = s.Store.SaveAssistantProgress(ctx, p.Assistant.ID, c, r, st)
				}
			})
		if res != nil && res.Usage != nil {
			usage.PromptTokens += res.Usage.PromptTokens
			usage.CompletionTokens += res.Usage.CompletionTokens
			usage.EstimatedCost += res.Usage.EstimatedCost
		}
		if err != nil {
			s.recordUsage(p.User.ID, &p.Assistant.ID, p.Model, "chat", usage)
			return err
		}
		if len(res.ToolCalls) == 0 {
			break
		}
		if final {
			// Some models ignore tool_choice "none". Don't run the calls; say
			// the reply ended without an answer rather than stopping silently.
			s.Log.Warn("model kept calling tools after the limit", "model", p.Model.Name)
			ts.mu.Lock()
			ts.content.WriteString(toolLimitNote)
			ts.mu.Unlock()
			g.emit(Event{Type: "delta", Data: toolLimitNote})
			break
		}
		msgs = append(msgs, provider.Message{Role: "assistant", Content: res.Content, ToolCalls: res.ToolCalls})
		jobs := make([]toolJob, len(res.ToolCalls))
		for i, call := range res.ToolCalls {
			jobs[i] = toolJob{parallel: call.Function.Name == "fetch_url", run: func() toolResult {
				step, text := s.runTool(ctx, sys, gate, call)
				return toolResult{step, text}
			}}
		}
		runJobs(jobs, func(i int, r toolResult) {
			s.addStep(g, ts, r.step)
			if round+1 >= maxRounds && i == len(jobs)-1 {
				r.text += "\n\n" + lastToolRoundNote
			}
			msgs = append(msgs, provider.Message{Role: "tool", ToolCallID: res.ToolCalls[i].ID, Content: r.text})
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	s.recordUsage(p.User.ID, &p.Assistant.ID, p.Model, "chat", usage)
	return nil
}

// toolRounds is the admin's limit on rounds of tool calls per reply.
func toolRounds(sys store.SystemSettings) int {
	if sys.MaxToolRounds < 1 {
		return store.DefaultSystemSettings().MaxToolRounds
	}
	return sys.MaxToolRounds
}

func (s *Service) addStep(g *Generation, ts *turnState, step store.ToolStep) {
	ts.mu.Lock()
	ts.steps = append(ts.steps, step)
	steps := append([]store.ToolStep{}, ts.steps...)
	ts.mu.Unlock()
	g.emit(Event{Type: "tool", Data: steps})
}

// RecordUsage saves what a model call outside a chat used, and what it cost.
func (s *Service) RecordUsage(userID int64, m *store.Model, kind string, u provider.Usage) {
	s.recordUsage(userID, nil, m, kind, u)
}

func (s *Service) recordUsage(userID int64, msgID *string, m *store.Model, kind string, u provider.Usage) {
	if u.PromptTokens == 0 && u.CompletionTokens == 0 {
		return
	}
	cost := u.EstimatedCost * 100 // provider-reported dollars → cents (what's actually billed)
	if cost == 0 {
		cost = estimateCostCents(m, u)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Store.RecordUsage(ctx, store.UsageRow{UserID: userID, MessageID: msgID, Provider: m.Provider, ModelName: m.Name, Kind: kind,
		PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, CostCents: cost}); err != nil {
		s.Log.Error("record usage", "err", err)
	}
}

func (s *Service) systemPrompt(p StartParams, sys store.SystemSettings, useTools bool, extra []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are a helpful assistant. Today is %s. Format replies with Markdown where it helps readability.",
		time.Now().Format("Monday, January 2, 2006"))
	b.WriteString(chartGuide)
	if useTools {
		b.WriteString(" You can search the web and read web pages with the provided tools. Use them when the question needs current or specific information you don't reliably know. Cite sources as Markdown links.")
		n := toolRounds(sys)
		rounds := fmt.Sprintf("%d rounds", n)
		if n == 1 {
			rounds = "1 round"
		}
		fmt.Fprintf(&b, " You can make at most %s of tool calls per reply (calls made together count as one round), so make related searches together and then write your answer.", rounds)
	}
	custom := strings.TrimSpace(p.Conv.SystemPrompt)
	if custom == "" {
		custom = strings.TrimSpace(p.User.Settings.SystemPrompt)
	}
	if custom != "" {
		b.WriteString("\n\n")
		b.WriteString(custom)
	}
	for _, e := range extra {
		b.WriteString("\n\n")
		b.WriteString(e)
	}
	return b.String()
}

// historyItems turns the conversation path into provider messages, oldest
// first. Fitting them into the context window is fitContext's job. Without
// loadImages, images are left as empty placeholders (enough for estimates).
func (s *Service) historyItems(p StartParams, history []*store.Message, fetched []string, loadImages bool) []histMsg {
	userTurnsFromEnd := 0
	var out []histMsg
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		switch m.Role {
		case "assistant":
			if strings.TrimSpace(m.Content) == "" {
				continue
			}
			out = append(out, histMsg{m, provider.Message{Role: "assistant", Content: m.Content}})
		case "user":
			userTurnsFromEnd++
			text := m.Content
			if i == len(history)-1 && len(fetched) > 0 {
				text += "\n\n" + strings.Join(fetched, "\n\n")
			}
			out = append(out, histMsg{m, s.userMessage(m, text, p.Model.SupportsVision && userTurnsFromEnd <= imageTurns, loadImages)})
		}
	}
	// Reverse to chronological order.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (s *Service) userMessage(m *store.Message, text string, withImages, loadImages bool) provider.Message {
	var files []string
	var images []provider.Part
	for _, a := range m.Attachments {
		switch a.Kind {
		case "file":
			files = append(files, fmt.Sprintf("<file name=%q>\n%s\n</file>", a.Filename, a.ExtractedText))
		case "image":
			if !withImages {
				files = append(files, fmt.Sprintf("[image attached: %s]", a.Filename))
				continue
			}
			if !loadImages {
				images = append(images, provider.Part{Type: "image_url"})
				continue
			}
			data, err := os.ReadFile(filepath.Join(s.UploadsDir, a.Path))
			if err != nil {
				files = append(files, fmt.Sprintf("[image unavailable: %s]", a.Filename))
				continue
			}
			images = append(images, provider.Part{Type: "image_url", ImageURL: &provider.ImageURL{
				URL: "data:" + a.Mime + ";base64," + base64.StdEncoding.EncodeToString(data)}})
		}
	}
	if len(files) > 0 {
		text = strings.Join(files, "\n\n") + "\n\n" + text
	}
	if len(images) == 0 {
		return provider.Message{Role: "user", Content: text}
	}
	// An image sent without text gets no text part: an empty one would be
	// sent as {"type":"text"} with no "text", which providers reject.
	var parts []provider.Part
	if strings.TrimSpace(text) != "" {
		parts = append(parts, provider.Part{Type: "text", Text: text})
	}
	parts = append(parts, images...)
	return provider.Message{Role: "user", Content: parts}
}

var urlRe = regexp.MustCompile(`https?://[^\s<>()"'\x60\]\[]+`)

// extractURLs returns the distinct links in text, in order.
func extractURLs(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range urlRe.FindAllString(text, -1) {
		u = strings.TrimRight(u, ".,;:!?")
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

func searchQueryFrom(text string) string {
	text = strings.Join(strings.Fields(urlRe.ReplaceAllString(text, "")), " ")
	if len(text) > 300 {
		text = textextract.Truncate(text, 300)
		text = strings.TrimSuffix(text, "\n\n[…truncated]")
	}
	return text
}

// --- tools ---

func toolDefs(fetchEnabled bool) []provider.Tool {
	tools := []provider.Tool{{Type: "function", Function: provider.FunctionDef{
		Name:        "web_search",
		Description: "Search the web. Returns titles, URLs and snippets of the top results.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"Search query"}},"required":["query"]}`),
	}}}
	if fetchEnabled {
		tools = append(tools, provider.Tool{Type: "function", Function: provider.FunctionDef{
			Name:        "fetch_url",
			Description: "Fetch a web page or PDF and return its main text as Markdown. Use after web_search to read a promising result.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","description":"Absolute http(s) URL"}},"required":["url"]}`),
		}})
	}
	return tools
}

func (s *Service) runTool(ctx context.Context, sys store.SystemSettings, gate *fetch.Gate, call provider.ToolCall) (store.ToolStep, string) {
	var args struct {
		Query string `json:"query"`
		URL   string `json:"url"`
	}
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		return store.ToolStep{Tool: call.Function.Name, Error: "bad arguments"}, "Error: arguments were not valid JSON."
	}
	switch call.Function.Name {
	case "web_search":
		return s.runSearch(ctx, sys, args.Query)
	case "fetch_url":
		if !sys.FetchEnabled {
			return store.ToolStep{Tool: "fetch_url", Input: args.URL, Error: "disabled"}, "Error: fetching is disabled."
		}
		step, page := s.runFetch(ctx, gate, args.URL)
		if page == nil {
			return step, "Error: " + step.Error
		}
		return step, formatPage(page)
	}
	return store.ToolStep{Tool: call.Function.Name, Error: "unknown tool"}, "Error: unknown tool."
}

func (s *Service) runSearch(ctx context.Context, sys store.SystemSettings, q string) (store.ToolStep, string) {
	step := store.ToolStep{Tool: "web_search", Input: q}
	results, err := s.search(sys).Search(ctx, q, sys.SearchResults)
	if err != nil {
		step.Error = err.Error()
		return step, "Error: web search failed: " + err.Error()
	}
	for _, r := range results {
		step.Sources = append(step.Sources, store.Source{Title: r.Title, URL: r.URL})
	}
	return step, search.Format(results)
}

// runFetch reads a page once gate allows it; the page is nil if that failed.
func (s *Service) runFetch(ctx context.Context, gate *fetch.Gate, u string) (store.ToolStep, *fetch.Page) {
	step := store.ToolStep{Tool: "fetch_url", Input: u}
	leave, err := gate.Enter(ctx, u)
	if err != nil {
		step.Error = err.Error()
		return step, nil
	}
	defer leave()
	page, err := s.Fetcher.Fetch(ctx, u)
	if err != nil {
		step.Error = err.Error()
		return step, nil
	}
	title := page.Title
	if title == "" {
		title = page.URL
	}
	step.Sources = []store.Source{{Title: title, URL: page.URL}}
	return step, page
}

func formatPage(page *fetch.Page) string {
	return fmt.Sprintf("<webpage url=%q title=%q>\n%s\n</webpage>", page.URL, page.Title, page.Content)
}

// pastedPages formats the pages that loaded (the rest are nil), shortening
// them so that together they use at most about half the context budget.
func pastedPages(pages []*fetch.Page, contextLen int) []string {
	var loaded []*fetch.Page
	for _, page := range pages {
		if page != nil {
			loaded = append(loaded, page)
		}
	}
	var out []string
	for _, page := range loaded {
		// ≈4 characters per token, as in estimateTokens.
		page.Content = textextract.Truncate(page.Content, contextBudget(contextLen)/2*4/len(loaded))
		out = append(out, formatPage(page))
	}
	return out
}

// --- titles ---

func (s *Service) makeTitle(p StartParams, first *store.Message, sys store.SystemSettings, g *Generation) {
	defer s.releaseTitle(p.Conv.ID)
	// The conversation may have been titled by the time this goroutine ran,
	// e.g. a second prompt loaded the chat before the first title was saved.
	cctx, cstop := context.WithTimeout(context.Background(), 5*time.Second)
	c, err := s.Store.GetConversation(cctx, p.User.ID, p.Conv.ID)
	cstop()
	if err == nil && c.Title != "" {
		return
	}
	model := p.Model
	if sys.TitleModelID != 0 {
		if m, err := s.Store.GetModel(context.Background(), sys.TitleModelID); err == nil && m.Usable(sys.ZDROnly) {
			model = m
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), Patience(model, 60*time.Second))
	defer cancel()
	title := fallbackTitle(first.Content, first.Attachments)
	if prov, key, err := s.Connect(ctx, model.Provider); err == nil {
		text := textextract.Truncate(first.Content, 2000)
		res, err := prov.ChatStream(ctx, key, provider.ChatRequest{
			Model: model.Name,
			// Generous: reasoning models spend tokens thinking before the title.
			MaxTokens: 1024,
			// Titles don't need thinking: off where possible, else minimal.
			ReasoningEffort: model.EffortFor(""),
			Messages: []provider.Message{
				{Role: "system", Content: "Write a short title (2 to 6 words) for a chat that begins with the user's message below. Reply with the title only: no quotes, no trailing punctuation."},
				{Role: "user", Content: text},
			},
		}, func(provider.Delta) {})
		if err == nil {
			if res.Usage != nil {
				s.recordUsage(p.User.ID, nil, model, "title", *res.Usage)
			}
			if t := cleanTitle(res.Content); t != "" {
				title = t
			} else {
				s.Log.Debug("title model returned no text; using fallback", "model", model.Name)
			}
		} else {
			s.Log.Debug("title generation failed", "err", err)
		}
	}
	// A fresh context: the title request may have used up the other one.
	sctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err := s.Store.SetTitleIfEmpty(sctx, p.Conv.ID, title); err != nil {
		s.Log.Error("save title", "err", err)
		return
	}
	g.emit(Event{Type: "title", Data: title})
}

var thinkRe = regexp.MustCompile(`(?s)<think>.*?</think>`)

// StripThinking removes the reasoning that some models put in their answer.
func StripThinking(s string) string { return thinkRe.ReplaceAllString(s, "") }

func cleanTitle(s string) string {
	s = StripThinking(s)
	s = strings.TrimSpace(strings.Split(strings.TrimSpace(s), "\n")[0])
	s = strings.Trim(s, "\"'`*#. ")
	s = strings.TrimPrefix(s, "Title: ")
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80])
	}
	return s
}

func fallbackTitle(content string, atts []*store.Attachment) string {
	t := strings.Join(strings.Fields(content), " ")
	if t == "" && len(atts) > 0 {
		t = atts[0].Filename
	}
	if r := []rune(t); len(r) > 50 {
		t = string(r[:50]) + "…"
	}
	if t == "" {
		t = "New chat"
	}
	return t
}

// estimateCostCents prices usage from the synced (discounted) model prices, for
// when the provider doesn't report a cost itself.
func estimateCostCents(m *store.Model, u provider.Usage) float64 {
	cached := u.CachedTokens()
	cachedPrice := m.CachedInputCentsPerMTok
	if cachedPrice == 0 {
		cachedPrice = m.InputCentsPerMTok
	}
	return (float64(u.PromptTokens-cached)*m.InputCentsPerMTok + float64(cached)*cachedPrice +
		float64(u.CompletionTokens)*m.OutputCentsPerMTok) / 1e6
}
