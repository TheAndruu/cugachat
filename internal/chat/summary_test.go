package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"cougarchat/internal/provider"
	"cougarchat/internal/store"
)

// chatItems makes n alternating user/assistant messages of about tok tokens each.
func chatItems(n, tok int) []histMsg {
	var out []histMsg
	for i := 0; i < n; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		text := fmt.Sprintf("m%d ", i) + strings.Repeat("x", tok*4)
		out = append(out, histMsg{
			src: &store.Message{ID: fmt.Sprintf("m%d", i), Role: role, Content: text},
			msg: provider.Message{Role: role, Content: text},
		})
	}
	return out
}

type fakeSummarizer struct {
	calls int
	prior string
	part  []string
	err   error
}

func (f *fakeSummarizer) fn(ctx context.Context, prior string, part []histMsg) (string, string, error) {
	f.calls++
	f.prior = prior
	f.part = nil
	for _, it := range part {
		f.part = append(f.part, it.src.ID)
	}
	if f.err != nil {
		return "", "", f.err
	}
	return "SUMMARY through " + part[len(part)-1].src.ID, "big-model", nil
}

func sysOf(msgs []provider.Message) string { return msgs[0].Content.(string) }

func roles(msgs []provider.Message) string {
	var b strings.Builder
	for _, m := range msgs[1:] {
		b.WriteString(m.Role[:1])
	}
	return b.String()
}

func TestFitContextFitsWithoutSummary(t *testing.T) {
	f := &fakeSummarizer{}
	msgs, saved, step := fitContext(context.Background(), "sys", chatItems(5, 50), nil, 4000, f.fn)
	if f.calls != 0 || saved != nil || step != nil || len(msgs) != 6 {
		t.Fatalf("calls %d saved %v step %v len %d", f.calls, saved, step, len(msgs))
	}
}

func TestFitContextMakesSummary(t *testing.T) {
	// Budget 750 tokens; 20 messages × ~100 tokens don't fit.
	items := chatItems(21, 100)
	f := &fakeSummarizer{}
	msgs, saved, step := fitContext(context.Background(), "sys", items, nil, 1000, f.fn)
	if f.calls != 1 || saved == nil || step == nil || step.Error != "" {
		t.Fatalf("calls %d saved %v step %+v", f.calls, saved, step)
	}
	if f.part[0] != "m0" || saved.ThroughMessageID != f.part[len(f.part)-1] || saved.ModelName != "big-model" || step.Input != "big-model" {
		t.Fatalf("summarized %v, saved through %s", f.part, saved.ThroughMessageID)
	}
	if !strings.Contains(sysOf(msgs), "SUMMARY through "+saved.ThroughMessageID) {
		t.Fatalf("summary not in system prompt: %q", sysOf(msgs))
	}
	// Kept messages start with a user message, end with the latest, and use
	// about half the budget so the next summary isn't needed right away.
	kept := msgs[1:]
	if kept[0].Role != "user" || kept[len(kept)-1].Content != items[20].msg.Content {
		t.Fatalf("kept roles %s", roles(msgs))
	}
	tok := 0
	for _, m := range kept {
		tok += estimateTokens(m)
	}
	if tok > 375 || tok < 150 {
		t.Fatalf("kept %d tokens, want about half of 750", tok)
	}
}

func TestFitContextReusesAndExtendsSummary(t *testing.T) {
	items := chatItems(21, 100)
	sums := []*store.Summary{{ThroughMessageID: "m15", Content: "OLD"}}
	f := &fakeSummarizer{}
	// m16..m20 (~500 tokens) plus the summary fit in 750: reuse it.
	msgs, saved, step := fitContext(context.Background(), "sys", items, sums, 1000, f.fn)
	if f.calls != 0 || saved != nil || step != nil || !strings.Contains(sysOf(msgs), "OLD") || len(msgs) != 6 {
		t.Fatalf("calls %d saved %v len %d", f.calls, saved, len(msgs))
	}
	// Further along, it no longer fits: a new summary folds in the old one
	// and covers only messages after it.
	sums = []*store.Summary{{ThroughMessageID: "m5", Content: "OLD"}}
	_, saved, _ = fitContext(context.Background(), "sys", items, sums, 1000, f.fn)
	if f.calls != 1 || f.prior != "OLD" || f.part[0] != "m6" || saved == nil {
		t.Fatalf("calls %d prior %q part %v", f.calls, f.prior, f.part)
	}
}

func TestFitContextIgnoresSummaryFromOtherBranch(t *testing.T) {
	items := chatItems(21, 100)
	sums := []*store.Summary{{ThroughMessageID: "elsewhere", Content: "OTHER BRANCH"}}
	f := &fakeSummarizer{}
	msgs, _, _ := fitContext(context.Background(), "sys", items, sums, 1000, f.fn)
	if f.prior != "" || f.part[0] != "m0" || strings.Contains(sysOf(msgs), "OTHER BRANCH") {
		t.Fatalf("used another branch's summary: prior %q part %v", f.prior, f.part)
	}
}

func TestFitContextFallsBackToTrimming(t *testing.T) {
	items := chatItems(21, 100)
	f := &fakeSummarizer{err: errors.New("boom")}
	msgs, saved, step := fitContext(context.Background(), "sys", items, nil, 1000, f.fn)
	if saved != nil || step == nil || step.Error == "" {
		t.Fatalf("saved %v step %+v", saved, step)
	}
	tok := 0
	for _, m := range msgs {
		tok += estimateTokens(m)
	}
	if tok > 750 || msgs[1].Role != "user" || msgs[len(msgs)-1].Content != items[20].msg.Content {
		t.Fatalf("fallback: %d tokens, roles %s", tok, roles(msgs))
	}
}

func TestFitContextHugeLatestMessage(t *testing.T) {
	items := append(chatItems(4, 50), chatItems(1, 2000)...)
	items[4].src.ID = "big"
	f := &fakeSummarizer{}
	msgs, saved, _ := fitContext(context.Background(), "sys", items, nil, 1000, f.fn)
	// Everything before the big message is summarized; the big one is still sent.
	if saved == nil || saved.ThroughMessageID != "m3" || len(msgs) != 2 {
		t.Fatalf("saved %+v, %d msgs", saved, len(msgs))
	}
}
