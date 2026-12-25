package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatStreamParsesContentToolsUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		if req["stream"] != true {
			t.Error("stream not requested")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		chunks := []string{
			`{"choices":[{"delta":{"reasoning_content":"thinking"}}]}`,
			`{"choices":[{"delta":{"content":"Hel"}}]}`,
			`{"choices":[{"delta":{"content":"lo"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"web_search","arguments":"{\"qu"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ery\":\"x\"}"}}]},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"estimated_cost":0.0001}}`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	var got strings.Builder
	res, err := (&OpenAICompat{BaseURL: srv.URL}).ChatStream(context.Background(), "k", ChatRequest{Model: "m"}, func(d Delta) {
		got.WriteString(d.Content)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "Hello" || res.Content != "Hello" || res.Reasoning != "thinking" {
		t.Fatalf("content %q reasoning %q", res.Content, res.Reasoning)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Function.Arguments != `{"query":"x"}` || res.ToolCalls[0].ID != "c1" {
		t.Fatalf("tool calls %+v", res.ToolCalls)
	}
	if res.Usage == nil || res.Usage.PromptTokens != 10 || res.FinishReason != "tool_calls" {
		t.Fatalf("usage %+v finish %q", res.Usage, res.FinishReason)
	}
}

func TestChatStreamAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"detail":{"error":"Invalid API key"}}`))
	}))
	defer srv.Close()
	_, err := (&OpenAICompat{BaseURL: srv.URL}).ChatStream(context.Background(), "bad", ChatRequest{}, func(Delta) {})
	if err == nil || !strings.Contains(err.Error(), "Invalid API key") || !strings.Contains(err.Error(), "401") {
		t.Fatalf("got %v", err)
	}
}

// An error can also come once the reply has started.
func TestChatStreamErrorInStream(t *testing.T) {
	for body, want := range map[string]int{
		`{"error":{"message":"busy","code":429}}`:                 429,
		`{"error":{"message":"busy","code":"rate_limited"}}`:      200,
		`{"error":{"message":"busy"},"choices":[]}`:               200,
		`{"error":{"message":"busy","code":1301},"choices":null}`: 200,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\ndata: " + body + "\n\n"))
		}))
		_, err := (&OpenAICompat{BaseURL: srv.URL}).ChatStream(context.Background(), "k", ChatRequest{}, func(Delta) {})
		srv.Close()
		var api *APIError
		if !errors.As(err, &api) || api.Status != want || api.Message != "busy" {
			t.Errorf("%s: %v, want status %d", body, err, want)
		}
	}
}
