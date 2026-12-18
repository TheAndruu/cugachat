package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cugachat/internal/store"
	"cugachat/internal/tts"
)

// post sends JSON and returns the raw reply, for endpoints that answer with audio.
func (h *harness) post(c *http.Client, path string, body any) (int, string, string) {
	h.t.Helper()
	return h.raw(c, "POST", path, body)
}

func (h *harness) putRaw(c *http.Client, path string, body any) (int, string, string) {
	h.t.Helper()
	return h.raw(c, "PUT", path, body)
}

func (h *harness) raw(c *http.Client, method, path string, body any) (int, string, string) {
	h.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, h.srv.URL+path, bytes.NewReader(b))
	req.Header.Set("X-CugaChat", "1")
	resp, err := c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(out)
}

func TestTextToSpeech(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.setupAdmin()
	var last map[string]any // the last speech request; calls don't overlap
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tts-key-5678" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"message":"Invalid API key"}}`))
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Write([]byte(`{"data":[{"id":"kokoro"}]}`))
		case "/v1/audio/voices":
			w.Write([]byte(`{"voices":["af_heart"]}`))
		case "/v1/audio/speech":
			last = nil
			json.NewDecoder(r.Body).Decode(&last)
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Write([]byte("mp3-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base := srv.URL + "/v1"
	hello := map[string]string{"text": "hello"}

	// Off by default.
	var boot struct {
		Config map[string]any `json:"config"`
	}
	h.do(admin, "GET", "/api/bootstrap", nil, &boot)
	if boot.Config["tts_enabled"] != false {
		t.Fatalf("tts_enabled = %v", boot.Config["tts_enabled"])
	}
	if code, _, _ := h.post(admin, "/api/tts/speak", hello); code != 404 {
		t.Fatalf("speak while off: %d", code)
	}
	if code, _, _ := h.post(h.client(), "/api/tts/speak", hello); code != 401 {
		t.Fatalf("speak signed out: %d", code)
	}

	// Incomplete or bad settings are refused.
	for _, bad := range []map[string]any{
		{"tts_enabled": true},
		{"tts_enabled": true, "tts_base_url": base, "tts_model": "kokoro"},
		{"tts_base_url": "ftp://x"},
		{"tts_speed": 9},
	} {
		if code := h.do(admin, "PUT", "/api/admin/settings", bad, nil); code != 400 {
			t.Fatalf("settings %v: %d", bad, code)
		}
	}

	// Try out unsaved settings with an unsaved key.
	try := map[string]any{"base_url": base, "api_key": "tts-key-5678", "model": "kokoro", "voice": "af_heart", "speed": 1.5}
	if code, _, out := h.post(admin, "/api/admin/tts/models", try); code != 200 || !strings.Contains(out, "kokoro") {
		t.Fatalf("models: %d %s", code, out)
	}
	if code, _, out := h.post(admin, "/api/admin/tts/voices", try); code != 200 || !strings.Contains(out, "af_heart") {
		t.Fatalf("voices: %d %s", code, out)
	}
	if code, ctype, out := h.post(admin, "/api/admin/tts/test", try); code != 200 || ctype != "audio/mpeg" || out != "mp3-bytes" {
		t.Fatalf("test: %d %s %s", code, ctype, out)
	}
	if last["input"] != tts.Sample || last["speed"] != 1.5 {
		t.Fatalf("test sent %v", last)
	}

	// Save. The key is never returned and is separate from the other one.
	var ks speechKeyStatus
	if code := h.do(admin, "PUT", "/api/admin/tts/key", map[string]string{"api_key": "tts-key-5678", "base_url": base}, &ks); code != 200 || ks.Last4 != "5678" {
		t.Fatalf("save key: %d %+v", code, ks)
	}
	h.do(admin, "GET", "/api/admin/stt/key", nil, &ks)
	if ks.Configured {
		t.Fatal("the text-to-speech key was saved as the speech-to-text key")
	}
	var st store.SystemSettings
	if code := h.do(admin, "PUT", "/api/admin/settings", map[string]any{
		"tts_enabled": true, "tts_base_url": base + "/", "tts_model": " kokoro ", "tts_voice": "af_heart"}, &st); code != 200 {
		t.Fatalf("save settings: %d", code)
	}
	if st.TTSBaseURL != base || st.TTSModel != "kokoro" || st.TTSSpeed != 1 {
		t.Fatalf("settings not normalized: %+v", st)
	}
	h.do(admin, "GET", "/api/bootstrap", nil, &boot)
	if boot.Config["tts_enabled"] != true {
		t.Fatalf("tts_enabled after save = %v", boot.Config["tts_enabled"])
	}

	// Any user can have text read; only admins reach the settings.
	var created struct {
		TemporaryPassword string `json:"temporary_password"`
	}
	h.do(admin, "POST", "/api/admin/users", map[string]string{"username": "kid", "display_name": "Kid"}, &created)
	kid := h.client()
	h.do(kid, "POST", "/api/login", map[string]string{"username": "kid", "password": created.TemporaryPassword}, nil)
	h.do(kid, "POST", "/api/me/password", map[string]string{"current_password": created.TemporaryPassword, "new_password": "kids-new-password"}, nil)
	if code, ctype, out := h.post(kid, "/api/tts/speak", hello); code != 200 || ctype != "audio/mpeg" || out != "mp3-bytes" {
		t.Fatalf("speak: %d %s %s", code, ctype, out)
	}
	if last["input"] != "hello" || last["voice"] != "af_heart" {
		t.Fatalf("speak sent %v", last)
	}
	for _, p := range []string{"models", "voices", "test"} {
		if code, _, _ := h.post(kid, "/api/admin/tts/"+p, try); code != 403 {
			t.Fatalf("kid %s: %d", p, code)
		}
	}

	// Length is counted in characters, not bytes.
	if code, _, _ := h.post(kid, "/api/tts/speak", map[string]string{"text": strings.Repeat("é", tts.MaxInputChars)}); code != 200 {
		t.Fatalf("longest text: %d", code)
	}
	for _, text := range []string{"  ", strings.Repeat("a", tts.MaxInputChars+1)} {
		if code, _, _ := h.post(kid, "/api/tts/speak", map[string]string{"text": text}); code != 400 {
			t.Fatalf("%d characters: %d", len(text), code)
		}
	}

	// Upstream errors come back readable.
	h.do(admin, "DELETE", "/api/admin/tts/key", nil, nil)
	if code, _, out := h.post(kid, "/api/tts/speak", hello); code != 502 || !strings.Contains(out, "Invalid API key") {
		t.Fatalf("upstream error: %d %s", code, out)
	}
}
