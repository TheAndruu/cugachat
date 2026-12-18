package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"cugachat/internal/store"
	"cugachat/internal/stt"
)

// fakeSTT is an OpenAI-compatible speech server that wants key "stt-key-5678".
type fakeSTT struct {
	mu    sync.Mutex
	auths []string
	files [][]byte
}

func (f *fakeSTT) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer stt-key-5678" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"message":"Invalid API key","type":"invalid_request_error","code":"invalid_api_key"}}`))
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Write([]byte(`{"data":[{"id":"whisper-1"}]}`))
		case "/v1/audio/transcriptions":
			file, _, err := r.FormFile("file")
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			b, _ := io.ReadAll(file)
			f.mu.Lock()
			f.files = append(f.files, b)
			f.mu.Unlock()
			w.Write([]byte(`{"text":"hello from the fake"}`))
		default:
			http.NotFound(w, r)
		}
	})
}

func (h *harness) uploadAudio(c *http.Client, audio []byte) (int, map[string]string) {
	h.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("audio", "rec.webm")
	fw.Write(audio)
	mw.Close()
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/stt/transcribe", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-CugaChat", "1")
	resp, err := c.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]string{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestSpeechToText(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.setupAdmin()
	fake := &fakeSTT{}
	sttSrv := httptest.NewServer(fake.handler())
	defer sttSrv.Close()
	base := sttSrv.URL + "/v1"

	// Off by default: no mic, and the endpoint refuses.
	var boot struct {
		Config map[string]any `json:"config"`
	}
	h.do(admin, "GET", "/api/bootstrap", nil, &boot)
	if boot.Config["stt_enabled"] != false {
		t.Fatalf("stt_enabled = %v", boot.Config["stt_enabled"])
	}
	if code, _ := h.uploadAudio(admin, []byte("audio")); code != 404 {
		t.Fatalf("transcribe while off: %d", code)
	}
	if code, _ := h.uploadAudio(h.client(), []byte("audio")); code != 401 {
		t.Fatalf("transcribe signed out: %d", code)
	}

	// Can't turn it on without a URL and model; bad URLs are refused.
	if code := h.do(admin, "PUT", "/api/admin/settings", map[string]any{"stt_enabled": true}, nil); code != 400 {
		t.Fatalf("enable without config: %d", code)
	}
	if code := h.do(admin, "PUT", "/api/admin/settings", map[string]any{"stt_base_url": "ftp://x"}, nil); code != 400 {
		t.Fatalf("bad url: %d", code)
	}

	// Load models and test with unsaved settings and an unsaved key.
	var models struct {
		Models []string `json:"models"`
	}
	if code := h.do(admin, "POST", "/api/admin/stt/models", map[string]string{"base_url": base}, nil); code != 502 {
		t.Fatalf("models without key: %d", code)
	}
	if code := h.do(admin, "POST", "/api/admin/stt/models", map[string]string{"base_url": base, "api_key": "stt-key-5678"}, &models); code != 200 || len(models.Models) != 1 {
		t.Fatalf("models: %d %+v", code, models)
	}
	var test struct {
		Text string `json:"text"`
	}
	if code := h.do(admin, "POST", "/api/admin/stt/test", map[string]string{"base_url": base, "api_key": "stt-key-5678", "model": "whisper-1"}, &test); code != 200 || test.Text != "hello from the fake" {
		t.Fatalf("test: %d %+v", code, test)
	}
	if got := fake.files[len(fake.files)-1]; string(got[:4]) != "RIFF" {
		t.Fatal("test didn't send the bundled sample")
	}

	// Save the key; it's never returned.
	var ks speechKeyStatus
	if code := h.do(admin, "PUT", "/api/admin/stt/key", map[string]string{"api_key": "short"}, nil); code != 400 {
		t.Fatalf("short key: %d", code)
	}
	if code := h.do(admin, "PUT", "/api/admin/stt/key", map[string]string{"api_key": "stt-key-5678", "base_url": base}, &ks); code != 200 || !ks.Configured || ks.Last4 != "5678" {
		t.Fatalf("save key: %d %+v", code, ks)
	}
	var st store.SystemSettings
	if code := h.do(admin, "PUT", "/api/admin/settings", map[string]any{"stt_enabled": true, "stt_base_url": base + "/", "stt_model": "whisper-1", "stt_language": "EN", "stt_max_seconds": 9999}, &st); code != 200 {
		t.Fatalf("save settings: %d", code)
	}
	if st.STTBaseURL != base || st.STTLanguage != "en" || st.STTMaxSeconds != 120 {
		t.Fatalf("settings not normalized: %+v", st)
	}
	resp, _ := admin.Get(h.srv.URL + "/api/admin/settings")
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(raw), "stt-key-5678") {
		t.Fatal("settings leak the key")
	}
	h.do(admin, "GET", "/api/bootstrap", nil, &boot)
	if boot.Config["stt_enabled"] != true {
		t.Fatalf("stt_enabled after save = %v", boot.Config["stt_enabled"])
	}

	// A user records; the server forwards with the saved key.
	recording := []byte("webm-bytes" + strings.Repeat(".", stt.MinAudioBytes))
	code, out := h.uploadAudio(admin, recording)
	if code != 200 || out["text"] != "hello from the fake" {
		t.Fatalf("transcribe: %d %+v", code, out)
	}
	if got := fake.files[len(fake.files)-1]; string(got) != string(recording) {
		t.Fatalf("forwarded %d bytes", len(got))
	}
	// Empty and near-empty recordings (a tap stopped at once) aren't forwarded.
	sent := len(fake.files)
	for _, b := range [][]byte{nil, []byte("\x1aE\xdf\xa3\x01")} {
		if code, out := h.uploadAudio(admin, b); code != 400 || !strings.Contains(out["error"], "too short") {
			t.Fatalf("tiny recording (%d bytes): %d %+v", len(b), code, out)
		}
	}
	if len(fake.files) != sent {
		t.Fatal("tiny recording was forwarded")
	}

	// Upstream errors come back readable.
	h.do(admin, "DELETE", "/api/admin/stt/key", nil, nil)
	code, out = h.uploadAudio(admin, recording)
	if code != 502 || !strings.Contains(out["error"], "Invalid API key") {
		t.Fatalf("upstream error: %d %+v", code, out)
	}

	// Admin endpoints are admin-only.
	var created struct {
		TemporaryPassword string `json:"temporary_password"`
	}
	h.do(admin, "POST", "/api/admin/users", map[string]string{"username": "kid", "display_name": "Kid"}, &created)
	kid := h.client()
	h.do(kid, "POST", "/api/login", map[string]string{"username": "kid", "password": created.TemporaryPassword}, nil)
	h.do(kid, "POST", "/api/me/password", map[string]string{"current_password": created.TemporaryPassword, "new_password": "kids-new-password"}, nil)
	if code := h.do(kid, "POST", "/api/admin/stt/test", map[string]string{"base_url": base}, nil); code != 403 {
		t.Fatalf("kid test: %d", code)
	}
}

func TestMicrophoneAllowed(t *testing.T) {
	h := newHarness(t)
	resp, err := http.Get(h.srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if pp := resp.Header.Get("Permissions-Policy"); !strings.Contains(pp, "microphone=(self)") {
		t.Fatalf("Permissions-Policy = %q", pp)
	}
}
