package tts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSpeak(t *testing.T) {
	var auth string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/audio/speech" || r.Header.Get("Content-Type") != "application/json" {
			http.NotFound(w, r)
			return
		}
		auth, body = r.Header.Get("Authorization"), nil
		json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte("mp3-bytes"))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL + "/v1/", APIKey: "sk-test-1234"}
	audio, ctype, err := c.Speak(context.Background(), "Hi there", "kokoro", "af_heart", 1.25)
	if err != nil || string(audio) != "mp3-bytes" || ctype != "audio/mpeg" {
		t.Fatalf("got %q %q %v", audio, ctype, err)
	}
	if auth != "Bearer sk-test-1234" || body["input"] != "Hi there" || body["model"] != "kokoro" ||
		body["voice"] != "af_heart" || body["response_format"] != "mp3" || body["speed"] != 1.25 {
		t.Errorf("auth = %q, body = %v", auth, body)
	}

	// No key: no Authorization header; normal speed: field omitted.
	c.APIKey = ""
	if _, _, err := c.Speak(context.Background(), "x", "m", "v", 1); err != nil {
		t.Fatal(err)
	}
	if _, sent := body["speed"]; auth != "" || sent {
		t.Errorf("auth = %q, body = %v", auth, body)
	}
}

func TestSpeakReplies(t *testing.T) {
	for _, tc := range []struct {
		name, ctype, body string
		status            int
		wantType, wantErr string
	}{
		{"api error", "application/json", `{"error":{"message":"unknown voice"}}`, 400, "", "unknown voice"},
		{"json with 200", "application/json", `{}`, 200, "", "expected audio"},
		{"html with 200", "text/html; charset=utf-8", `<html>`, 200, "", "expected audio"},
		{"empty", "audio/mpeg", "", 200, "", "no audio"},
		{"untyped bytes", "application/octet-stream", "x", 200, "audio/mpeg", ""},
		{"wav anyway", "audio/wav", "x", 200, "audio/wav", ""},
		{"too big", "audio/mpeg", strings.Repeat("x", maxAudioBytes+1), 200, "", "too much audio"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.ctype)
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, ctype, err := (&Client{BaseURL: srv.URL}).Speak(context.Background(), "x", "m", "v", 1)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v", err)
			}
			if ctype != tc.wantType {
				t.Errorf("type = %q", ctype)
			}
		})
	}
}

func TestListVoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/voices" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"voices":["b","",{"id":"a","name":"Anna"},{"name":"c"},7]}`))
	}))
	defer srv.Close()
	v, err := (&Client{BaseURL: srv.URL + "/v1"}).ListVoices(context.Background())
	if err != nil || strings.Join(v, ",") != "a,b,c" {
		t.Fatalf("voices = %v, err = %v", v, err)
	}
	if _, err := (&Client{BaseURL: srv.URL}).ListVoices(context.Background()); err == nil {
		t.Fatal("missing endpoint should be an error")
	}
}
