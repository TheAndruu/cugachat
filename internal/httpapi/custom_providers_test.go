package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cugachat/internal/store"
)

// fakeOpenAI is an OpenAI-compatible server like Ollama or llama.cpp.
type fakeOpenAI struct {
	*httptest.Server
	mu     sync.Mutex
	key    string   // required when set
	models []string // nil: no model list
	newer  bool     // refuses max_tokens, like OpenAI's newer models
	chats  []map[string]any
	auths  []string
}

func newFakeOpenAI(t *testing.T, models ...string) *fakeOpenAI {
	f := &fakeOpenAI{models: models}
	mux := http.NewServeMux()
	auth := func(w http.ResponseWriter, r *http.Request) bool {
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		if f.key != "" && r.Header.Get("Authorization") != "Bearer "+f.key {
			w.WriteHeader(401)
			io.WriteString(w, `{"error":{"message":"bad key"}}`)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !auth(w, r) {
			return
		}
		if f.models == nil {
			http.NotFound(w, r)
			return
		}
		data := []map[string]string{}
		for _, m := range f.models {
			data = append(data, map[string]string{"id": m})
		}
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !auth(w, r) {
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.chats = append(f.chats, body)
		if f.newer && body["max_tokens"] != nil {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"Unsupported parameter: 'max_tokens'. Use 'max_completion_tokens' instead."}}`)
			return
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hi from %s\"}}]}\n\n", body["model"])
		io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1000000,\"completion_tokens\":1000000}}\n\ndata: [DONE]\n\n")
	})
	mux.HandleFunc("/moved/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/v1/"+strings.TrimPrefix(r.URL.Path, "/moved/"), http.StatusTemporaryRedirect)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (h *harness) addProvider(c *http.Client, name, url, key string) providerStatus {
	h.t.Helper()
	var p providerStatus
	if code := h.do(c, "POST", "/api/admin/providers", map[string]string{"name": name, "base_url": url, "api_key": key}, &p); code != 201 || !p.Custom || !p.Configured {
		h.t.Fatalf("add provider %s: %d %+v", name, code, p)
	}
	return p
}

func (h *harness) syncOne(c *http.Client, id string) (int, SyncSummary) {
	var res SyncSummary
	return h.do(c, "POST", "/api/admin/models/sync?provider="+id, nil, &res), res
}

func (h *harness) model(c *http.Client, provider, name string) *store.Model {
	var all []*store.Model
	h.do(c, "GET", "/api/admin/models", nil, &all)
	for _, m := range all {
		if m.Provider == provider && m.Name == name {
			return m
		}
	}
	return nil
}

func (h *harness) patchModel(c *http.Client, id int64, body map[string]any) int {
	return h.do(c, "PATCH", fmt.Sprintf("/api/admin/models/%d", id), body, nil)
}

func (h *harness) chatWith(c *http.Client, modelID int64) *store.Message {
	h.t.Helper()
	conv := h.newChat(c)
	var sent sendResp
	if code := h.do(c, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "hi", "model_id": modelID}, &sent); code != 201 {
		h.t.Fatalf("send: %d", code)
	}
	h.stream(c, sent.AssistantMessage.ID, "")
	m, err := h.chat.Store.GetMessage(context.Background(), sent.AssistantMessage.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

func TestCustomProviders(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.setupAdmin() // ZDR-only is on, with a DeepInfra model enabled
	ollama := newFakeOpenAI(t, "llama", "test/zdr-model")
	paid := newFakeOpenAI(t, "llama")
	paid.key = "k1"

	// Trailing slashes and a pasted endpoint are cleaned up; no key is fine.
	a := h.addProvider(admin, "Ollama", ollama.URL+"/v1/chat/completions/", "")
	if a.BaseURL != ollama.URL+"/v1" || a.HasKey {
		t.Fatalf("provider %+v", a)
	}
	b := h.addProvider(admin, "Paid", paid.URL+"/v1", "k1")
	if !b.HasKey || b.Last4 != "" {
		t.Fatalf("a short key's ending must not be shown: %+v", b)
	}
	for _, bad := range []map[string]string{
		{"name": "ollama", "base_url": ollama.URL},
		{"name": "", "base_url": ollama.URL},
		{"name": "x", "base_url": "ftp://x"},
		{"name": "x", "base_url": "http://u:p@x/v1"},
		{"name": "x", "base_url": "http://x/v1?key=1"},
		{"name": "x", "base_url": ollama.URL, "api_key": "a b"},
		{"name": "Fake deepinfra", "base_url": ollama.URL},
	} {
		if code := h.do(admin, "POST", "/api/admin/providers", bad, nil); code != 400 && code != 409 {
			t.Errorf("%v: %d", bad, code)
		}
	}

	if code, res := h.syncOne(admin, a.ID); code != 200 || res.Added != 2 {
		t.Fatalf("sync one: %d %+v", code, res)
	}
	if code := h.do(admin, "POST", "/api/admin/models/sync", nil, nil); code != 200 {
		t.Fatalf("sync all: %d", code)
	}

	// The admin vouches for these, so ZDR-only doesn't stop them.
	la, lb := h.model(admin, a.ID, "llama"), h.model(admin, b.ID, "llama")
	twin := h.model(admin, a.ID, "test/zdr-model") // same name as DeepInfra's
	for _, m := range []*store.Model{la, lb, twin} {
		if code := h.patchModel(admin, m.ID, map[string]any{"enabled": true}); code != 200 {
			t.Fatalf("enable %s: %d", m.Name, code)
		}
	}
	h.do(admin, "PUT", "/api/admin/settings", map[string]any{"zdr_only": false}, nil)
	h.do(admin, "PUT", "/api/admin/settings", map[string]any{"zdr_only": true, "default_model_id": la.ID, "title_model_id": la.ID}, nil)
	var list []userModel
	h.do(admin, "GET", "/api/models", nil, &list)
	byProvider := map[string]int{}
	for _, m := range list {
		byProvider[m.Provider]++
	}
	if len(list) != 4 || byProvider["Ollama"] != 2 || byProvider["Paid"] != 1 || byProvider["Fake deepinfra"] != 1 {
		t.Fatalf("user models %+v", list)
	}

	// Details are the admin's, and a sync keeps them.
	if code := h.patchModel(admin, lb.ID, map[string]any{"context_length": 5}); code != 400 {
		t.Fatalf("tiny context: %d", code)
	}
	if code := h.patchModel(admin, lb.ID, map[string]any{"reasoning": "bogus"}); code != 400 {
		t.Fatalf("bad reasoning: %d", code)
	}
	h.patchModel(admin, lb.ID, map[string]any{"context_length": 8192, "supports_vision": true, "supports_tools": true, "reasoning": "effort",
		"input_cents_per_mtok": 10, "output_cents_per_mtok": 20})
	h.syncOne(admin, b.ID)
	if m := h.model(admin, b.ID, "llama"); m.ContextLength != 8192 || !m.SupportsVision || !m.SupportsTools || m.Reasoning != "effort" || !m.Enabled {
		t.Fatalf("after sync %+v", m)
	}

	// Each chat goes to its own server, with its own key or none.
	if m := h.chatWith(admin, la.ID); m.Content != "Hi from llama" || m.Provider != a.ID {
		t.Fatalf("ollama reply %+v", m)
	}
	if m := h.chatWith(admin, lb.ID); m.Content != "Hi from llama" || m.Provider != b.ID {
		t.Fatalf("paid reply %+v", m)
	}
	ollama.mu.Lock()
	for _, x := range ollama.auths {
		if x != "" {
			t.Errorf("keyless server got %q", x)
		}
	}
	ollama.mu.Unlock()

	// Usage tells the two llamas apart and uses the admin's prices.
	usage := func() map[string]float64 {
		var u struct {
			Rows []store.UsageSummary `json:"rows"`
		}
		h.do(admin, "GET", "/api/admin/usage", nil, &u)
		out := map[string]float64{}
		for _, r := range u.Rows {
			out[r.ProviderName+"/"+r.ModelName] += r.CostCents
		}
		return out
	}
	if u := usage(); u["Paid/llama"] != 30 || u["Ollama/llama"] != 0 || len(u) != 2 {
		t.Fatalf("usage %v", u)
	}

	// A model the server drops is turned off.
	ollama.mu.Lock()
	ollama.models = []string{"llama"}
	ollama.mu.Unlock()
	if _, res := h.syncOne(admin, a.ID); len(res.AutoDisabled) != 1 || res.AutoDisabled[0] != "test/zdr-model" {
		t.Fatalf("auto-disabled %+v", res)
	}

	// Turned off: chats say so without the address, and models stay.
	addr := strings.TrimPrefix(ollama.URL, "http://")
	ollama.Close()
	if m := h.chatWith(admin, la.ID); m.Status != "error" || !strings.Contains(m.Error, "Ollama can't be reached") || strings.Contains(m.Error, addr) {
		t.Fatalf("offline reply %+v", m)
	}
	if code, _ := h.syncOne(admin, a.ID); code != 502 || !h.model(admin, a.ID, "llama").Enabled {
		t.Fatalf("offline sync: %d", code)
	}
	if code := h.do(admin, "POST", "/api/admin/providers/test", map[string]string{"id": a.ID}, nil); code != 502 {
		t.Fatalf("offline test: %d", code)
	}

	// Removing it takes its models along, and nothing points at them.
	if code := h.do(admin, "DELETE", "/api/admin/providers/"+a.ID, nil, nil); code != 204 {
		t.Fatalf("remove: %d", code)
	}
	if h.model(admin, a.ID, "llama") != nil {
		t.Fatal("models left behind")
	}
	var st store.SystemSettings
	h.do(admin, "GET", "/api/admin/settings", nil, &st)
	if st.DefaultModelID != 0 || st.TitleModelID != 0 || !st.ZDROnly {
		t.Fatalf("settings %+v", st)
	}
	if _, ok := usage()["Ollama/llama"]; !ok {
		t.Fatal("usage lost the removed provider's name")
	}
	h.addProvider(admin, "Ollama", "http://127.0.0.1:1/v1", "") // the name is free again
	if code := h.do(admin, "DELETE", "/api/admin/providers/"+a.ID, nil, nil); code != 404 {
		t.Fatalf("remove twice: %d", code)
	}
}

func TestCustomProviderKeyStaysWithItsServer(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.setupAdmin()
	home, other := newFakeOpenAI(t, "m"), newFakeOpenAI(t, "m")
	home.key = "secret-key-9876"
	p := h.addProvider(admin, "Home", home.URL+"/v1", home.key)
	if p.Last4 != "9876" {
		t.Fatalf("%+v", p)
	}
	save := func(body map[string]any) int {
		return h.do(admin, "PATCH", "/api/admin/providers/"+p.ID, body, nil)
	}
	test := func(body map[string]any) int {
		return h.do(admin, "POST", "/api/admin/providers/test", body, nil)
	}
	if code := save(map[string]any{"name": "Home", "base_url": other.URL + "/v1"}); code != 400 {
		t.Fatalf("moved the key: %d", code)
	}
	if code := test(map[string]any{"id": p.ID, "base_url": other.URL + "/v1"}); code != 400 {
		t.Fatalf("tested with the key elsewhere: %d", code)
	}
	if len(other.auths) != 0 {
		t.Fatalf("the other server was contacted: %v", other.auths)
	}
	// The same server, renamed, keeps its key.
	if code := save(map[string]any{"name": "House", "base_url": home.URL + "/v1/"}); code != 200 || test(map[string]any{"id": p.ID}) != 200 {
		t.Fatalf("rename: %d", code)
	}
	// Redirects aren't followed: they could lead anywhere.
	if code := test(map[string]any{"id": p.ID, "base_url": home.URL + "/moved"}); code != 502 {
		t.Fatalf("redirect: %d", code)
	}
	if code := save(map[string]any{"name": "House", "base_url": other.URL + "/v1", "remove_key": true}); code != 200 || test(map[string]any{"id": p.ID}) != 200 {
		t.Fatalf("move without the key: %d", code)
	}
	if len(other.auths) != 1 || other.auths[0] != "" {
		t.Fatalf("other server got %v", other.auths)
	}
}

func TestModelsAddedByName(t *testing.T) {
	h := newHarness(t)
	admin, zdrID := h.setupAdmin()
	srv := newFakeOpenAI(t)
	srv.models, srv.newer = nil, true
	p := h.addProvider(admin, "Bare", srv.URL+"/v1", "")
	var res struct {
		HasList bool `json:"has_list"`
	}
	if code := h.do(admin, "POST", "/api/admin/providers/test", map[string]string{"base_url": srv.URL + "/v1"}, &res); code != 200 || res.HasList {
		t.Fatalf("test without a list: %d %+v", code, res)
	}
	var m store.Model
	if code := h.do(admin, "POST", "/api/admin/models", map[string]string{"provider": p.ID, "name": " typed "}, &m); code != 201 || m.Name != "typed" || !m.Manual {
		t.Fatalf("add: %d %+v", code, m)
	}
	if code := h.do(admin, "POST", "/api/admin/models", map[string]string{"provider": "deepinfra", "name": "x"}, nil); code != 404 {
		t.Fatalf("built-in providers list their own: %d", code)
	}
	h.patchModel(admin, m.ID, map[string]any{"enabled": true})
	if code, _ := h.syncOne(admin, p.ID); code != 200 {
		t.Fatalf("sync without a list: %d", code)
	}
	// Later the server lists other models; the typed one stays on.
	srv.mu.Lock()
	srv.models = []string{"listed"}
	srv.mu.Unlock()
	h.syncOne(admin, p.ID)
	if got := h.model(admin, p.ID, "typed"); got == nil || !got.Enabled || !got.Available {
		t.Fatalf("typed model %+v", got)
	}
	// Title requests limit tokens, which this server only takes under the newer name.
	conv := h.newChat(admin)
	var sent sendResp
	h.do(admin, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "my question", "model_id": m.ID}, &sent)
	h.stream(admin, sent.AssistantMessage.ID, "")
	h.waitTitle(admin, conv, "Hi from typed")

	for id, want := range map[int64]int{m.ID: 204, zdrID: 404, h.model(admin, p.ID, "listed").ID: 404} {
		if code := h.do(admin, "DELETE", fmt.Sprintf("/api/admin/models/%d", id), nil, nil); code != want {
			t.Errorf("delete %d: %d, want %d", id, code, want)
		}
	}
	user := h.client()
	if code := h.do(user, "POST", "/api/admin/providers", map[string]string{"name": "x", "base_url": srv.URL}, nil); code != 401 {
		t.Fatalf("signed out: %d", code)
	}
}

func (h *harness) waitTitle(c *http.Client, conv, want string) {
	h.t.Helper()
	var got string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var d struct {
			Conversation store.Conversation `json:"conversation"`
		}
		h.do(c, "GET", "/api/conversations/"+conv, nil, &d)
		if got = d.Conversation.Title; got == want {
			return
		}
	}
	h.t.Fatalf("title %q, want %q", got, want)
}

// Details come from the server, unless the admin sets them.
func TestDetectedDetails(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.setupAdmin()
	var mu sync.Mutex
	loaded, most, vision := 0, 131072, `,"vision"`
	mux := http.NewServeMux()
	on := func(pattern string, f func() string) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			io.WriteString(w, f())
		})
	}
	on("GET /v1/models", func() string { return `{"data":[{"id":"m:1"}]}` })
	on("POST /api/show", func() string {
		return fmt.Sprintf(`{"capabilities":["completion","tools"%s],"model_info":{"x.context_length":%d}}`, vision, most)
	})
	on("GET /api/ps", func() string {
		if loaded == 0 {
			return `{"models":[]}`
		}
		return fmt.Sprintf(`{"models":[{"model":"m:1","context_length":%d}]}`, loaded)
	})
	on("POST /v1/chat/completions", func() string {
		loaded = 4096 // the first chat loads the model
		return "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"}}]}\n\ndata: [DONE]\n\n"
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	if code := h.do(admin, "POST", "/api/admin/providers", map[string]string{"kind": "nope", "name": "x", "base_url": srv.URL}, nil); code != 400 {
		t.Fatalf("unknown kind: %d", code)
	}
	var p providerStatus
	// A known kind's address doesn't need /v1.
	if code := h.do(admin, "POST", "/api/admin/providers", map[string]string{"kind": "ollama", "name": "Ollama", "base_url": srv.URL + "/"}, &p); code != 201 || p.Kind != "ollama" || p.BaseURL != srv.URL+"/v1" {
		t.Fatalf("add: %d %+v", code, p)
	}
	var tested struct {
		HasDetails bool `json:"has_details"`
	}
	if code := h.do(admin, "POST", "/api/admin/providers/test", map[string]string{"id": p.ID}, &tested); code != 200 || !tested.HasDetails {
		t.Fatalf("test: %d %+v", code, tested)
	}
	// Saving can't change the kind.
	h.do(admin, "PATCH", "/api/admin/providers/"+p.ID, map[string]string{"kind": "vllm", "name": "Ollama", "base_url": srv.URL}, &p)
	if p.Kind != "ollama" {
		t.Fatalf("kind changed: %+v", p)
	}

	sync := func() *store.Model {
		t.Helper()
		if code, res := h.syncOne(admin, p.ID); code != 200 {
			t.Fatalf("sync: %d %+v", code, res)
		}
		return h.model(admin, p.ID, "m:1")
	}
	m := sync()
	if !m.SupportsTools || !m.SupportsVision || m.ContextLength != 0 || m.Detected.MaxContextLength != 131072 || len(m.Edited) != 0 {
		t.Fatalf("first sync %+v", m)
	}

	// The admin's choice survives a sync; the rest keeps following the server.
	h.patchModel(admin, m.ID, map[string]any{"enabled": true, "supports_tools": false})
	mu.Lock()
	vision = ""
	mu.Unlock()
	if m = sync(); m.SupportsTools || m.SupportsVision || !*m.Detected.SupportsTools || !slices.Equal(m.Edited, []string{"supports_tools"}) {
		t.Fatalf("after edit %+v", m)
	}
	h.patchModel(admin, m.ID, map[string]any{"reset": []string{"supports_tools", "enabled", "bogus"}})
	if m = h.model(admin, p.ID, "m:1"); !m.SupportsTools || len(m.Edited) != 0 || !m.Enabled {
		t.Fatalf("after reset %+v", m)
	}

	// After a reply the model is loaded, so its real context gets known.
	h.chatWith(admin, m.ID)
	waitContext := func(want int) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if m = h.model(admin, p.ID, "m:1"); m.Detected.ContextLength != nil && *m.Detected.ContextLength == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("context not learned: %+v", m)
			}
		}
	}
	waitContext(4096)
	if m.ContextLength != 4096 {
		t.Fatalf("context not used: %+v", m)
	}
	// Once unloaded, it stays as last known; and the admin can overrule it.
	mu.Lock()
	loaded = 0
	mu.Unlock()
	if m = sync(); m.ContextLength != 4096 {
		t.Fatalf("context forgotten: %+v", m)
	}
	h.patchModel(admin, m.ID, map[string]any{"context_length": 8000})
	if m = sync(); m.ContextLength != 8000 || *m.Detected.ContextLength != 4096 {
		t.Fatalf("admin's context lost: %+v", m)
	}
	// 0 means "I don't know", so it's the server's again.
	h.patchModel(admin, m.ID, map[string]any{"context_length": 0})
	if m = sync(); m.ContextLength != 4096 || len(m.Edited) != 0 {
		t.Fatalf("0 kept as the admin's: %+v", m)
	}
	// A price of 0 is a real price.
	h.patchModel(admin, m.ID, map[string]any{"input_cents_per_mtok": 0})
	if m = sync(); !slices.Equal(m.Edited, []string{"input_cents_per_mtok"}) {
		t.Fatalf("free price not kept: %+v", m)
	}
}

// A model whose maximum is below what chats assume is never given more.
func TestSmallModelContext(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	id, err := h.chat.Store.CreateCustomProvider(ctx, "ollama", "O", "http://x/v1", store.ProviderKeyChange{})
	if err != nil {
		t.Fatal(err)
	}
	list := []store.DetectedModel{{Name: "small", DetectedDetails: store.DetectedDetails{MaxContextLength: 8192}}, {Name: "big", DetectedDetails: store.DetectedDetails{MaxContextLength: 131072}}}
	if _, err := h.chat.Store.SyncCustomModels(ctx, id, list); err != nil {
		t.Fatal(err)
	}
	all, _ := h.chat.Store.ListModels(ctx)
	got := map[string]int{}
	for _, m := range all {
		got[m.Name] = m.ContextLength
	}
	if got["small"] != 8192 || got["big"] != 0 {
		t.Fatalf("%v", got)
	}
}

func TestCleanBaseURL(t *testing.T) {
	for _, c := range []struct{ kind, in, want string }{
		{"openrouter", "https://openrouter.ai", "https://openrouter.ai/api/v1"},
		{"openrouter", "https://openrouter.ai/api/v1/", "https://openrouter.ai/api/v1"},
		{"ollama", "http://ollama:11434/", "http://ollama:11434/v1"},
		{"vllm", "http://x:8000/v1/chat/completions", "http://x:8000/v1"},
		{"openai", "http://x:8000", "http://x:8000"},
	} {
		if got, err := cleanBaseURL(c.kind, c.in); err != nil || got != c.want {
			t.Errorf("%s %s: %q %v", c.kind, c.in, got, err)
		}
	}
}

// A model that comes back isn't reported as gone any more, but stays off.
func TestReturningModelFlag(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	st := h.chat.Store
	id, err := st.CreateCustomProvider(ctx, "openai", "O", "http://x/v1", store.ProviderKeyChange{})
	if err != nil {
		t.Fatal(err)
	}
	const builtin = "flag-test"
	syncs := map[string]func(names ...string) error{
		id: func(names ...string) error {
			var list []store.DetectedModel
			for _, n := range names {
				list = append(list, store.DetectedModel{Name: n})
			}
			_, err := st.SyncCustomModels(ctx, id, list)
			return err
		},
		builtin: func(names ...string) error {
			var list []store.SyncedModel
			for _, n := range names {
				list = append(list, store.SyncedModel{Name: n, ZDR: true})
			}
			_, err := st.SyncModels(ctx, builtin, list, true)
			return err
		},
	}
	for provider, sync := range syncs {
		check := func(step, flag string, enabled bool) {
			t.Helper()
			var gotFlag string
			var gotEnabled bool
			if err := st.DB.QueryRow(`SELECT flag, enabled FROM models WHERE provider = ? AND name = 'm'`, provider).Scan(&gotFlag, &gotEnabled); err != nil {
				t.Fatal(err)
			}
			if gotFlag != flag || gotEnabled != enabled {
				t.Errorf("%s, %s: flag %q, enabled %v", provider, step, gotFlag, gotEnabled)
			}
		}
		if err := sync("m", "other"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(`UPDATE models SET enabled = 1 WHERE provider = ? AND name = 'm'`, provider); err != nil {
			t.Fatal(err)
		}
		if err := sync("other"); err != nil {
			t.Fatal(err)
		}
		check("gone", "unavailable", false)
		if err := sync("m", "other"); err != nil {
			t.Fatal(err)
		}
		check("back", "", false)
	}
}
