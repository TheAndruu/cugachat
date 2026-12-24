package httpapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cugachat/internal/livewire"
	"cugachat/internal/store"
)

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

func TestLiveWire(t *testing.T) {
	h := newHarness(t)
	admin, modelID := h.setupAdmin()
	ann, bob := h.addUser(admin, "ann"), h.addUser(admin, "bob")
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/feed") {
			fmt.Fprintf(w, `<rss><channel><title>Daily News%s</title><item><title>Story</title><link>/story</link></item></channel></rss>`, strings.TrimSuffix(r.URL.Path, "/feed"))
			return
		}
		if r.URL.Path == "/paid" {
			w.WriteHeader(http.StatusPaymentRequired)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "<html><body><article><p>%s</p></article></body></html>", strings.Repeat("A long paragraph of news, with commas and words. ", 20))
	}))
	defer site.Close()

	type settings struct {
		Sources  []store.LiveSource `json:"sources"`
		Excludes []string           `json:"excludes"`
		Error    string             `json:"error"`
	}
	type feed struct {
		Entries   []store.LiveEntry `json:"entries"`
		More      bool              `json:"more"`
		Following int               `json:"following"`
		Status    livewire.Status   `json:"status"`
	}
	type boot struct {
		LiveUnread int `json:"live_unread"`
		Config     struct {
			LiveEnabled bool `json:"live_enabled"`
		} `json:"config"`
	}
	call := func(c *http.Client, method, path string, body, out any, want int) {
		t.Helper()
		if code := h.do(c, method, path, body, out); code != want {
			t.Fatalf("%s %s = %d, want %d (%+v)", method, path, code, want, out)
		}
	}
	addr := func(path string) map[string]string { return map[string]string{"url": site.URL + path} }

	// Off: only the admin can prepare suggestions.
	var b boot
	if call(ann, "GET", "/api/bootstrap", nil, &b, 200); b.Config.LiveEnabled {
		t.Error("on by default")
	}
	call(ann, "POST", "/api/live/preview", addr("/feed"), nil, 403)
	call(ann, "POST", "/api/live/sources", addr("/feed"), nil, 403)
	call(admin, "POST", "/api/admin/live/sources", addr("/world/feed"), nil, 200)
	call(admin, "POST", "/api/admin/live/run", nil, nil, 409) // no model yet
	for _, path := range []string{"/api/admin/live", "/api/admin/live/run", "/api/admin/live/sources", "/api/admin/live/sources/1"} {
		method := map[string]string{"/api/admin/live": "GET", "/api/admin/live/sources/1": "DELETE"}[path]
		if method == "" {
			method = "POST"
		}
		call(ann, method, path, nil, nil, 403)
	}

	// Turning it on takes a usable model and sensible numbers.
	var sys map[string]any
	call(admin, "GET", "/api/admin/settings", nil, &sys, 200)
	save := func(change map[string]any, want int) {
		t.Helper()
		m := map[string]any{}
		for k, v := range sys {
			m[k] = v
		}
		for k, v := range change {
			m[k] = v
		}
		call(admin, "PUT", "/api/admin/settings", m, nil, want)
		if want == 200 {
			sys = m
		}
	}
	save(map[string]any{"live_enabled": true}, 400)
	save(map[string]any{"live_enabled": true, "live_model_id": 9999}, 400)
	save(map[string]any{"live_item_cap": 0}, 400)
	save(map[string]any{"live_quiet_end": 24}, 400)
	save(map[string]any{"live_enabled": true, "live_model_id": modelID, "live_interval_minutes": 60}, 200)
	var f feed
	if call(ann, "GET", "/api/live", nil, &f, 200); !f.Status.Enabled || f.Status.Paused != "" || f.Status.NextRun <= time.Now().UnixMilli() || f.Entries == nil {
		t.Errorf("feed: %+v", f)
	}

	// Ann adds a source of her own; the page of a site leads to its feed only
	// if it has one.
	var p struct {
		Feeds []livewire.Preview `json:"feeds"`
		Error string             `json:"error"`
	}
	call(ann, "POST", "/api/live/preview", addr("/feed"), &p, 200)
	if len(p.Feeds) != 1 || p.Feeds[0].Title != "Daily News" || len(p.Feeds[0].Items) != 1 {
		t.Fatalf("preview: %+v", p)
	}
	if call(ann, "POST", "/api/live/preview", addr("/paid"), &p, 422); !strings.Contains(p.Error, "subscription") {
		t.Errorf("refusal: %q", p.Error)
	}
	call(ann, "POST", "/api/live/sources", addr("/paid"), nil, 422)
	var set settings
	call(ann, "POST", "/api/live/sources", map[string]string{"url": p.Feeds[0].URL}, &set, 200)
	if len(set.Sources) != 2 || !set.Sources[0].Following || set.Sources[1].Following {
		t.Fatalf("ann's sources: %+v", set.Sources)
	}
	private := set.Sources[0]
	suggestion := set.Sources[1]
	if private.Suggested || !suggestion.Suggested {
		private, suggestion = suggestion, private
	}

	// Nobody else, the admin included, sees it.
	set = settings{}
	if call(bob, "GET", "/api/live/settings", nil, &set, 200); len(set.Sources) != 1 || set.Sources[0].ID != suggestion.ID {
		t.Errorf("bob's sources: %+v", set.Sources)
	}
	call(bob, "PUT", fmt.Sprintf("/api/live/sources/%d", private.ID), nil, nil, 404)
	call(bob, "DELETE", fmt.Sprintf("/api/live/sources/%d", private.ID), nil, nil, 404)
	var adm struct {
		Sources []store.LiveSource `json:"sources"`
		Runs    []store.LiveRun    `json:"runs"`
	}
	if call(admin, "GET", "/api/admin/live", nil, &adm, 200); len(adm.Sources) != 1 || adm.Sources[0].ID != suggestion.ID {
		t.Errorf("admin's list: %+v", adm.Sources)
	}
	call(admin, "DELETE", fmt.Sprintf("/api/admin/live/sources/%d", private.ID), nil, nil, 404)
	// Only the latest refreshes are listed.
	for range 15 {
		if _, err := h.live.Store.StartLiveRun(t.Context(), false); err != nil {
			t.Fatal(err)
		}
	}
	if call(admin, "GET", "/api/admin/live", nil, &adm, 200); len(adm.Runs) != 12 || adm.Runs[0].ID < adm.Runs[11].ID {
		t.Errorf("%d refreshes listed", len(adm.Runs))
	}
	call(bob, "PUT", fmt.Sprintf("/api/live/sources/%d", suggestion.ID), nil, &set, 200)
	if !set.Sources[0].Following {
		t.Errorf("bob's sources: %+v", set.Sources)
	}

	// Excluded topics.
	set = settings{}
	if call(ann, "POST", "/api/live/excludes", map[string]any{"add": []string{"crime"}}, &set, 200); len(set.Excludes) != 1 {
		t.Errorf("excludes: %v", set.Excludes)
	}
	call(bob, "GET", "/api/live/settings", nil, &set, 200)
	if len(set.Excludes) != 0 {
		t.Errorf("bob's excludes: %v", set.Excludes)
	}

	// Entries, pictures and the unread count are each person's own.
	entry := &store.LiveEntry{Title: "Hi", Summary: "There.", Image: "missing.jpg", Links: []store.LiveLink{{Source: "News", Title: "Story", URL: site.URL}}}
	var me struct {
		User store.User `json:"user"`
	}
	call(ann, "GET", "/api/bootstrap", nil, &me, 200)
	if err := h.live.Store.SaveLiveEntries(t.Context(), me.User.ID, []*store.LiveEntry{entry}, nil); err != nil {
		t.Fatal(err)
	}
	b = boot{}
	if call(ann, "GET", "/api/bootstrap", nil, &b, 200); b.LiveUnread != 1 || !b.Config.LiveEnabled {
		t.Errorf("bootstrap: %+v", b)
	}
	f = feed{}
	if call(ann, "GET", "/api/live", nil, &f, 200); len(f.Entries) != 1 || f.Following != 1 || f.More || len(f.Entries[0].Links) != 1 {
		t.Fatalf("ann's feed: %+v", f)
	}
	img := fmt.Sprintf("/api/live/entries/%d/image", f.Entries[0].ID)
	call(bob, "GET", img, nil, nil, 404)
	call(ann, "GET", img, nil, nil, 404) // its file is gone
	f = feed{}
	if call(bob, "GET", "/api/live", nil, &f, 200); len(f.Entries) != 0 {
		t.Errorf("bob's feed: %+v", f)
	}
	call(ann, "POST", "/api/live/opened", nil, nil, 204)
	var n struct {
		Unread int `json:"unread"`
	}
	if call(ann, "GET", "/api/live/unread", nil, &n, 200); n.Unread != 0 {
		t.Errorf("unread after opening: %d", n.Unread)
	}
	call(h.client(), "GET", "/api/live", nil, nil, 401)

	// Run now works in the background and reports totals.
	call(admin, "POST", "/api/admin/live/run", nil, nil, 202)
	wait, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	h.live.Wait(wait)
	resp, err := admin.Get(h.srv.URL + "/api/admin/live")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(raw), `"sources":2`) || strings.Contains(string(raw), private.URL) {
		t.Errorf("after a run, the admin sees %s", raw)
	}
}
