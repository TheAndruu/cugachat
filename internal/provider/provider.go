// Package provider defines the inference provider interface and an
// OpenAI-compatible chat-completions streaming client shared by providers.
package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cugachat/internal/store"
)

// Message is an OpenAI-style chat message. Content is either a string or a
// []Part for multimodal input.
type Message struct {
	Role       string     `json:"role"`
	Content    any        `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type Part struct {
	Type     string    `json:"type"` // text | image_url
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

type ImageURL struct {
	URL string `json:"url"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Tool struct {
	Type     string      `json:"type"` // function
	Function FunctionDef `json:"function"`
}

type FunctionDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type ChatRequest struct {
	Model    string
	Messages []Message
	Tools    []Tool
	// ToolChoice is sent as tool_choice when set, e.g. "none" to make the
	// model answer in text even though tools are defined.
	ToolChoice string
	MaxTokens  int
	// ReasoningEffort is sent as reasoning_effort when set: "none", "low",
	// "medium" or "high". Empty leaves it to the model's default.
	ReasoningEffort string
}

type Usage struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	EstimatedCost    float64 `json:"estimated_cost"` // dollars, if the provider reports it
	Cost             float64 `json:"cost"`           // OpenRouter's name for it
	PromptDetails    *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

// CachedTokens is how many prompt tokens were served from the provider's cache.
func (u Usage) CachedTokens() int {
	if u.PromptDetails == nil {
		return 0
	}
	return min(u.PromptDetails.CachedTokens, u.PromptTokens)
}

// Delta is one streamed increment.
type Delta struct {
	Content   string
	Reasoning string
}

type Result struct {
	Content      string
	Reasoning    string
	ToolCalls    []ToolCall
	Usage        *Usage
	FinishReason string
}

// Chatter streams a completion, calling onDelta for each increment.
type Chatter interface {
	ChatStream(ctx context.Context, apiKey string, req ChatRequest, onDelta func(Delta)) (*Result, error)
}

// Provider is an inference service this build knows about (DeepInfra), whose
// model list says what each model can do. Servers the admin adds are in
// provider/custom instead. Users see the enabled models of every configured
// provider as one list.
type Provider interface {
	Info() Info
	Chatter
	// ListModels returns chat models the provider offers, with ZDR set only
	// when the provider guarantees zero data retention for that model.
	ListModels(ctx context.Context, apiKey string) ([]store.SyncedModel, error)
}

// Info describes a provider for the admin screens.
type Info struct {
	ID      string `json:"id"`       // stored with each model and key, e.g. "deepinfra"; never change it
	Name    string `json:"name"`     // e.g. "DeepInfra"
	KeyHelp string `json:"key_help"` // where to create an API key
	ZDRNote string `json:"zdr_note"` // what the provider's ZDR flag means
}

// Registry holds the providers this build supports, in display order.
type Registry struct {
	list []Provider
	byID map[string]Provider
}

func NewRegistry(providers ...Provider) *Registry {
	r := &Registry{byID: map[string]Provider{}}
	for _, p := range providers {
		id := p.Info().ID
		if _, dup := r.byID[id]; dup {
			panic("duplicate provider " + id)
		}
		r.list = append(r.list, p)
		r.byID[id] = p
	}
	return r
}

// Get returns the provider with the given ID, or nil.
func (r *Registry) Get(id string) Provider { return r.byID[id] }

// All returns every provider in display order.
func (r *Registry) All() []Provider { return r.list }

// APIError carries a provider's HTTP error.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("provider error (HTTP %d): %s", e.Status, e.Message)
}

// OpenAICompat streams from any OpenAI-compatible /chat/completions endpoint.
type OpenAICompat struct {
	BaseURL string // e.g. https://api.deepinfra.com/v1/openai
	Client  *http.Client
	// MaxCompletionTokens sends the limit under OpenAI's newer name for it.
	MaxCompletionTokens bool
}

type wireRequest struct {
	Model         string         `json:"model"`
	Messages      []Message      `json:"messages"`
	Tools         []Tool         `json:"tools,omitempty"`
	ToolChoice    string         `json:"tool_choice,omitempty"`
	Stream        bool           `json:"stream"`
	StreamOptions map[string]any `json:"stream_options,omitempty"`
	MaxTokens     int            `json:"max_tokens,omitempty"`
	// MaxCompletionTokens replaces max_tokens on OpenAI's newer models.
	MaxCompletionTokens int `json:"max_completion_tokens,omitempty"`
	// ReasoningEffort is DeepInfra's (and OpenAI's) reasoning_effort.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

type wireChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Code    any    `json:"code"` // OpenRouter gives the HTTP status; others have words, or nothing
	} `json:"error"`
}

func (c *OpenAICompat) ChatStream(ctx context.Context, apiKey string, req ChatRequest, onDelta func(Delta)) (*Result, error) {
	wire := wireRequest{
		Model:           req.Model,
		Messages:        req.Messages,
		Tools:           req.Tools,
		ToolChoice:      req.ToolChoice,
		Stream:          true,
		StreamOptions:   map[string]any{"include_usage": true},
		MaxTokens:       req.MaxTokens,
		ReasoningEffort: req.ReasoningEffort,
	}
	if c.MaxCompletionTokens {
		wire.MaxTokens, wire.MaxCompletionTokens = 0, req.MaxTokens
	}
	body, err := json.Marshal(wire)
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if apiKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "text/event-stream")
	resp, err := c.client().Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readAPIError(resp)
	}

	res := &Result{}
	var content, reasoning strings.Builder
	calls := map[int]*ToolCall{}
	maxIdx := -1
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var ch wireChunk
		if err := json.Unmarshal([]byte(data), &ch); err != nil {
			continue
		}
		if ch.Error != nil {
			status := resp.StatusCode
			if code, ok := ch.Error.Code.(float64); ok && code >= 400 && code < 600 {
				status = int(code)
			}
			return nil, &APIError{Status: status, Message: ch.Error.Message}
		}
		if ch.Usage != nil {
			res.Usage = ch.Usage
		}
		for _, choice := range ch.Choices {
			d := Delta{Content: choice.Delta.Content, Reasoning: choice.Delta.ReasoningContent + choice.Delta.Reasoning}
			if d.Content != "" || d.Reasoning != "" {
				content.WriteString(d.Content)
				reasoning.WriteString(d.Reasoning)
				onDelta(d)
			}
			for _, tc := range choice.Delta.ToolCalls {
				call := calls[tc.Index]
				if call == nil {
					call = &ToolCall{Type: "function"}
					calls[tc.Index] = call
					if tc.Index > maxIdx {
						maxIdx = tc.Index
					}
				}
				if tc.ID != "" {
					call.ID = tc.ID
				}
				call.Function.Name += tc.Function.Name
				call.Function.Arguments += tc.Function.Arguments
			}
			if choice.FinishReason != nil {
				res.FinishReason = *choice.FinishReason
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	res.Content, res.Reasoning = content.String(), reasoning.String()
	for i := 0; i <= maxIdx; i++ {
		if call := calls[i]; call != nil && call.Function.Name != "" {
			if call.ID == "" {
				call.ID = fmt.Sprintf("call_%d", i)
			}
			res.ToolCalls = append(res.ToolCalls, *call)
		}
	}
	return res, nil
}

func (c *OpenAICompat) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return defaultClient
}

// No overall timeout: long generations are bounded by the caller's context.
var defaultClient = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	ResponseHeaderTimeout: 120 * time.Second,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   15 * time.Second,
}}

func readAPIError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	msg := strings.TrimSpace(string(b))
	var parsed struct {
		Error any `json:"error"`
		// DeepInfra sometimes uses {"detail": ...}
		Detail any `json:"detail"`
	}
	if json.Unmarshal(b, &parsed) == nil {
		switch e := parsed.Error.(type) {
		case string:
			msg = e
		case map[string]any:
			if m, ok := e["message"].(string); ok {
				msg = m
			}
		}
		if s, ok := parsed.Detail.(string); ok && s != "" {
			msg = s
		} else if m, ok := parsed.Detail.(map[string]any); ok {
			if e, ok := m["error"].(string); ok {
				msg = e
			}
		}
	}
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return &APIError{Status: resp.StatusCode, Message: msg}
}

// ReadAPIError is exported for providers that make other HTTP calls.
func ReadAPIError(resp *http.Response) error { return readAPIError(resp) }

var ErrNoKey = errors.New("no API key configured: an admin needs to add one under Admin → Models")
