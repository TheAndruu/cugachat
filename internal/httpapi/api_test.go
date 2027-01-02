package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cugachat/internal/auth"
	"cugachat/internal/chat"
	"cugachat/internal/livewire"
	"cugachat/internal/provider"
	"cugachat/internal/secrets"
	"cugachat/internal/store"
	"cugachat/internal/tools/fetch"
	"cugachat/internal/tools/search"
)

// fakeProvider scripts replies: if tools are offered and no tool result is in
// the history yet, it calls web_search; otherwise it streams "Hello world".
// A message containing "slow" makes it wait until cancelled.
type fakeProvider struct {
	mu       sync.Mutex
	requests []provider.ChatRequest
	id       string              // default "deepinfra"
	models   []store.SyncedModel // default: one ZDR model, one partner model
	listErr  error
	// toolHungry keeps calling web_search until told tool_choice "none";
	// with ignoreToolChoice it never stops.
	toolHungry, ignoreToolChoice bool
	// titleGate, if set, holds title requests until closed (tests).
	titleGate <-chan struct{}
}

func (f *fakeProvider) Info() provider.Info {
	id := f.id
	if id == "" {
		id = "deepinfra"
	}
	return provider.Info{ID: id, Name: "Fake " + id}
}

func (f *fakeProvider) ListModels(context.Context, string) ([]store.SyncedModel, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.models != nil {
		return f.models, nil
	}
	return []store.SyncedModel{{Name: "test/zdr-model", ZDR: true, SupportsTools: true}, {Name: "partner/model", ZDR: false}}, nil
}

func (f *fakeProvider) ChatStream(ctx context.Context, key string, req provider.ChatRequest, onDelta func(provider.Delta)) (*provider.Result, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	titleGate := f.titleGate
	f.mu.Unlock()
	if key != "test-key-1234" {
		return nil, &provider.APIError{Status: 401, Message: "bad key"}
	}
	// Like DeepInfra: a text part must carry text.
	for _, m := range req.Messages {
		if parts, ok := m.Content.([]provider.Part); ok {
			for _, p := range parts {
				if p.Type == "text" && p.Text == "" {
					return nil, &provider.APIError{Status: 422, Message: "Input should be a valid string"}
				}
			}
		}
	}
	last := req.Messages[len(req.Messages)-1]
	if s, _ := last.Content.(string); strings.Contains(s, "slow") {
		onDelta(provider.Delta{Content: "partial"})
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if s, _ := last.Content.(string); strings.HasPrefix(s, "[Note from the chat app") {
		return &provider.Result{Content: "SUMMARY: the user's favorite bird is the pelican",
			Usage: &provider.Usage{PromptTokens: 50, CompletionTokens: 10}}, nil
	}
	if req.MaxTokens > 0 { // title request
		if titleGate != nil {
			select {
			case <-titleGate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &provider.Result{Content: "Pelican Facts"}, nil
	}
	if f.toolHungry && len(req.Tools) > 0 && (req.ToolChoice != "none" || f.ignoreToolChoice) {
		onDelta(provider.Delta{Content: "Let me look that up."})
		return &provider.Result{Content: "Let me look that up.", ToolCalls: []provider.ToolCall{{ID: "c1", Type: "function",
			Function: provider.FunctionCall{Name: "web_search", Arguments: `{"query":"pelicans"}`}}}}, nil
	}
	if len(req.Tools) > 0 && last.Role != "tool" {
		return &provider.Result{ToolCalls: []provider.ToolCall{{ID: "c1", Type: "function",
			Function: provider.FunctionCall{Name: "web_search", Arguments: `{"query":"pelicans"}`}}}}, nil
	}
	for _, w := range []string{"Hello", " world"} {
		onDelta(provider.Delta{Content: w})
		time.Sleep(5 * time.Millisecond)
	}
	return &provider.Result{Content: "Hello world", Usage: &provider.Usage{PromptTokens: 100, CompletionTokens: 2}}, nil
}

type fakeSearch struct{}

func (fakeSearch) Search(ctx context.Context, q string, n int) ([]search.Result, error) {
	return []search.Result{{Title: "Pelican - Wikipedia", URL: "https://en.wikipedia.org/wiki/Pelican", Snippet: "Large birds"}}, nil
}

type harness struct {
	t     *testing.T
	srv   *httptest.Server
	fake  *fakeProvider
	other *fakeProvider
	token string
	chat  *chat.Service
	live  *livewire.Service
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secrets.New(strings.Repeat("k", 32))
	fake := &fakeProvider{}
	// A second provider, so tests cover more than one; it has no key unless a test adds one.
	other := &fakeProvider{id: "other", models: []store.SyncedModel{{Name: "other/zdr-model", ZDR: true}}}
	providers := provider.NewRegistry(fake, other)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := chat.NewHub()
	s := &Server{
		Store:    st,
		Sessions: &auth.Sessions{Store: st, CookieSecure: "false"},
		Chat: &chat.Service{Store: st, Hub: hub, Providers: providers, Secrets: box, Fetcher: fetch.New(),
			UploadsDir: filepath.Join(dir, "uploads"), Log: log,
			NewSearch: func(store.SystemSettings) search.Provider { return fakeSearch{} }},
		Providers: providers, Log: log, Version: "test",
		UploadsDir: filepath.Join(dir, "uploads"), BackupsDir: filepath.Join(dir, "backups"), DBPath: filepath.Join(dir, "t.db"),
	}
	s.Live = &livewire.Service{Store: st, Chat: s.Chat, Fetcher: fetch.NewInsecureForTests(), ImagesDir: filepath.Join(dir, "live-images"), Log: log}
	s.SetSetupToken("setup-token")
	h := &harness{t: t, srv: httptest.NewServer(s.Handler()), fake: fake, other: other, chat: s.Chat, live: s.Live}
	t.Cleanup(h.srv.Close)
	return h
}

func (h *harness) client() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func (h *harness) do(c *http.Client, method, path string, body any, out any) int {
	h.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CugaChat", "1")
	resp, err := c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

type sseEvent struct {
	id, typ, data string
}

func (h *harness) stream(c *http.Client, genID string, lastID string) []sseEvent {
	h.t.Helper()
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/generations/"+genID+"/stream", nil)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var evs []sseEvent
	var cur sseEvent
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			cur.id = line[4:]
		case strings.HasPrefix(line, "event: "):
			cur.typ = line[7:]
		case strings.HasPrefix(line, "data: "):
			cur.data = line[6:]
		case line == "" && cur.typ != "":
			evs = append(evs, cur)
			cur = sseEvent{}
		}
	}
	return evs
}

// setupAdmin creates the admin, a DeepInfra key and an enabled ZDR model.
func (h *harness) setupAdmin() (*http.Client, int64) {
	admin := h.client()
	if code := h.do(admin, "POST", "/api/setup", map[string]string{"token": "wrong", "username": "admin", "password": "long-enough-pw"}, nil); code != 403 {
		h.t.Fatalf("setup with wrong token: %d", code)
	}
	if code := h.do(admin, "POST", "/api/setup", map[string]string{"token": "setup-token", "username": "admin", "password": "long-enough-pw"}, nil); code != 200 {
		h.t.Fatalf("setup: %d", code)
	}
	h.do(admin, "PUT", "/api/admin/providers/deepinfra", map[string]string{"api_key": "test-key-1234"}, nil)
	var res SyncSummary
	if code := h.do(admin, "POST", "/api/admin/models/sync", nil, &res); code != 200 || res.Added != 2 {
		h.t.Fatalf("sync: %d %+v", code, res)
	}
	var models []store.Model
	h.do(admin, "GET", "/api/admin/models", nil, &models)
	var zdrID, partnerID int64
	for _, m := range models {
		if m.ZDR {
			zdrID = m.ID
		} else {
			partnerID = m.ID
		}
	}
	if code := h.do(admin, "PATCH", fmt.Sprintf("/api/admin/models/%d", partnerID), map[string]bool{"enabled": true}, nil); code != 400 {
		h.t.Fatalf("enabling non-ZDR model under ZDR-only should fail, got %d", code)
	}
	if code := h.do(admin, "PATCH", fmt.Sprintf("/api/admin/models/%d", zdrID), map[string]bool{"enabled": true}, nil); code != 200 {
		h.t.Fatalf("enable model: %d", code)
	}
	return admin, zdrID
}

// addUser creates a user and gets them past their temporary password.
func (h *harness) addUser(admin *http.Client, name string) *http.Client {
	h.t.Helper()
	var created struct {
		TemporaryPassword string `json:"temporary_password"`
	}
	h.do(admin, "POST", "/api/admin/users", map[string]string{"username": name}, &created)
	c := h.client()
	if code := h.do(c, "POST", "/api/login", map[string]string{"username": name, "password": created.TemporaryPassword}, nil); code != 200 {
		h.t.Fatalf("log in %s: %d", name, code)
	}
	if code := h.do(c, "POST", "/api/me/password", map[string]string{"current_password": created.TemporaryPassword, "new_password": "long-enough-pw"}, nil); code >= 300 {
		h.t.Fatalf("change %s's password: %d", name, code)
	}
	return c
}

func (h *harness) newChat(c *http.Client) string {
	var conv store.Conversation
	h.do(c, "POST", "/api/conversations", map[string]any{}, &conv)
	return conv.ID
}

type sendResp struct {
	UserMessage      store.Message `json:"user_message"`
	AssistantMessage store.Message `json:"assistant_message"`
}

func TestChatFlow(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()

	// CSRF: state-changing calls without the header are refused.
	resp, _ := admin.Post(h.srv.URL+"/api/folders", "application/json", strings.NewReader(`{"name":"x"}`))
	if resp.StatusCode != 403 {
		t.Fatalf("missing CSRF header: %d", resp.StatusCode)
	}

	convID := h.newChat(admin)
	var sent sendResp
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "tell me about pelicans", "parent_id": nil, "model_id": modelID}, &sent); code != 201 {
		t.Fatalf("send: %d", code)
	}
	evs := h.stream(admin, sent.AssistantMessage.ID, "")
	var text strings.Builder
	for _, e := range evs {
		if e.typ == "delta" {
			var s string
			json.Unmarshal([]byte(e.data), &s)
			text.WriteString(s)
		}
	}
	if text.String() != "Hello world" || evs[len(evs)-1].typ != "done" {
		t.Fatalf("stream: %q, events %+v", text.String(), evs)
	}

	// Reconnecting with Last-Event-ID replays only what was missed.
	replay := h.stream(admin, sent.AssistantMessage.ID, "1")
	if len(replay) != len(evs)-1 {
		t.Fatalf("replay got %d events, want %d", len(replay), len(evs)-1)
	}

	var detail struct {
		Conversation store.Conversation `json:"conversation"`
		Messages     []store.Message    `json:"messages"`
	}
	h.do(admin, "GET", "/api/conversations/"+convID, nil, &detail)
	if len(detail.Messages) != 2 || detail.Messages[1].Content != "Hello world" || detail.Messages[1].Status != "done" {
		t.Fatalf("saved messages: %+v", detail.Messages)
	}
	if detail.Conversation.Title != "Pelican Facts" {
		t.Fatalf("title = %q", detail.Conversation.Title)
	}

	// Regenerate creates a sibling and moves the leaf.
	var regen sendResp
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages/"+sent.AssistantMessage.ID+"/regenerate",
		map[string]any{"model_id": modelID}, &regen); code != 201 {
		t.Fatalf("regenerate: %d", code)
	}
	h.stream(admin, regen.AssistantMessage.ID, "")
	h.do(admin, "GET", "/api/conversations/"+convID, nil, &detail)
	if len(detail.Messages) != 3 || detail.Conversation.CurrentLeafID != regen.AssistantMessage.ID {
		t.Fatalf("after regenerate: leaf %s, %d msgs", detail.Conversation.CurrentLeafID, len(detail.Messages))
	}

	// Usage was recorded.
	var usage struct {
		Rows []store.UsageSummary `json:"rows"`
	}
	h.do(admin, "GET", "/api/admin/usage", nil, &usage)
	if len(usage.Rows) == 0 || usage.Rows[0].PromptTokens != 200 {
		t.Fatalf("usage: %+v", usage.Rows)
	}

	// Search finds the reply.
	var hits []store.SearchHit
	h.do(admin, "GET", "/api/search?q=hello", nil, &hits)
	if len(hits) != 1 || hits[0].ConversationID != convID {
		t.Fatalf("search: %+v", hits)
	}
}

func TestForkConversation(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	convID := h.newChat(admin)
	sendTurn := func(cid string, parent *string, text string) sendResp {
		t.Helper()
		var sent sendResp
		if code := h.do(admin, "POST", "/api/conversations/"+cid+"/messages",
			map[string]any{"content": text, "parent_id": parent, "model_id": modelID}, &sent); code != 201 {
			t.Fatalf("send %q: %d", text, code)
		}
		h.stream(admin, sent.AssistantMessage.ID, "")
		return sent
	}
	first := sendTurn(convID, nil, "first question")
	second := sendTurn(convID, &first.AssistantMessage.ID, "second question")

	// Forking at the first reply keeps only the history up to that point.
	var fork store.Conversation
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages/"+first.AssistantMessage.ID+"/fork", nil, &fork); code != 201 {
		t.Fatalf("fork: %d", code)
	}
	if fork.ID == convID || fork.Title != "" || fork.ModelID == nil || *fork.ModelID != modelID {
		t.Fatalf("fork conversation: %+v", fork)
	}
	if fork.ForkedFromID == nil || *fork.ForkedFromID != convID ||
		fork.ForkedFromMessageID == nil || *fork.ForkedFromMessageID != first.AssistantMessage.ID {
		t.Fatalf("fork provenance: %+v", fork)
	}
	type detail struct {
		Conversation store.Conversation `json:"conversation"`
		Messages     []store.Message    `json:"messages"`
		Forks        []store.ForkLink   `json:"forks"`
		ForkedFrom   *store.ForkLink    `json:"forked_from"`
	}
	var fd detail
	h.do(admin, "GET", "/api/conversations/"+fork.ID, nil, &fd)
	if len(fd.Messages) != 2 || fd.Messages[0].Content != "first question" || fd.Messages[1].Content != "Hello world" {
		t.Fatalf("forked messages: %+v", fd.Messages)
	}
	if fd.Messages[0].ID == first.UserMessage.ID || fd.Messages[1].ID == first.AssistantMessage.ID ||
		fd.Messages[1].ParentID == nil || *fd.Messages[1].ParentID != fd.Messages[0].ID {
		t.Fatalf("forked ids/parents: %+v", fd.Messages)
	}
	if fd.Conversation.CurrentLeafID != fd.Messages[1].ID {
		t.Fatalf("fork leaf = %s, want %s", fd.Conversation.CurrentLeafID, fd.Messages[1].ID)
	}
	if fd.ForkedFrom == nil || fd.ForkedFrom.ConversationID != convID ||
		fd.ForkedFrom.MessageID != first.AssistantMessage.ID {
		t.Fatalf("forked_from: %+v", fd.ForkedFrom)
	}

	// The original still has both turns and links to the fork.
	var od detail
	h.do(admin, "GET", "/api/conversations/"+convID, nil, &od)
	if len(od.Messages) != 4 || od.Messages[3].ID != second.AssistantMessage.ID {
		t.Fatalf("original messages: %+v", od.Messages)
	}
	if len(od.Forks) != 1 || od.Forks[0].ConversationID != fork.ID ||
		od.Forks[0].MessageID != first.AssistantMessage.ID {
		t.Fatalf("original forks: %+v", od.Forks)
	}

	// The first prompt in the fork gets a reply and a title, with the copied
	// history sent to the model.
	forkLeaf := fd.Conversation.CurrentLeafID
	third := sendTurn(fork.ID, &forkLeaf, "new direction")
	h.fake.mu.Lock()
	var forkReq *provider.ChatRequest
	for i := range h.fake.requests {
		r := &h.fake.requests[i]
		if r.MaxTokens == 0 && len(r.Messages) > 0 {
			if s, _ := r.Messages[len(r.Messages)-1].Content.(string); s == "new direction" {
				forkReq = r
			}
		}
	}
	h.fake.mu.Unlock()
	if forkReq == nil || len(forkReq.Messages) != 4 {
		t.Fatalf("fork request: %+v", forkReq)
	}
	if s, _ := forkReq.Messages[1].Content.(string); s != "first question" {
		t.Fatalf("fork history not sent: %q", s)
	}
	for i := 0; i < 100; i++ {
		h.do(admin, "GET", "/api/conversations/"+fork.ID, nil, &fd)
		if fd.Conversation.Title != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if fd.Conversation.Title != "Pelican Facts" {
		t.Fatalf("fork title = %q", fd.Conversation.Title)
	}

	// The original keeps going independently.
	sendTurn(convID, &second.AssistantMessage.ID, "third question")
	h.do(admin, "GET", "/api/conversations/"+convID, nil, &od)
	if len(od.Messages) != 6 {
		t.Fatalf("original after fork: %d messages", len(od.Messages))
	}
	h.do(admin, "GET", "/api/conversations/"+fork.ID, nil, &fd)
	if len(fd.Messages) != 4 || fd.Messages[3].ID != third.AssistantMessage.ID {
		t.Fatalf("fork changed by original: %+v", fd.Messages)
	}

	// Provenance links are hidden while either side is in the trash.
	h.do(admin, "DELETE", "/api/conversations/"+convID, nil, nil)
	var trashedSource detail
	h.do(admin, "GET", "/api/conversations/"+fork.ID, nil, &trashedSource)
	if trashedSource.ForkedFrom != nil {
		t.Fatalf("fork still links to trashed source: %+v", trashedSource.ForkedFrom)
	}
	h.do(admin, "DELETE", "/api/conversations/"+fork.ID, nil, nil)
	var trashedFork detail
	h.do(admin, "GET", "/api/conversations/"+convID, nil, &trashedFork)
	if len(trashedFork.Forks) != 0 {
		t.Fatalf("original still links to trashed fork: %+v", trashedFork.Forks)
	}
}

func TestTitleOnlyOnceWhileInFlight(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	gate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	defer release()
	h.fake.mu.Lock()
	h.fake.titleGate = gate
	h.fake.mu.Unlock()

	convID := h.newChat(admin)
	send := func(parent *string, text string) sendResp {
		t.Helper()
		var sent sendResp
		if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
			map[string]any{"content": text, "parent_id": parent, "model_id": modelID}, &sent); code != 201 {
			t.Fatalf("send %q: %d", text, code)
		}
		h.stream(admin, sent.AssistantMessage.ID, "")
		return sent
	}
	countTitles := func() int {
		h.fake.mu.Lock()
		defer h.fake.mu.Unlock()
		n := 0
		for _, r := range h.fake.requests {
			if r.MaxTokens > 0 {
				n++
			}
		}
		return n
	}
	first := send(nil, "first prompt")
	deadline := time.Now().Add(2 * time.Second)
	for countTitles() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("title request never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The reply finished while its title request is still held open.
	// A second prompt must not start another title request.
	send(&first.AssistantMessage.ID, "second prompt")
	release()
	for i := 0; i < 200; i++ {
		var detail struct {
			Conversation store.Conversation `json:"conversation"`
		}
		h.do(admin, "GET", "/api/conversations/"+convID, nil, &detail)
		if detail.Conversation.Title != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := countTitles(); n != 1 {
		t.Fatalf("title requests = %d, want 1", n)
	}
}

func TestForkConversationGuards(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	convID := h.newChat(admin)
	var sent sendResp
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "hello", "parent_id": nil, "model_id": modelID}, &sent); code != 201 {
		t.Fatalf("send: %d", code)
	}
	h.stream(admin, sent.AssistantMessage.ID, "")

	fork := func(c *http.Client, cid, mid string) int {
		return h.do(c, "POST", "/api/conversations/"+cid+"/messages/"+mid+"/fork", nil, nil)
	}
	// Only assistant messages can be forked, and only from the same chat.
	if code := fork(admin, convID, sent.UserMessage.ID); code != 404 {
		t.Fatalf("fork from user message: %d", code)
	}
	if code := fork(admin, convID, "missing-message"); code != 404 {
		t.Fatalf("fork missing message: %d", code)
	}
	conv2 := h.newChat(admin)
	var sent2 sendResp
	h.do(admin, "POST", "/api/conversations/"+conv2+"/messages",
		map[string]any{"content": "other chat", "parent_id": nil, "model_id": modelID}, &sent2)
	h.stream(admin, sent2.AssistantMessage.ID, "")
	if code := fork(admin, convID, sent2.AssistantMessage.ID); code != 404 {
		t.Fatalf("fork message from another chat: %d", code)
	}
	// Another user can't fork it.
	kid := h.addUser(admin, "kid")
	if code := fork(kid, convID, sent.AssistantMessage.ID); code != 404 {
		t.Fatalf("cross-user fork: %d", code)
	}
	// A reply still streaming can't be forked yet.
	var slow sendResp
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "slow please", "parent_id": sent.AssistantMessage.ID, "model_id": modelID}, &slow); code != 201 {
		t.Fatalf("slow send: %d", code)
	}
	defer h.do(admin, "POST", "/api/generations/"+slow.AssistantMessage.ID+"/stop", nil, nil)
	if code := fork(admin, convID, slow.AssistantMessage.ID); code != 409 {
		t.Fatalf("fork streaming reply: %d", code)
	}
	// A trashed source chat can't be forked until restored.
	h.do(admin, "DELETE", "/api/conversations/"+conv2, nil, nil)
	if code := fork(admin, conv2, sent2.AssistantMessage.ID); code != 400 {
		t.Fatalf("fork trashed chat: %d", code)
	}
}

// The settings pages send only what was changed on them, so they don't undo
// each other's changes, even at the same time.
func TestSettingsAreMerged(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	changes := map[string]any{"web_search_enabled": true, "search_results": 3, "max_tool_rounds": 9, "safe_search": 2, "title_model_id": modelID,
		"live_interval_minutes": 360, "live_quiet_start": 1, "live_quiet_end": 5, "live_item_cap": 7, "tts_speed": 1.5}
	var wg sync.WaitGroup
	for k, v := range changes {
		wg.Go(func() {
			if code := h.do(admin, "PUT", "/api/admin/settings", map[string]any{k: v}, nil); code != 200 {
				t.Errorf("%s: %d", k, code)
			}
		})
	}
	wg.Wait()
	var got map[string]any
	h.do(admin, "GET", "/api/admin/settings", nil, &got)
	for k, v := range changes {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	// A refused change leaves everything as it was.
	for _, bad := range []any{map[string]any{"live_item_cap": 0, "search_results": 5}, map[string]any{"live_item_cap": "many"}, []int{1}} {
		if code := h.do(admin, "PUT", "/api/admin/settings", bad, nil); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	var after map[string]any
	if h.do(admin, "GET", "/api/admin/settings", nil, &after); !reflect.DeepEqual(got, after) {
		t.Errorf("%v became %v", got, after)
	}
}

func TestWebSearchToolLoop(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	var st store.SystemSettings
	h.do(admin, "GET", "/api/admin/settings", nil, &st)
	st.WebSearchEnabled = true
	h.do(admin, "PUT", "/api/admin/settings", st, nil)

	convID := h.newChat(admin)
	var sent sendResp
	h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "latest pelican news", "parent_id": nil, "model_id": modelID, "web_search": true}, &sent)
	evs := h.stream(admin, sent.AssistantMessage.ID, "")
	var done store.Message
	json.Unmarshal([]byte(evs[len(evs)-1].data), &done)
	if len(done.ToolSteps) != 1 || done.ToolSteps[0].Tool != "web_search" || len(done.ToolSteps[0].Sources) != 1 {
		t.Fatalf("tool steps: %+v", done.ToolSteps)
	}
	if done.Content != "Hello world" {
		t.Fatalf("content after tool loop: %q", done.Content)
	}
	// The second provider call included the tool result.
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	found := false
	for _, r := range h.fake.requests {
		for _, m := range r.Messages {
			if m.Role == "tool" && strings.Contains(m.Content.(string), "Pelican - Wikipedia") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("tool result never sent to the model")
	}
}

// Pasted links are read up front, in order, up to a limit the user is told about.
func TestPastedLinks(t *testing.T) {
	h := newHarness(t)
	h.chat.Fetcher = fetch.NewInsecureForTests()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page0" {
			time.Sleep(50 * time.Millisecond) // finishes after later links
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "text of %s.", r.URL.Path)
	}))
	defer site.Close()
	admin, modelID := h.setupAdmin()
	convID := h.newChat(admin)
	content := "compare"
	for i := range 12 {
		content += fmt.Sprintf(" %s/page%d", site.URL, i)
	}
	var sent sendResp
	h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": content, "parent_id": nil, "model_id": modelID}, &sent)
	evs := h.stream(admin, sent.AssistantMessage.ID, "")
	var done store.Message
	json.Unmarshal([]byte(evs[len(evs)-1].data), &done)
	if len(done.ToolSteps) != 11 || done.ToolSteps[0].Tool != "skip_links" || done.ToolSteps[0].Input != "2" {
		t.Fatalf("tool steps: %+v", done.ToolSteps)
	}
	for i, step := range done.ToolSteps[1:] {
		if step.Input != fmt.Sprintf("%s/page%d", site.URL, i) || step.Error != "" {
			t.Fatalf("step %d: %+v", i, step)
		}
	}
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	for _, r := range h.fake.requests {
		if r.MaxTokens > 0 { // title request
			continue
		}
		text, _ := r.Messages[len(r.Messages)-1].Content.(string)
		pos := -1
		for i := range 10 {
			at := strings.Index(text, fmt.Sprintf("text of /page%d.", i))
			if at <= pos {
				t.Fatalf("page %d missing or out of order: %q", i, text)
			}
			pos = at
		}
		if strings.Contains(text, "text of /page10.") || !strings.Contains(text, "The other 2 were not read") {
			t.Fatalf("links past the limit: %q", text)
		}
	}
}

func TestToolLimitForcesAnswer(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		h := newHarness(t)
		h.fake.toolHungry, h.fake.ignoreToolChoice = true, ignore
		admin, modelID := h.setupAdmin()
		var st store.SystemSettings
		h.do(admin, "GET", "/api/admin/settings", nil, &st)
		st.WebSearchEnabled = true
		st.MaxToolRounds = 3
		h.do(admin, "PUT", "/api/admin/settings", st, nil)

		convID := h.newChat(admin)
		var sent sendResp
		h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
			map[string]any{"content": "latest pelican news", "parent_id": nil, "model_id": modelID, "web_search": true}, &sent)
		evs := h.stream(admin, sent.AssistantMessage.ID, "")
		var done store.Message
		json.Unmarshal([]byte(evs[len(evs)-1].data), &done)
		if len(done.ToolSteps) != 3 {
			t.Fatalf("ignore=%v: tool steps: %d", ignore, len(done.ToolSteps))
		}
		if ignore {
			if !strings.Contains(done.Content, "Try Regenerate") {
				t.Fatalf("no limit note: %q", done.Content)
			}
			continue
		}
		if !strings.HasSuffix(done.Content, "Hello world") {
			t.Fatalf("no final answer: %q", done.Content)
		}
		h.fake.mu.Lock()
		var last provider.ChatRequest
		for _, r := range h.fake.requests {
			if r.MaxTokens == 0 {
				last = r
			}
		}
		h.fake.mu.Unlock()
		if last.ToolChoice != "none" || !strings.Contains(last.Messages[len(last.Messages)-1].Content.(string), "Tool limit reached") {
			t.Fatalf("final request: choice=%q", last.ToolChoice)
		}
		if sp, _ := last.Messages[0].Content.(string); !strings.Contains(sp, "at most 3 rounds of tool calls") {
			t.Fatalf("limit not in system prompt: %q", sp)
		}
	}
}

// A quiet stream sends a named "ping" event (not an SSE comment, which pages
// can't see) and without an id, so it doesn't move the replay position.
func TestStreamHeartbeat(t *testing.T) {
	old := sseHeartbeat
	sseHeartbeat = 20 * time.Millisecond
	t.Cleanup(func() { sseHeartbeat = old })

	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	convID := h.newChat(admin)
	var sent sendResp
	h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "slow please", "parent_id": nil, "model_id": modelID}, &sent)
	defer h.do(admin, "POST", "/api/generations/"+sent.AssistantMessage.ID+"/stop", nil, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", h.srv.URL+"/api/generations/"+sent.AssistantMessage.ID+"/stream", nil)
	resp, err := admin.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var block []string
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		if line != "" {
			block = append(block, line)
			continue
		}
		if slices.Contains(block, "event: ping") {
			for _, l := range block {
				if strings.HasPrefix(l, "id:") {
					t.Fatalf("ping carries an id: %q", block)
				}
			}
			if !slices.Contains(block, "data: {}") {
				t.Fatalf("ping block: %q", block)
			}
			return
		}
		for _, l := range block {
			if strings.HasPrefix(l, ": ping") {
				t.Fatalf("heartbeat sent as an SSE comment: %q", block)
			}
		}
		block = nil
	}
	t.Fatalf("no ping event before the stream ended: %v", sc.Err())
}

func TestStopAndIsolation(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()

	// Create a family member who must change their temporary password.
	var created struct {
		User              store.User `json:"user"`
		TemporaryPassword string     `json:"temporary_password"`
	}
	h.do(admin, "POST", "/api/admin/users", map[string]string{"username": "kid", "display_name": "Kid"}, &created)
	kid := h.client()
	if code := h.do(kid, "POST", "/api/login", map[string]string{"username": "kid", "password": created.TemporaryPassword}, nil); code != 200 {
		t.Fatalf("kid login: %d", code)
	}
	if code := h.do(kid, "GET", "/api/conversations", nil, nil); code != 403 {
		t.Fatalf("must change password first, got %d", code)
	}
	if code := h.do(kid, "POST", "/api/me/password", map[string]string{"current_password": created.TemporaryPassword, "new_password": "kids-new-password"}, nil); code != 204 {
		t.Fatalf("change password: %d", code)
	}

	// The admin's conversation is invisible to the kid.
	convID := h.newChat(admin)
	if code := h.do(kid, "GET", "/api/conversations/"+convID, nil, nil); code != 404 {
		t.Fatalf("cross-user read: %d", code)
	}

	// Stop a slow generation; the partial reply is kept.
	var sent sendResp
	h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "slow please", "parent_id": nil, "model_id": modelID}, &sent)
	time.Sleep(50 * time.Millisecond)
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "again", "parent_id": sent.AssistantMessage.ID, "model_id": modelID}, nil); code != 409 {
		t.Fatalf("second send while busy: %d", code)
	}
	if code := h.do(kid, "POST", "/api/generations/"+sent.AssistantMessage.ID+"/stop", nil, nil); code != 204 {
		t.Fatalf("kid stop: %d", code)
	}
	h.do(admin, "POST", "/api/generations/"+sent.AssistantMessage.ID+"/stop", nil, nil)
	evs := h.stream(admin, sent.AssistantMessage.ID, "")
	var done store.Message
	json.Unmarshal([]byte(evs[len(evs)-1].data), &done)
	if done.Status != "stopped" || done.Content != "partial" {
		t.Fatalf("stopped message: %+v", done)
	}

	// Trash and restore.
	h.do(admin, "DELETE", "/api/conversations/"+convID, nil, nil)
	var trash []store.Conversation
	h.do(admin, "GET", "/api/conversations?trash=1", nil, &trash)
	if len(trash) != 1 {
		t.Fatalf("trash: %d", len(trash))
	}
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/restore", nil, nil); code != 204 {
		t.Fatalf("restore: %d", code)
	}
	// Non-admins can't reach admin endpoints.
	if code := h.do(kid, "GET", "/api/admin/users", nil, nil); code != 403 {
		t.Fatalf("kid admin access: %d", code)
	}
}

func TestMultipleProviders(t *testing.T) {
	h := newHarness(t)
	admin := h.client()
	h.do(admin, "POST", "/api/setup", map[string]string{"token": "setup-token", "username": "admin", "password": "long-enough-pw"}, nil)

	// Nothing to sync until some provider has a key.
	if code := h.do(admin, "POST", "/api/admin/models/sync", nil, nil); code != 502 {
		t.Fatalf("sync without keys: %d", code)
	}
	var provs []providerStatus
	h.do(admin, "GET", "/api/admin/providers", nil, &provs)
	if len(provs) != 2 || provs[0].ID != "deepinfra" || provs[1].ID != "other" || provs[0].Configured {
		t.Fatalf("providers %+v", provs)
	}
	if code := h.do(admin, "PUT", "/api/admin/providers/nope", map[string]string{"api_key": "test-key-1234"}, nil); code != 404 {
		t.Fatalf("unknown provider: %d", code)
	}

	for _, id := range []string{"deepinfra", "other"} {
		var st providerStatus
		if code := h.do(admin, "PUT", "/api/admin/providers/"+id, map[string]string{"api_key": "key-for-" + id}, &st); code != 200 || !st.Configured || st.Last4 != id[len(id)-4:] {
			t.Fatalf("set key %s: %d %+v", id, code, st)
		}
	}
	var res SyncSummary
	if code := h.do(admin, "POST", "/api/admin/models/sync", nil, &res); code != 200 || res.Total != 3 || len(res.Failed) != 0 {
		t.Fatalf("sync both: %d %+v", code, res)
	}

	// Enable a ZDR model from each provider: users get one combined list.
	var models []store.Model
	h.do(admin, "GET", "/api/admin/models", nil, &models)
	for _, m := range models {
		if m.ZDR {
			h.do(admin, "PATCH", fmt.Sprintf("/api/admin/models/%d", m.ID), map[string]bool{"enabled": true}, nil)
		}
	}
	userModels := func() []string {
		var ms []userModel
		h.do(admin, "GET", "/api/models", nil, &ms)
		var names []string
		for _, m := range ms {
			names = append(names, m.Name)
		}
		return names
	}
	if got := userModels(); len(got) != 2 {
		t.Fatalf("user models %v", got)
	}

	// One provider failing doesn't stop the others.
	h.other.listErr = errors.New("boom")
	if code := h.do(admin, "POST", "/api/admin/models/sync", nil, &res); code != 200 || res.Total != 2 || res.Failed["Fake other"] == "" {
		t.Fatalf("partial sync: %d %+v", code, res)
	}
	if got := userModels(); len(got) != 2 {
		t.Fatalf("a failed sync must leave models alone: %v", got)
	}

	// Without its key, a provider's models are hidden from users (not deleted).
	if code := h.do(admin, "DELETE", "/api/admin/providers/other", nil, nil); code != 204 {
		t.Fatalf("delete key: %d", code)
	}
	if got := userModels(); len(got) != 1 || got[0] != "test/zdr-model" {
		t.Fatalf("after removing key: %v", got)
	}
}

// Vision, tools, reasoning mode and context window come from the provider
// on every sync; the admin API can't change them.
func TestCapabilitiesFollowProvider(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	get := func() store.Model {
		var list []store.Model
		h.do(admin, "GET", "/api/admin/models", nil, &list)
		for _, m := range list {
			if m.ID == modelID {
				return m
			}
		}
		t.Fatal("model missing")
		return store.Model{}
	}
	sync := func(m store.SyncedModel) {
		m.Name, m.ZDR = "test/zdr-model", true
		h.fake.models = []store.SyncedModel{m, {Name: "partner/model"}}
		if code := h.do(admin, "POST", "/api/admin/models/sync", nil, nil); code != 200 {
			t.Fatalf("sync: %d", code)
		}
	}

	sync(store.SyncedModel{SupportsTools: true, SupportsVision: true, Reasoning: "toggle", ContextLength: 128000})
	if m := get(); !m.SupportsTools || !m.SupportsVision || m.Reasoning != "toggle" || m.ContextLength != 128000 {
		t.Fatalf("after first sync: %+v", m)
	}

	// Attempts to override are ignored.
	path := fmt.Sprintf("/api/admin/models/%d", modelID)
	h.do(admin, "PATCH", path, map[string]any{"supports_tools": false, "supports_vision": false, "reasoning": "", "context_length": 5}, nil)
	if m := get(); !m.SupportsTools || !m.SupportsVision || m.Reasoning != "toggle" || m.ContextLength != 128000 {
		t.Fatalf("admin override took effect: %+v", m)
	}

	// Each capability follows the provider when its listing changes.
	sync(store.SyncedModel{SupportsTools: false, SupportsVision: true, Reasoning: "toggle", ContextLength: 128000})
	if m := get(); m.SupportsTools || !m.SupportsVision {
		t.Fatalf("tools not updated: %+v", m)
	}
	sync(store.SyncedModel{SupportsTools: false, SupportsVision: false, Reasoning: "toggle", ContextLength: 128000})
	if m := get(); m.SupportsVision {
		t.Fatalf("vision not updated: %+v", m)
	}
	sync(store.SyncedModel{Reasoning: "effort", ContextLength: 128000})
	if m := get(); m.Reasoning != "effort" {
		t.Fatalf("reasoning not updated: %+v", m)
	}
	sync(store.SyncedModel{Reasoning: "effort", ContextLength: 1048576})
	if m := get(); m.ContextLength != 1048576 {
		t.Fatalf("context not updated: %+v", m)
	}
}

func TestReasoningEffort(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	// The mode comes from the provider on every sync; admins can't set it.
	setMode := func(mode string) {
		h.fake.models = []store.SyncedModel{{Name: "test/zdr-model", ZDR: true, SupportsTools: true, Reasoning: mode}, {Name: "partner/model"}}
		if code := h.do(admin, "POST", "/api/admin/models/sync", nil, nil); code != 200 {
			t.Fatalf("sync: %d", code)
		}
	}
	setMode("toggle")
	path := fmt.Sprintf("/api/admin/models/%d", modelID)
	h.do(admin, "PATCH", path, map[string]string{"reasoning": "effort"}, nil)
	var models []userModel
	h.do(admin, "GET", "/api/models", nil, &models)
	if len(models) != 1 || models[0].Reasoning != "toggle" {
		t.Fatalf("user model list: %+v", models)
	}

	// lastEffort is what the most recent chat (not title) request sent.
	lastEffort := func() string {
		h.fake.mu.Lock()
		defer h.fake.mu.Unlock()
		for i := len(h.fake.requests) - 1; i >= 0; i-- {
			if r := h.fake.requests[i]; r.MaxTokens == 0 {
				return r.ReasoningEffort
			}
		}
		t.Fatal("no chat request")
		return ""
	}
	send := func(convID string, body map[string]any) int {
		body["content"], body["model_id"] = "hi", modelID
		var sent sendResp
		code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages", body, &sent)
		if code == 201 {
			h.stream(admin, sent.AssistantMessage.ID, "")
		}
		return code
	}

	// With nothing picked, the lowest setting is used: off here.
	if code := send(h.newChat(admin), map[string]any{}); code != 201 || lastEffort() != "none" {
		t.Fatalf("default effort: %d, sent %q", code, lastEffort())
	}

	convID := h.newChat(admin)
	if code := send(convID, map[string]any{"reasoning_effort": "max"}); code != 400 {
		t.Fatalf("invalid effort accepted: %d", code)
	}
	if code := send(convID, map[string]any{"reasoning_effort": "none"}); code != 201 || lastEffort() != "none" {
		t.Fatalf("effort none: %d, sent %q", code, lastEffort())
	}
	// Omitting it keeps the chat's choice, which is saved on the conversation.
	if send(convID, map[string]any{}); lastEffort() != "none" {
		t.Fatalf("chat choice not kept: sent %q", lastEffort())
	}
	var detail struct {
		Conversation store.Conversation `json:"conversation"`
	}
	h.do(admin, "GET", "/api/conversations/"+convID, nil, &detail)
	if detail.Conversation.ReasoningEffort != "none" {
		t.Fatalf("saved effort = %q", detail.Conversation.ReasoningEffort)
	}

	// A model that can't turn reasoning off gets its lowest setting instead.
	// A later sync changes the mode when the provider's tags change.
	setMode("effort")
	if send(convID, map[string]any{"reasoning_effort": "none"}); lastEffort() != "low" {
		t.Fatalf("effort-only model was sent %q", lastEffort())
	}
	if send(convID, map[string]any{"reasoning_effort": "high"}); lastEffort() != "high" {
		t.Fatalf("effort high: sent %q", lastEffort())
	}
	// A model without reasoning control never gets the parameter.
	setMode("")
	if send(convID, map[string]any{"reasoning_effort": "high"}); lastEffort() != "" {
		t.Fatalf("non-reasoning model was sent %q", lastEffort())
	}
}

func TestLongChatIsSummarized(t *testing.T) {
	h := newHarness(t)
	// A tiny context window (budget 300 tokens) so a few turns overflow it.
	h.fake.models = []store.SyncedModel{{Name: "test/zdr-model", ZDR: true, ContextLength: 400}, {Name: "partner/model"}}
	admin, modelID := h.setupAdmin()
	convID := h.newChat(admin)

	isSummary := func(r provider.ChatRequest) bool {
		s, _ := r.Messages[len(r.Messages)-1].Content.(string)
		return strings.HasPrefix(s, "[Note from the chat app")
	}
	countSummaries := func() int {
		h.fake.mu.Lock()
		defer h.fake.mu.Unlock()
		n := 0
		for _, r := range h.fake.requests {
			if isSummary(r) {
				n++
			}
		}
		return n
	}
	lastChat := func() provider.ChatRequest {
		h.fake.mu.Lock()
		defer h.fake.mu.Unlock()
		for i := len(h.fake.requests) - 1; i >= 0; i-- {
			if r := h.fake.requests[i]; r.MaxTokens == 0 {
				return r
			}
		}
		t.Fatal("no chat request")
		return provider.ChatRequest{}
	}

	var parent *string
	var last sendResp
	for i := 0; i < 8 && countSummaries() == 0; i++ {
		text := fmt.Sprintf("message %d: ", i) + strings.Repeat("pelicans are great birds ", 9)
		if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
			map[string]any{"content": text, "parent_id": parent, "model_id": modelID}, &last); code != 201 {
			t.Fatalf("send %d: %d", i, code)
		}
		h.stream(admin, last.AssistantMessage.ID, "")
		parent = &last.AssistantMessage.ID
	}
	if countSummaries() != 1 {
		t.Fatalf("no summary was made")
	}
	// The reply that needed it was sent the summary, not the oldest messages.
	req := lastChat()
	sys, _ := req.Messages[0].Content.(string)
	if !strings.Contains(sys, "favorite bird is the pelican") {
		t.Fatalf("summary not sent: %q", sys)
	}
	for _, m := range req.Messages[1:] {
		if s, _ := m.Content.(string); strings.HasPrefix(s, "message 0:") {
			t.Fatal("the oldest message was still sent")
		}
	}

	var detail struct {
		Messages  []store.Message `json:"messages"`
		Summaries []store.Summary `json:"summaries"`
	}
	h.do(admin, "GET", "/api/conversations/"+convID, nil, &detail)
	if len(detail.Summaries) != 1 || !strings.Contains(detail.Summaries[0].Content, "pelican") {
		t.Fatalf("summaries: %+v", detail.Summaries)
	}
	var reply store.Message
	for _, m := range detail.Messages {
		if m.ID == last.AssistantMessage.ID {
			reply = m
		}
	}
	if len(reply.ToolSteps) != 1 || reply.ToolSteps[0].Tool != "summarize" || reply.ToolSteps[0].Error != "" {
		t.Fatalf("summarize step not saved: %+v", reply.ToolSteps)
	}

	// Regenerating reuses the saved summary instead of making another.
	var regen sendResp
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages/"+last.AssistantMessage.ID+"/regenerate",
		map[string]any{"model_id": modelID}, &regen); code != 201 {
		t.Fatalf("regenerate: %d", code)
	}
	h.stream(admin, regen.AssistantMessage.ID, "")
	if n := countSummaries(); n != 1 {
		t.Fatalf("regenerate made another summary (%d)", n)
	}
	if sys, _ := lastChat().Messages[0].Content.(string); !strings.Contains(sys, "favorite bird is the pelican") {
		t.Fatal("regenerated reply wasn't sent the summary")
	}
}

func TestSummaryAfterSwitchUsesPreviousModel(t *testing.T) {
	h := newHarness(t)
	admin, bigID := h.setupAdmin() // test/zdr-model: default 32k window
	// A second, tiny-window model (budget 300 tokens) from the other provider.
	h.other.models = []store.SyncedModel{{Name: "other/small-model", ZDR: true, ContextLength: 400}}
	h.do(admin, "PUT", "/api/admin/providers/other", map[string]string{"api_key": "test-key-1234"}, nil)
	h.do(admin, "POST", "/api/admin/models/sync", nil, nil)
	var models []store.Model
	h.do(admin, "GET", "/api/admin/models", nil, &models)
	var smallID int64
	for _, m := range models {
		if m.Name == "other/small-model" {
			smallID = m.ID
		}
	}
	if code := h.do(admin, "PATCH", fmt.Sprintf("/api/admin/models/%d", smallID), map[string]bool{"enabled": true}, nil); code != 200 {
		t.Fatalf("enable small model: %d", code)
	}

	convID := h.newChat(admin)
	var parent *string
	send := func(text string, model int64) sendResp {
		var r sendResp
		if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
			map[string]any{"content": text, "parent_id": parent, "model_id": model}, &r); code != 201 {
			t.Fatalf("send: %d", code)
		}
		h.stream(admin, r.AssistantMessage.ID, "")
		parent = &r.AssistantMessage.ID
		return r
	}
	for i := 0; i < 5; i++ { // fits the big model easily, too much for the small one
		send(fmt.Sprintf("message %d: ", i)+strings.Repeat("pelicans are great birds ", 9), bigID)
	}
	last := send("now on the small model", smallID)

	h.fake.mu.Lock()
	var summaryModel string
	var summaryReq provider.ChatRequest
	for _, r := range h.fake.requests {
		if s, _ := r.Messages[len(r.Messages)-1].Content.(string); strings.HasPrefix(s, "[Note from the chat app") {
			summaryModel, summaryReq = r.Model, r
		}
	}
	h.fake.mu.Unlock()
	if summaryModel != "test/zdr-model" {
		t.Fatalf("summary written by %q, want the previous (big) model", summaryModel)
	}
	// Cache-friendly: it starts like a normal chat request (system prompt, then the conversation).
	if sys, _ := summaryReq.Messages[0].Content.(string); !strings.HasPrefix(sys, "You are a helpful assistant") {
		t.Fatalf("summary request doesn't start with the chat's system prompt: %q", sys)
	}
	if first, _ := summaryReq.Messages[1].Content.(string); !strings.HasPrefix(first, "message 0:") {
		t.Fatalf("summary request doesn't start with the conversation: %q", first)
	}

	h.other.mu.Lock()
	reply := h.other.requests[len(h.other.requests)-1]
	h.other.mu.Unlock()
	if sys, _ := reply.Messages[0].Content.(string); reply.Model != "other/small-model" || !strings.Contains(sys, "favorite bird is the pelican") {
		t.Fatalf("small model reply: model %q, system %q", reply.Model, sys)
	}

	var detail struct {
		Messages  []store.Message `json:"messages"`
		Summaries []store.Summary `json:"summaries"`
	}
	h.do(admin, "GET", "/api/conversations/"+convID, nil, &detail)
	if len(detail.Summaries) != 1 || detail.Summaries[0].ModelName != "test/zdr-model" {
		t.Fatalf("summaries: %+v", detail.Summaries)
	}
	for _, m := range detail.Messages {
		if m.ID == last.AssistantMessage.ID && (len(m.ToolSteps) != 1 || m.ToolSteps[0].Input != "test/zdr-model") {
			t.Fatalf("step: %+v", m.ToolSteps)
		}
	}
}

func TestContextEstimate(t *testing.T) {
	h := newHarness(t)
	h.fake.models = []store.SyncedModel{{Name: "test/zdr-model", ZDR: true, ContextLength: 400}, {Name: "partner/model"}}
	admin, modelID := h.setupAdmin()
	type estimate struct {
		Tokens, Messages, Summarized, ContextLength, Budget int
	}
	get := func(query string) (estimate, int) {
		var e struct {
			Tokens        int `json:"tokens"`
			Messages      int `json:"messages"`
			Summarized    int `json:"summarized"`
			ContextLength int `json:"context_length"`
			Budget        int `json:"budget"`
		}
		code := h.do(admin, "GET", fmt.Sprintf("/api/context?model_id=%d%s", modelID, query), nil, &e)
		return estimate{e.Tokens, e.Messages, e.Summarized, e.ContextLength, e.Budget}, code
	}

	// A new chat: just the system prompt.
	empty, code := get("")
	if code != 200 || empty.Tokens <= 0 || empty.Messages != 0 || empty.ContextLength != 400 || empty.Budget != 300 {
		t.Fatalf("new chat: %d %+v", code, empty)
	}
	if code := h.do(admin, "GET", "/api/context", nil, nil); code != 400 {
		t.Fatalf("missing model_id: %d", code)
	}
	if _, code := get("&conversation_id=nope"); code != 404 {
		t.Fatalf("unknown chat: %d", code)
	}

	convID := h.newChat(admin)
	var parent *string
	var last sendResp
	var prev estimate
	for i := 0; i < 8; i++ {
		text := fmt.Sprintf("message %d: ", i) + strings.Repeat("pelicans are great birds ", 9)
		if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
			map[string]any{"content": text, "parent_id": parent, "model_id": modelID}, &last); code != 201 {
			t.Fatalf("send %d: %d", i, code)
		}
		h.stream(admin, last.AssistantMessage.ID, "")
		parent = &last.AssistantMessage.ID
		e, code := get("&conversation_id=" + convID + "&leaf_id=" + last.AssistantMessage.ID)
		if code != 200 {
			t.Fatalf("estimate %d: %d", i, code)
		}
		if i == 0 && (e.Messages != 2 || e.Tokens <= empty.Tokens) {
			t.Fatalf("after one turn: %+v", e)
		}
		if e.Summarized > 0 {
			// Older messages now count as the summary, so the estimate drops
			// back under the point where summarizing starts.
			if e.Tokens >= prev.Tokens || e.Tokens > e.Budget {
				t.Fatalf("after summary: %+v (before %+v)", e, prev)
			}
			return
		}
		prev = e
	}
	t.Fatal("never summarized")
}

func TestImageWithoutText(t *testing.T) {
	h := newHarness(t)
	h.fake.models = []store.SyncedModel{{Name: "test/zdr-model", ZDR: true, SupportsVision: true}, {Name: "partner/model"}}
	admin, modelID := h.setupAdmin()
	convID := h.newChat(admin)

	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	var pngBuf bytes.Buffer
	png.Encode(&pngBuf, img)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "photo.png")
	fw.Write(pngBuf.Bytes())
	mw.Close()
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/attachments", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-CugaChat", "1")
	resp, err := admin.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var att struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	}
	json.NewDecoder(resp.Body).Decode(&att)
	resp.Body.Close()
	if att.Kind != "image" {
		t.Fatalf("upload: %d %+v", resp.StatusCode, att)
	}

	replyOK := func(id string) {
		t.Helper()
		var detail struct {
			Messages []store.Message `json:"messages"`
		}
		h.do(admin, "GET", "/api/conversations/"+convID, nil, &detail)
		for _, m := range detail.Messages {
			if m.ID == id && (m.Status != "done" || m.Error != "") {
				t.Fatalf("reply %s: status %s error %q", id, m.Status, m.Error)
			}
		}
	}
	// Just an image, no text.
	var sent sendResp
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "", "attachment_ids": []string{att.ID}, "model_id": modelID}, &sent); code != 201 {
		t.Fatalf("send: %d", code)
	}
	h.stream(admin, sent.AssistantMessage.ID, "")
	replyOK(sent.AssistantMessage.ID)
	// The image-only message stays in the history; later turns still work.
	parent := sent.AssistantMessage.ID
	if code := h.do(admin, "POST", "/api/conversations/"+convID+"/messages",
		map[string]any{"content": "what does it say?", "parent_id": parent, "model_id": modelID}, &sent); code != 201 {
		t.Fatalf("send 2: %d", code)
	}
	h.stream(admin, sent.AssistantMessage.ID, "")
	replyOK(sent.AssistantMessage.ID)

	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	last := h.fake.requests[len(h.fake.requests)-1]
	parts, ok := last.Messages[1].Content.([]provider.Part)
	if !ok || len(parts) != 1 || parts[0].Type != "image_url" {
		t.Fatalf("image-only message sent as %#v", last.Messages[1].Content)
	}
}
