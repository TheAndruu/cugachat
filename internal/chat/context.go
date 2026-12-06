package chat

import (
	"context"

	"cougarchat/internal/provider"
	"cougarchat/internal/store"
)

// ContextEstimate describes what the next request in a chat would send to
// the model, estimated the same way fitContext decides when to summarize.
type ContextEstimate struct {
	Tokens        int `json:"tokens"`         // system prompt + summary + messages sent in full
	Messages      int `json:"messages"`       // messages sent in full
	Summarized    int `json:"summarized"`     // older messages replaced by a summary
	ContextLength int `json:"context_length"` // the model's window
	Budget        int `json:"budget"`         // past this, older messages get summarized
}

// EstimateContext estimates the context for a reply on the branch ending at
// leafID (conv may be nil for a chat that doesn't exist yet). It never calls
// a model: a branch that's over budget without a usable summary is reported
// as is, since the next reply will summarize it.
func (s *Service) EstimateContext(ctx context.Context, u *store.User, conv *store.Conversation, m *store.Model,
	leafID string, webSearch bool) (ContextEstimate, error) {
	sys, err := s.Store.GetSystemSettings(ctx)
	if err != nil {
		return ContextEstimate{}, err
	}
	if conv == nil {
		conv = &store.Conversation{}
	}
	p := StartParams{User: u, Conv: conv, Model: m, WebSearch: webSearch}
	useTools := webSearch && sys.WebSearchEnabled && m.SupportsTools
	est := ContextEstimate{ContextLength: m.ContextLength, Budget: contextBudget(m.ContextLength)}
	if est.ContextLength <= 0 {
		est.ContextLength = est.Budget * 4 / 3
	}
	fixed := estimateTokens(provider.Message{Role: "system", Content: s.systemPrompt(p, sys, useTools, nil)})

	var items []histMsg
	if conv.ID != "" && leafID != "" {
		all, err := s.Store.ListMessages(ctx, conv.ID)
		if err != nil {
			return est, err
		}
		items = s.historyItems(p, store.PathTo(all, leafID), nil, false)
		if fixed+sumTokens(items) > est.Budget {
			sums, err := s.Store.ListSummaries(ctx, conv.ID)
			if err != nil {
				return est, err
			}
			if i, prior := bestSummary(items, sums); i >= 0 {
				est.Summarized = i + 1
				fixed += estimateTokens(provider.Message{Content: summaryBlock(prior)})
				items = items[i+1:]
			}
		}
	}
	est.Tokens = fixed + sumTokens(items)
	est.Messages = len(items)
	return est, nil
}
