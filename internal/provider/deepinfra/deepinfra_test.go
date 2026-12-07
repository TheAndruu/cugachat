package deepinfra

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// testdata/models_list.json is a trimmed real /models/list response.
func TestListModelsFiltersAndFlags(t *testing.T) {
	fixture, err := os.ReadFile("testdata/models_list.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models/list" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("missing auth header")
		}
		w.Write(fixture)
	}))
	defer srv.Close()

	models, err := New(srv.URL).ListModels(context.Background(), "k")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]bool{}
	for _, m := range models {
		byName[m.Name] = true
	}
	if byName["XpucT/Deliberate"] || byName["sentence-transformers/clip-ViT-B-32"] {
		t.Fatal("non-text models must be filtered out")
	}
	if len(models) != 4 {
		t.Fatalf("want 4 text models, got %d", len(models))
	}
	for _, m := range models {
		switch m.Name {
		case "anthropic/claude-3-7-sonnet-latest", "ByteDance/Seed-2.0-pro":
			if m.ZDR {
				t.Errorf("%s is partner-served and must not be ZDR", m.Name)
			}
		case "Qwen/Qwen3-VL-4B-Instruct":
			if !m.ZDR || !m.SupportsVision || !m.SupportsTools {
				t.Errorf("Qwen VL flags wrong: %+v", m)
			}
			// List $0.10/$0.60 per 1M with 50% off: show what's actually charged.
			if !near(m.InputCentsPerMTok, 5) || !near(m.OutputCentsPerMTok, 30) || !near(m.CachedInputCentsPerMTok, 0.5) || m.Discount != 0.5 {
				t.Errorf("Qwen VL discounted prices wrong: %+v", m)
			}
		case "zai-org/GLM-4.7-Flash":
			if !m.ZDR || m.SupportsVision || !m.SupportsTools || m.InputCentsPerMTok <= 0 || m.ContextLength <= 0 {
				t.Errorf("GLM flags wrong: %+v", m)
			}
			// The fixture's deprecation timestamp is in the past and names a replacement.
			if !m.Deprecated || m.ReplacedBy == "" {
				t.Errorf("GLM should be deprecated with a replacement: %+v", m)
			}
		}
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestReasoningMode(t *testing.T) {
	cases := []struct {
		tags []string
		want string
	}{
		{[]string{"tools", "non-reasoning"}, ""},                                // e.g. Llama 3.3
		{[]string{"tools", "reasoning"}, "effort"},                              // gpt-oss: "none" doesn't stop it
		{[]string{"reasoning", "can-disable-reasoning"}, "toggle"},              // DeepSeek V4, Gemma 4
		{[]string{"reasoning", "non-reasoning", "structured-output"}, "toggle"}, // hybrid Qwen3
		{nil, ""},
	}
	for _, c := range cases {
		if got := reasoningMode(c.tags); got != c.want {
			t.Errorf("reasoningMode(%v) = %q, want %q", c.tags, got, c.want)
		}
	}
}

// Tags as DeepInfra lists them (Dec 2026); the untagged cases were confirmed
// live to be refused by the API.
func TestSupportsVision(t *testing.T) {
	cases := []struct {
		tags []string
		want bool
	}{
		{[]string{"multimodal", "reasoning", "tools"}, true},             // DeepSeek V4.1 Flash
		{[]string{"ocr", "tools", "multimodal"}, true},                   // Qwen3-VL, Gemma 3
		{[]string{"tools", "multimodal", "input-video"}, true},           // Qwen3.5
		{[]string{"vision"}, true},                                       // older listings
		{[]string{"tools", "reasoning", "can-disable-reasoning"}, false}, // DeepSeek V4 Flash
		{[]string{"input-audio"}, false},                                 // audio isn't images
		{nil, false},
	}
	for _, c := range cases {
		if got := supportsVision(c.tags); got != c.want {
			t.Errorf("supportsVision(%v) = %v, want %v", c.tags, got, c.want)
		}
	}
}

func TestSupportsTools(t *testing.T) {
	cases := []struct {
		tags []string
		want bool
	}{
		{[]string{"multimodal", "tools"}, true},
		{[]string{"tools"}, true},
		{[]string{"json", "structured-output"}, false}, // Mistral Small 24B 2501
		{nil, false},
	}
	for _, c := range cases {
		if got := supportsTools(c.tags); got != c.want {
			t.Errorf("supportsTools(%v) = %v, want %v", c.tags, got, c.want)
		}
	}
}
