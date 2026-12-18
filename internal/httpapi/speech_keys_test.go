package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cugachat/internal/store"
)

// A saved key only ever goes to the server it was saved for.
func TestSpeechKeyStaysWithItsServer(t *testing.T) {
	for _, tc := range []struct {
		kind string
		name store.SpeechKeyName
	}{{"stt", store.STTKey}, {"tts", store.TTSKey}} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newHarness(t)
			admin, _ := h.setupAdmin()
			var auths []string
			server := func() *httptest.Server {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					auths = append(auths, r.Header.Get("Authorization"))
					w.Write([]byte(`{"data":[{"id":"m"}]}`))
				}))
				t.Cleanup(srv.Close)
				return srv
			}
			mine, other := server(), server()
			api := "/api/admin/" + tc.kind
			url := tc.kind + "_base_url"
			save := func(base string) (int, string) {
				code, _, out := h.putRaw(admin, "/api/admin/settings", map[string]any{url: base})
				return code, out
			}
			models := func(body map[string]string) (int, string) {
				code, _, out := h.post(admin, api+"/models", body)
				return code, out
			}
			refused := func(what string, code int, out, mention string) {
				t.Helper()
				if code != 400 || !strings.Contains(out, "API key") || !strings.Contains(out, mention) {
					t.Fatalf("%s: %d %s", what, code, out)
				}
			}

			// A key needs a server to belong to.
			if code := h.do(admin, "PUT", api+"/key", map[string]string{"api_key": "secret-1234"}, nil); code != 400 {
				t.Fatalf("key without a server: %d", code)
			}
			if code, out := save(mine.URL + "/v1"); code != 200 {
				t.Fatalf("save: %d %s", code, out)
			}
			var ks speechKeyStatus
			if code := h.do(admin, "PUT", api+"/key", map[string]string{"api_key": "secret-1234"}, &ks); code != 200 || ks.Server != mine.URL {
				t.Fatalf("save key: %d %+v", code, ks)
			}

			check := func() {
				t.Helper()
				auths = nil
				code, out := models(map[string]string{"base_url": other.URL})
				refused("try another server", code, out, mine.URL)
				code, out = save(other.URL)
				refused("save another server", code, out, mine.URL)
				// Clearing the URL first is no way around it.
				if code, out := save(""); code != 200 {
					t.Fatalf("clear: %d %s", code, out)
				}
				code, out = save(other.URL)
				refused("save another server after clearing", code, out, mine.URL)
				if len(auths) != 0 {
					t.Fatalf("contacted the server anyway: %q", auths)
				}
				// Its own server still works, at any path, saved or not.
				if code, out := models(map[string]string{"base_url": mine.URL + "/v2"}); code != 200 {
					t.Fatalf("own server: %d %s", code, out)
				}
				if code, out := save(mine.URL + "/v1"); code != 200 {
					t.Fatalf("back to its own server: %d %s", code, out)
				}
				if len(auths) != 1 || auths[0] != "Bearer secret-1234" {
					t.Fatalf("auths = %q", auths)
				}
			}
			check()

			// Keys saved before servers were recorded belong to the saved URL.
			ctx := context.Background()
			k, err := h.chat.Store.GetSpeechKey(ctx, tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if err := h.chat.Store.BindSpeechKey(ctx, tc.name, *k, ""); err != nil {
				t.Fatal(err)
			}
			check()

			// Entering a key for the new server moves over to it.
			auths = nil
			if code, out := models(map[string]string{"base_url": other.URL, "api_key": "other-5678"}); code != 200 {
				t.Fatalf("typed key: %d %s", code, out)
			}
			if code := h.do(admin, "PUT", api+"/key", map[string]string{"api_key": "other-5678", "base_url": other.URL}, nil); code != 200 {
				t.Fatalf("save new key: %d", code)
			}
			// Other settings can still be saved before the URL is.
			if code := h.do(admin, "PUT", "/api/admin/settings", map[string]any{"search_results": 5}, nil); code != 200 {
				t.Fatalf("unrelated setting: %d", code)
			}
			if code, out := save(other.URL); code != 200 {
				t.Fatalf("save new server: %d %s", code, out)
			}
			if code, out := models(map[string]string{}); code != 200 || auths[len(auths)-1] != "Bearer other-5678" {
				t.Fatalf("new server: %d %s %q", code, out, auths)
			}

			// So does removing the key, for a server that needs none.
			h.do(admin, "DELETE", api+"/key", nil, nil)
			if code, out := save(mine.URL); code != 200 {
				t.Fatalf("save without a key: %d %s", code, out)
			}
			if code, out := models(map[string]string{}); code != 200 || auths[len(auths)-1] != "" {
				t.Fatalf("no key: %d %s %q", code, out, auths)
			}
		})
	}
}
