package stt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTranscribe(t *testing.T) {
	var got struct {
		auth, model, lang, format, filename, ctype string
		audio                                       []byte
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		got.auth = r.Header.Get("Authorization")
		got.model, got.lang, got.format = r.FormValue("model"), r.FormValue("language"), r.FormValue("response_format")
		f, hdr, err := r.FormFile("file")
		if err != nil {
			t.Errorf("file: %v", err)
			return
		}
		got.filename, got.ctype = hdr.Filename, hdr.Header.Get("Content-Type")
		got.audio, _ = io.ReadAll(f)
		w.Write([]byte(`{"text":"  hello there "}`))
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL + "/v1/", APIKey: "sk-test-1234"}
	text, err := c.Transcribe(context.Background(), []byte("RIFFdata"), "rec.webm", "audio/webm", "whisper-1", "en")
	if err != nil {
		t.Fatal(err)
	}
	if text != "hello there" {
		t.Errorf("text = %q", text)
	}
	if got.auth != "Bearer sk-test-1234" || got.model != "whisper-1" || got.lang != "en" || got.format != "json" {
		t.Errorf("request = %+v", got)
	}
	if got.filename != "rec.webm" || got.ctype != "audio/webm" || string(got.audio) != "RIFFdata" {
		t.Errorf("file = %q %q %q", got.filename, got.ctype, got.audio)
	}

	// No key: no Authorization header; no language: field omitted.
	c.APIKey = ""
	if _, err := c.Transcribe(context.Background(), []byte("x"), "", "", "m", ""); err != nil {
		t.Fatal(err)
	}
	if got.auth != "" || got.lang != "" {
		t.Errorf("auth = %q, lang = %q", got.auth, got.lang)
	}
}

func TestTranscribeErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("model") == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"message":"model not found","type":"invalid_request_error","code":"model_not_found"}}`))
			return
		}
		w.Write([]byte(`<html>not json</html>`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL}
	_, err := c.Transcribe(context.Background(), []byte("x"), "a.wav", "audio/wav", "bad", "")
	if err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Errorf("err = %v", err)
	}
	_, err = c.Transcribe(context.Background(), []byte("x"), "a.wav", "audio/wav", "ok", "")
	if err == nil || !strings.Contains(err.Error(), "unexpected reply") {
		t.Errorf("err = %v", err)
	}
}

func TestListModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"message":"bad key"}}`))
			return
		}
		w.Write([]byte(`{"object":"list","data":[{"id":"whisper-large-v3"},{"id":"distil-whisper"},{"id":""}]}`))
	}))
	defer srv.Close()
	ids, err := (&Client{BaseURL: srv.URL + "/v1", APIKey: "k"}).ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "distil-whisper,whisper-large-v3" {
		t.Errorf("ids = %v", ids)
	}
	if _, err := (&Client{BaseURL: srv.URL + "/v1"}).ListModels(context.Background()); err == nil || !strings.Contains(err.Error(), "bad key") {
		t.Errorf("err = %v", err)
	}
}

func TestSampleIsWAV(t *testing.T) {
	if len(Sample) < 1000 || string(Sample[:4]) != "RIFF" || string(Sample[8:12]) != "WAVE" {
		t.Fatal("sample.wav missing or not a WAV file")
	}
}
