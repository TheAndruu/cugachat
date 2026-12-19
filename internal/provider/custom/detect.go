package custom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cugachat/internal/provider"
	"cugachat/internal/store"
)

// The OpenAI API only lists model names. These servers say more, each in its
// own way. All of it is optional: when a server doesn't answer as expected
// (an old version, say), its models just come without details.
//
// Formats as documented in December 2026.

// The kinds of server; stored with each provider, so never change them.
const (
	OpenAI     = "openai" // any OpenAI-compatible server
	OpenRouter = "openrouter"
	Ollama     = "ollama"
	LMStudio   = "lmstudio"
	LlamaCPP   = "llamacpp"
	VLLM       = "vllm"
)

var Kinds = []string{OpenAI, OpenRouter, Ollama, LMStudio, LlamaCPP, VLLM}

// errNoDetails means the server didn't answer like its kind should.
var errNoDetails = errors.New("no model details")

// listed is one entry of GET {base}/models, with the extra fields some
// servers add.
type listed struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	// OpenRouter and llama.cpp
	Architecture *struct {
		Input  []string `json:"input_modalities"`
		Output []string `json:"output_modalities"`
	} `json:"architecture"`
	// OpenRouter
	ContextLength int `json:"context_length"`
	TopProvider   struct {
		ContextLength int `json:"context_length"`
	} `json:"top_provider"`
	Pricing *struct { // dollars per token
		Prompt     string `json:"prompt"`
		Completion string `json:"completion"`
		CacheRead  string `json:"input_cache_read"`
	} `json:"pricing"`
	Parameters []string `json:"supported_parameters"`
	Reasoning  *struct {
		Mandatory bool `json:"mandatory"`
		// Left out if there's no choice of effort; null means any is accepted.
		Efforts json.RawMessage `json:"supported_efforts"`
	} `json:"reasoning"`
	// vLLM
	MaxModelLen int `json:"max_model_len"`
	// llama.cpp
	Meta *struct {
		TrainedContext int `json:"n_ctx_train"`
	} `json:"meta"`
	Status *struct { // only when it manages several models
		Value string `json:"value"`
	} `json:"status"`
}

// Models returns the chat models the server lists, with what it says about
// them. hasDetails is false if the server didn't answer like its kind should.
func (s *Server) Models(ctx context.Context, apiKey string) (models []store.DetectedModel, hasDetails bool, err error) {
	list, err := s.list(ctx, apiKey)
	if err != nil {
		return nil, false, err
	}
	hasDetails = true
	switch s.Kind {
	case OpenRouter:
		hasDetails = len(list) == 0 || slices.ContainsFunc(list, func(m listed) bool { return m.Parameters != nil })
		for _, m := range list {
			if d, ok := fromOpenRouter(m); ok {
				models = append(models, d)
			}
		}
	case Ollama:
		models, hasDetails = s.fromOllama(ctx, apiKey, list)
	case LMStudio:
		models, hasDetails = s.fromLMStudio(ctx, apiKey, list)
	case LlamaCPP:
		models, hasDetails = s.fromLlamaCPP(ctx, apiKey, list)
	default:
		for _, m := range list {
			d := store.DetectedModel{Name: m.ID}
			if s.Kind == VLLM && m.MaxModelLen > 0 {
				d.ContextLength = &m.MaxModelLen
			}
			models = append(models, d)
		}
		if s.Kind == VLLM {
			hasDetails = len(list) == 0 || slices.ContainsFunc(list, func(m listed) bool { return m.MaxModelLen > 0 })
		}
	}
	return models, hasDetails, nil
}

// LoadedContext returns the context a model is loaded with right now, or 0 if
// that isn't known. Ollama and LM Studio only say while it's loaded.
func (s *Server) LoadedContext(ctx context.Context, apiKey, model string) int {
	switch s.Kind {
	case Ollama:
		return s.ollamaLoaded(ctx, apiKey)[ollamaName(model)]
	case LMStudio:
		models, err := s.lmModels(ctx, apiKey)
		if err != nil {
			return 0
		}
		if m := findLM(models, model); m != nil {
			return m.loadedContext(model)
		}
	}
	return 0
}

// --- OpenRouter: everything is in the model list ---

func fromOpenRouter(m listed) (store.DetectedModel, bool) {
	d := store.DetectedModel{Name: m.ID, Description: m.Description}
	if a := m.Architecture; a != nil {
		if len(a.Output) > 0 && !slices.Contains(a.Output, "text") {
			return d, false
		}
		d.SupportsVision = ptr(slices.Contains(a.Input, "image"))
	}
	// The provider it usually picks may offer less than the model's best.
	n := m.ContextLength
	if t := m.TopProvider.ContextLength; t > 0 && (n == 0 || t < n) {
		n = t
	}
	if n > 0 {
		d.ContextLength = &n
	}
	if m.Parameters != nil {
		d.SupportsTools = ptr(slices.Contains(m.Parameters, "tools"))
		mode := store.ReasoningNone
		if slices.Contains(m.Parameters, "reasoning") && m.Reasoning != nil {
			switch {
			case !m.Reasoning.Mandatory:
				mode = store.ReasoningToggle
			case takesEffort(m.Reasoning.Efforts):
				mode = store.ReasoningEffort
			}
		}
		d.Reasoning = &mode
	}
	if p := m.Pricing; p != nil {
		d.InputCentsPerMTok = centsPerMTok(p.Prompt)
		d.OutputCentsPerMTok = centsPerMTok(p.Completion)
		d.CachedInputCentsPerMTok = centsPerMTok(p.CacheRead)
	}
	return d, true
}

// takesEffort reads OpenRouter's supported_efforts.
func takesEffort(raw json.RawMessage) bool {
	if string(raw) == "null" {
		return true
	}
	var efforts []string
	return json.Unmarshal(raw, &efforts) == nil && len(efforts) > 0
}

// centsPerMTok converts dollars per token. Negative means "it varies".
func centsPerMTok(dollars string) *float64 {
	v, err := strconv.ParseFloat(dollars, 64)
	if err != nil || v < 0 {
		return nil
	}
	// Rounded, so 0.0000001 is 10 and not 10.000000000000002.
	v, _ = strconv.ParseFloat(strconv.FormatFloat(v*1e8, 'g', 10, 64), 64)
	return &v
}

// --- Ollama: POST /api/show for each model, GET /api/ps for loaded ones ---

type ollamaShow struct {
	Parameters   string         `json:"parameters"`
	Capabilities []string       `json:"capabilities"`
	ModelInfo    map[string]any `json:"model_info"`
	Details      struct {
		Family string `json:"family"`
	} `json:"details"`
	Thinking *struct {
		Values []any `json:"values"` // booleans, or names of levels
	} `json:"thinking"`
}

var numCtx = regexp.MustCompile(`(?m)^\s*num_ctx\s+(\d+)\s*$`)

func (s *Server) fromOllama(ctx context.Context, apiKey string, list []listed) ([]store.DetectedModel, bool) {
	loaded := s.ollamaLoaded(ctx, apiKey)
	var out []store.DetectedModel
	answered := len(list) == 0
	for _, m := range list {
		d := store.DetectedModel{Name: m.ID}
		var show ollamaShow
		if err := s.native(ctx, apiKey, http.MethodPost, "/api/show", map[string]string{"model": m.ID}, &show); err != nil || show.Capabilities == nil {
			out = append(out, d)
			continue
		}
		answered = true
		if !slices.Contains(show.Capabilities, "completion") {
			continue // embeddings, for example
		}
		d.SupportsTools = ptr(slices.Contains(show.Capabilities, "tools"))
		d.SupportsVision = ptr(slices.Contains(show.Capabilities, "vision"))
		d.Reasoning = ptr(show.reasoning())
		for k, v := range show.ModelInfo {
			if n, ok := v.(float64); ok && strings.HasSuffix(k, ".context_length") {
				d.MaxContextLength = int(n)
			}
		}
		if n := loaded[ollamaName(m.ID)]; n > 0 {
			d.ContextLength = &n
		} else if x := numCtx.FindStringSubmatch(show.Parameters); x != nil {
			if n, err := strconv.Atoi(x[1]); err == nil && n > 0 {
				if d.MaxContextLength > 0 {
					n = min(n, d.MaxContextLength)
				}
				d.ContextLength = &n
			}
		}
		out = append(out, d)
	}
	return out, answered
}

func (o *ollamaShow) reasoning() string {
	if !slices.Contains(o.Capabilities, "thinking") {
		return store.ReasoningNone
	}
	if o.Thinking != nil && len(o.Thinking.Values) > 0 {
		if !slices.Contains(o.Thinking.Values, any(false)) {
			return store.ReasoningEffort
		}
		if len(o.Thinking.Values) == 1 {
			return store.ReasoningNone // only "off"
		}
		return store.ReasoningToggle
	}
	if strings.HasPrefix(o.Details.Family, "gptoss") {
		return store.ReasoningEffort // can't be turned off
	}
	return store.ReasoningToggle
}

// ollamaLoaded maps loaded models to the context they're running with.
func (s *Server) ollamaLoaded(ctx context.Context, apiKey string) map[string]int {
	var ps struct {
		Models []struct {
			Model         string `json:"model"`
			ContextLength int    `json:"context_length"`
		} `json:"models"`
	}
	_ = s.native(ctx, apiKey, http.MethodGet, "/api/ps", nil, &ps)
	out := map[string]int{}
	for _, m := range ps.Models {
		out[ollamaName(m.Model)] = m.ContextLength
	}
	return out
}

// ollamaName adds the tag Ollama assumes when there is none.
func ollamaName(name string) string {
	if !strings.Contains(name[strings.LastIndex(name, "/")+1:], ":") {
		return name + ":latest"
	}
	return name
}

// --- LM Studio: GET /api/v1/models ---

type lmModel struct {
	Type       string `json:"type"`
	Key        string `json:"key"`
	MaxContext int    `json:"max_context_length"`
	Loaded     []struct {
		ID     string `json:"id"`
		Config struct {
			ContextLength int `json:"context_length"`
		} `json:"config"`
	} `json:"loaded_instances"`
	Capabilities *struct {
		Vision    bool `json:"vision"`
		Tools     bool `json:"trained_for_tool_use"`
		Reasoning *struct {
			Options []string `json:"allowed_options"`
		} `json:"reasoning"`
	} `json:"capabilities"`
}

func (s *Server) lmModels(ctx context.Context, apiKey string) ([]lmModel, error) {
	var out struct {
		Models []lmModel `json:"models"`
	}
	err := s.native(ctx, apiKey, http.MethodGet, "/api/v1/models", nil, &out)
	if err == nil && out.Models == nil {
		err = errNoDetails
	}
	return out.Models, err
}

// findLM finds a model by its key, or by the name it was loaded under.
func findLM(models []lmModel, id string) *lmModel {
	for i, m := range models {
		if m.Key == id {
			return &models[i]
		}
		for _, l := range m.Loaded {
			if l.ID == id {
				return &models[i]
			}
		}
	}
	return nil
}

// loadedContext prefers the instance loaded under that name. Otherwise any of
// them may answer, so it's the smallest.
func (m *lmModel) loadedContext(id string) int {
	n := 0
	for _, l := range m.Loaded {
		c := l.Config.ContextLength
		if l.ID == id {
			return c
		}
		if c > 0 && (n == 0 || c < n) {
			n = c
		}
	}
	return n
}

func (s *Server) fromLMStudio(ctx context.Context, apiKey string, list []listed) ([]store.DetectedModel, bool) {
	known, err := s.lmModels(ctx, apiKey)
	var out []store.DetectedModel
	for _, l := range list {
		d := store.DetectedModel{Name: l.ID}
		if m := findLM(known, l.ID); m != nil {
			if m.Type != "" && m.Type != "llm" {
				continue
			}
			d.MaxContextLength = m.MaxContext
			if n := m.loadedContext(l.ID); n > 0 {
				d.ContextLength = &n
			}
			if c := m.Capabilities; c != nil {
				d.SupportsTools, d.SupportsVision = &c.Tools, &c.Vision
				// Its OpenAI-compatible API is only documented to take the
				// named levels, not plain on and off.
				if c.Reasoning != nil && slices.Contains(c.Reasoning.Options, "low") {
					d.Reasoning = ptr(store.ReasoningEffort)
				}
			}
		}
		out = append(out, d)
	}
	return out, err == nil
}

// --- llama.cpp: GET /props, for each loaded model if it manages several ---

type llamaProps struct {
	Settings struct {
		Context int `json:"n_ctx"`
	} `json:"default_generation_settings"`
	Modalities *struct {
		Vision bool `json:"vision"`
	} `json:"modalities"`
	// The template's abilities: booleans, and lists of effort levels.
	Caps map[string]any `json:"chat_template_caps"`
}

func (s *Server) fromLlamaCPP(ctx context.Context, apiKey string, list []listed) ([]store.DetectedModel, bool) {
	var out []store.DetectedModel
	answered := len(list) == 0
	for _, m := range list {
		d := store.DetectedModel{Name: m.ID}
		if a := m.Architecture; a != nil {
			if len(a.Output) > 0 && !slices.Contains(a.Output, "text") {
				continue
			}
			if len(a.Input) > 0 {
				d.SupportsVision = ptr(slices.Contains(a.Input, "image"))
			}
		}
		if m.Meta != nil {
			d.MaxContextLength = m.Meta.TrainedContext
		}
		path := "/props"
		if m.Status != nil { // it manages several models
			if m.Status.Value != "loaded" {
				answered = true
				out = append(out, d) // asking would load it
				continue
			}
			path += "?autoload=false&model=" + url.QueryEscape(m.ID)
		}
		var p llamaProps
		if err := s.native(ctx, apiKey, http.MethodGet, path, nil, &p); err == nil && p.Settings.Context > 0 {
			answered = true
			d.ContextLength = &p.Settings.Context
			if p.Modalities != nil {
				d.SupportsVision = &p.Modalities.Vision
			}
			if tools, ok := p.Caps["supports_tools"].(bool); ok {
				calls, _ := p.Caps["supports_tool_calls"].(bool)
				d.SupportsTools = ptr(tools && calls)
			}
			if effort, ok := p.Caps["supports_reasoning_effort"].(bool); ok {
				d.Reasoning = ptr(store.ReasoningNone)
				if effort && !p.rejectsEffort() {
					d.Reasoning = ptr(store.ReasoningToggle) // "none" always works
				}
			}
		}
		out = append(out, d)
	}
	return out, answered
}

// rejectsEffort reports whether the template refuses a level chats can send.
func (p *llamaProps) rejectsEffort() bool {
	rejected, _ := p.Caps["reasoning_effort_rejected"].([]any)
	return slices.ContainsFunc(rejected, func(v any) bool { return v == "low" || v == "medium" || v == "high" })
}

// native calls the server's own API, which is next to /v1.
func (s *Server) native(ctx context.Context, apiKey, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(strings.TrimRight(s.BaseURL, "/"), "/v1")+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return provider.ReadAPIError(resp)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
		return fmt.Errorf("%w: %v", errNoDetails, err)
	}
	return nil
}

func ptr[T any](v T) *T { return &v }
