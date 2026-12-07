// Package deepinfra implements the DeepInfra provider.
//
// Chat uses DeepInfra's OpenAI-compatible endpoint. Model sync uses the native
// /models/list endpoint because only it reports `zdr` (true when DeepInfra
// hosts the model itself and zero data retention applies; false for
// partner-served models such as Google and Anthropic).
package deepinfra

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"cugachat/internal/provider"
	"cugachat/internal/store"
)

const ID = "deepinfra"

type DeepInfra struct {
	BaseURL string // https://api.deepinfra.com
	chat    *provider.OpenAICompat
	client  *http.Client
}

func New(baseURL string) *DeepInfra {
	baseURL = strings.TrimRight(baseURL, "/")
	return &DeepInfra{
		BaseURL: baseURL,
		chat:    &provider.OpenAICompat{BaseURL: baseURL + "/v1/openai"},
		client:  &http.Client{Timeout: 60 * time.Second},
	}
}

func (d *DeepInfra) Info() provider.Info {
	return provider.Info{
		ID:      ID,
		Name:    "DeepInfra",
		KeyHelp: "Create one at deepinfra.com → Dashboard → API keys.",
		ZDRNote: "ZDR models are hosted by DeepInfra itself: prompts are processed in memory and never stored. Partner-served models (e.g. Google, Anthropic) are not ZDR.",
	}
}

func (d *DeepInfra) ChatStream(ctx context.Context, apiKey string, req provider.ChatRequest, onDelta func(provider.Delta)) (*provider.Result, error) {
	return d.chat.ChatStream(ctx, apiKey, req, onDelta)
}

// modelOut mirrors the fields of DeepInfra's ModelOut that we use.
type modelOut struct {
	ModelName    string          `json:"model_name"`
	Type         string          `json:"type"`
	ReportedType string          `json:"reported_type"`
	Description  string          `json:"description"`
	Tags         []string        `json:"tags"`
	Pricing      json.RawMessage `json:"pricing"`
	MaxTokens    *int            `json:"max_tokens"`
	Deprecated   *int64          `json:"deprecated"`
	ReplacedBy   *string         `json:"replaced_by"`
	ZDR          bool            `json:"zdr"`
}

type tokenPricing struct {
	CentsPerInputToken  float64 `json:"cents_per_input_token"`  // list price
	CentsPerOutputToken float64 `json:"cents_per_output_token"` // list price
	// Discount is the fraction off list currently applied to every token type
	// (DeepInfra's "51% off"); the usage `estimated_cost` already reflects it.
	Discount *float64 `json:"discount"`
	// CachedRate is the cached-input price as a fraction of the input price.
	CachedRate *float64 `json:"rate_per_input_token_cached"`
}

func (d *DeepInfra) ListModels(ctx context.Context, apiKey string) ([]store.SyncedModel, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.BaseURL+"/models/list", nil)
	if err != nil {
		return nil, err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, provider.ReadAPIError(resp)
	}
	var list []modelOut
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, fmt.Errorf("decode DeepInfra model list: %w", err)
	}
	return convert(list), nil
}

func convert(list []modelOut) []store.SyncedModel {
	out := make([]store.SyncedModel, 0, len(list))
	now := time.Now().Unix()
	seen := map[string]bool{}
	for _, m := range list {
		if m.ModelName == "" || seen[m.ModelName] {
			continue
		}
		if m.ReportedType != "text-generation" && m.Type != "text-generation" {
			continue
		}
		seen[m.ModelName] = true
		sm := store.SyncedModel{
			Name:        m.ModelName,
			Description: truncate(m.Description, 500),
			ZDR:         m.ZDR,
			// `deprecated` is a unix time; future values are scheduled deprecations.
			Deprecated:     m.Deprecated != nil && *m.Deprecated > 0 && *m.Deprecated <= now,
			SupportsVision: supportsVision(m.Tags),
			SupportsTools:  supportsTools(m.Tags),
			Reasoning:      reasoningMode(m.Tags),
		}
		if sm.Deprecated && m.ReplacedBy != nil {
			sm.ReplacedBy = *m.ReplacedBy
		}
		if m.MaxTokens != nil {
			sm.ContextLength = *m.MaxTokens
		}
		var p tokenPricing
		if len(m.Pricing) > 0 && json.Unmarshal(m.Pricing, &p) == nil {
			mult := 1.0
			if p.Discount != nil && *p.Discount > 0 && *p.Discount < 1 {
				sm.Discount = *p.Discount
				mult = 1 - *p.Discount
			}
			sm.InputCentsPerMTok = p.CentsPerInputToken * 1e6 * mult
			sm.OutputCentsPerMTok = p.CentsPerOutputToken * 1e6 * mult
			if p.CachedRate != nil && *p.CachedRate > 0 {
				sm.CachedInputCentsPerMTok = sm.InputCentsPerMTok * *p.CachedRate
			}
		}
		out = append(out, sm)
	}
	return out
}

// supportsVision: DeepInfra tags image-input models "multimodal" (audio and
// video input have their own tags). Checked live (Dec 2026): DeepSeek
// V4.1 Flash (tagged) described an image; DeepSeek V4 Flash (untagged) was
// refused with "does not accept image input".
func supportsVision(tags []string) bool {
	return slices.Contains(tags, "multimodal") || slices.Contains(tags, "vision")
}

// supportsTools: checked live (Dec 2026): a "tools" model made a tool call;
// Mistral Small 24B 2501 (untagged) was refused with "Tool calling is not
// supported".
func supportsTools(tags []string) bool {
	return slices.Contains(tags, "tools")
}

// reasoningMode reads DeepInfra's tags. Checked live (Dec 2026) with
// reasoning_effort: models tagged "can-disable-reasoning" (DeepSeek V4,
// Gemma 4) or hybrid "reasoning"+"non-reasoning" (Qwen3) stop reasoning with
// "none"; gpt-oss (just "reasoning") keeps reasoning, only less.
func reasoningMode(tags []string) string {
	if !slices.Contains(tags, "reasoning") {
		return store.ReasoningNone
	}
	if slices.Contains(tags, "can-disable-reasoning") || slices.Contains(tags, "non-reasoning") {
		return store.ReasoningToggle
	}
	return store.ReasoningEffort
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
