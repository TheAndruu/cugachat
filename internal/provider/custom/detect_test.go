package custom

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"cugachat/internal/provider"
)

// serve answers each "METHOD /path?query" with a canned body. A POST's body
// is added to its key, as for Ollama's /api/show.
func serve(t *testing.T, kind string, routes map[string]string) *Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.RequestURI()
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			key += " " + string(b)
		}
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("%s without the key", key)
		}
		body, ok := routes[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return &Server{Kind: kind, Name: "Test", BaseURL: srv.URL + "/v1"}
}

// check compares models as name → JSON of the details.
func check(t *testing.T, s *Server, wantDetails bool, want map[string]string) {
	t.Helper()
	models, details, err := s.Models(context.Background(), "k")
	if err != nil || details != wantDetails {
		t.Fatalf("details %v, err %v", details, err)
	}
	if len(models) != len(want) {
		t.Errorf("got %d models, want %d: %+v", len(models), len(want), models)
	}
	for _, m := range models {
		b, _ := json.Marshal(m.DetectedDetails)
		if string(b) != want[m.Name] {
			t.Errorf("%s:\n got %s\nwant %s", m.Name, b, want[m.Name])
		}
	}
}

func TestOpenRouter(t *testing.T) {
	s := serve(t, OpenRouter, map[string]string{"GET /v1/models": `{"data":[
		{"id":"a/forced","context_length":1048576,"architecture":{"input_modalities":["text"],"output_modalities":["text"]},
		 "pricing":{"prompt":"0.0000001","completion":"0.0000004","input_cache_read":"0.00000001"},"top_provider":{"context_length":131072},
		 "supported_parameters":["reasoning","reasoning_effort","tools"],"reasoning":{"mandatory":true,"supported_efforts":["high","low"]}},
		{"id":"a/optional","context_length":8192,"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]},
		 "pricing":{"prompt":"0","completion":"0"},"top_provider":{"context_length":null},"supported_parameters":["reasoning"],"reasoning":{"mandatory":false}},
		{"id":"a/fixed","context_length":8192,"pricing":{"prompt":"-1","completion":"-1"},"supported_parameters":["reasoning"],"reasoning":{"mandatory":true}},
		{"id":"a/any","supported_parameters":["reasoning"],"reasoning":{"mandatory":true,"supported_efforts":null}},
		{"id":"a/none","supported_parameters":["reasoning"],"reasoning":{"mandatory":true,"supported_efforts":[]}},
		{"id":"a/music","architecture":{"input_modalities":["text"],"output_modalities":["audio"]},"supported_parameters":[]}]}`})
	check(t, s, true, map[string]string{
		"a/forced":   `{"context_length":131072,"supports_tools":true,"supports_vision":false,"reasoning":"effort","input_cents_per_mtok":10,"output_cents_per_mtok":40,"cached_input_cents_per_mtok":1}`,
		"a/optional": `{"context_length":8192,"supports_tools":false,"supports_vision":true,"reasoning":"toggle","input_cents_per_mtok":0,"output_cents_per_mtok":0}`,
		"a/any":      `{"supports_tools":false,"reasoning":"effort"}`,
		"a/none":     `{"supports_tools":false,"reasoning":""}`,
		"a/fixed":    `{"context_length":8192,"supports_tools":false,"reasoning":""}`,
	})
}

func TestOpenRouterReportsCost(t *testing.T) {
	for kind, want := range map[string]float64{OpenRouter: 0.95, OpenAI: 0} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"cost\":0.95}}\n\ndata: [DONE]\n\n")
		}))
		res, err := (&Server{Kind: kind, BaseURL: srv.URL}).ChatStream(context.Background(), "", provider.ChatRequest{Model: "m"}, func(provider.Delta) {})
		if err != nil || res.Usage.EstimatedCost != want {
			t.Errorf("%s: %+v %v", kind, res, err)
		}
		srv.Close()
	}
}

func TestOllama(t *testing.T) {
	s := serve(t, Ollama, map[string]string{
		"GET /v1/models": `{"data":[{"id":"gemma4:latest"},{"id":"gpt-oss:20b"},{"id":"levels:1"},{"id":"embed:latest"},{"id":"broken:1"}]}`,
		"GET /api/ps":    `{"models":[{"name":"gemma4:latest","model":"gemma4:latest","context_length":4096}]}`,
		`POST /api/show {"model":"gemma4:latest"}`: `{"parameters":"temperature 0.7\nnum_ctx 2048","capabilities":["completion","thinking","vision"],
			"thinking":{"values":[false,true],"default":true},"details":{"family":"gemma4"},"model_info":{"gemma4.context_length":131072,"gemma4.embedding_length":2560}}`,
		`POST /api/show {"model":"gpt-oss:20b"}`:  `{"parameters":"num_ctx                        16384","capabilities":["completion","tools","thinking"],"details":{"family":"gptoss"},"model_info":{"gptoss.context_length":8192}}`,
		`POST /api/show {"model":"levels:1"}`:     `{"capabilities":["completion","thinking"],"thinking":{"values":["low","high"],"default":"low"},"model_info":{"x.context_length":40960}}`,
		`POST /api/show {"model":"embed:latest"}`: `{"capabilities":["embedding"]}`,
	})
	check(t, s, true, map[string]string{
		// What it's running with beats what's configured; neither is the maximum.
		"gemma4:latest": `{"context_length":4096,"supports_tools":false,"supports_vision":true,"reasoning":"toggle","max_context_length":131072}`,
		"gpt-oss:20b":   `{"context_length":8192,"supports_tools":true,"supports_vision":false,"reasoning":"effort","max_context_length":8192}`,
		"levels:1":      `{"supports_tools":false,"supports_vision":false,"reasoning":"effort","max_context_length":40960}`,
		"broken:1":      `{}`,
	})
	for name, want := range map[string]int{"gemma4": 4096, "gemma4:latest": 4096, "levels:1": 0} {
		if n := s.LoadedContext(context.Background(), "k", name); n != want {
			t.Errorf("loaded %s: %d, want %d", name, n, want)
		}
	}
}

func TestLMStudio(t *testing.T) {
	s := serve(t, LMStudio, map[string]string{
		"GET /v1/models": `{"data":[{"id":"google/gemma"},{"id":"gpt-oss"},{"id":"nomic"},{"id":"new"}]}`,
		"GET /api/v1/models": `{"models":[
			{"type":"llm","key":"google/gemma","loaded_instances":[{"id":"google/gemma:2","config":{"context_length":8192}},{"id":"google/gemma","config":{"context_length":4096}}],
			 "max_context_length":262144,"capabilities":{"vision":true,"trained_for_tool_use":true,"reasoning":{"allowed_options":["off","on"],"default":"on"}}},
			{"type":"llm","key":"gpt-oss","loaded_instances":[],"max_context_length":131072,"capabilities":{"vision":false,"trained_for_tool_use":true,"reasoning":{"allowed_options":["low","medium","high"]}}},
			{"type":"embedding","key":"nomic","loaded_instances":[],"max_context_length":2048}]}`,
	})
	check(t, s, true, map[string]string{
		"google/gemma": `{"context_length":4096,"supports_tools":true,"supports_vision":true,"max_context_length":262144}`,
		"gpt-oss":      `{"supports_tools":true,"supports_vision":false,"reasoning":"effort","max_context_length":131072}`,
		"new":          `{}`,
	})
	if n := s.LoadedContext(context.Background(), "k", "google/gemma:2"); n != 8192 {
		t.Errorf("loaded: %d", n)
	}
}

func TestLlamaCPP(t *testing.T) {
	one := serve(t, LlamaCPP, map[string]string{
		"GET /v1/models": `{"data":[{"id":"m.gguf","architecture":{"input_modalities":["text"],"output_modalities":["text"]},"meta":{"n_ctx_train":131072}}]}`,
		"GET /props":     `{"default_generation_settings":{"n_ctx":16384},"modalities":{"vision":true},"chat_template_caps":{"supports_tools":true,"supports_tool_calls":true,"supports_reasoning_effort":true,"reasoning_effort_levels":["low","high"],"reasoning_effort_rejected":["max"]}}`,
	})
	check(t, one, true, map[string]string{
		"m.gguf": `{"context_length":16384,"supports_tools":true,"supports_vision":true,"reasoning":"toggle","max_context_length":131072}`,
	})
	// Managing several models: only loaded ones are asked, so none gets loaded.
	many := serve(t, LlamaCPP, map[string]string{
		"GET /v1/models": `{"data":[{"id":"a/b:Q4","status":{"value":"loaded"}},{"id":"idle","status":{"value":"unloaded"},"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}},
			{"id":"tts","status":{"value":"unloaded"},"architecture":{"input_modalities":["text"],"output_modalities":["audio"]}}]}`,
		"GET /props?autoload=false&model=a%2Fb%3AQ4": `{"default_generation_settings":{"n_ctx":4096},"chat_template_caps":{"supports_reasoning_effort":true,"reasoning_effort_rejected":["medium"]}}`,
	})
	check(t, many, true, map[string]string{
		"a/b:Q4": `{"context_length":4096,"reasoning":""}`,
		"idle":   `{"supports_vision":true}`,
	})
}

func TestVLLMAndOthers(t *testing.T) {
	list := `{"data":[{"id":"m","max_model_len":32768}]}`
	check(t, serve(t, VLLM, map[string]string{"GET /v1/models": list}), true, map[string]string{"m": `{"context_length":32768}`})
	check(t, serve(t, OpenAI, map[string]string{"GET /v1/models": list}), true, map[string]string{"m": `{}`})
	// The wrong kind still lists models, without details.
	plain := map[string]string{"GET /v1/models": `{"data":[{"id":"m"}]}`}
	for _, kind := range []string{OpenRouter, Ollama, LMStudio, LlamaCPP, VLLM} {
		t.Run(kind, func(t *testing.T) { check(t, serve(t, kind, plain), false, map[string]string{"m": `{}`}) })
	}
}
