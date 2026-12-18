package httpapi

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"cugachat/internal/store"
	"cugachat/internal/stt"
)

// --- speech to text ---
//
// Audio goes browser → CugaChat → speech server, so the key stays on the
// server and the page's CSP (connect-src 'self') is enough. Neither audio nor
// transcripts are logged or stored.

var sttLanguage = regexp.MustCompile(`^[a-z]{2,3}$`)

// transcribe turns a recording from the composer's mic button into text.
func (s *Server) transcribe(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !st.STTReady() {
		writeError(w, http.StatusNotFound, "speech to text is turned off")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, stt.MaxAudioBytes+(1<<20))
	file, hdr, err := r.FormFile("audio")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "recording is too long (max 25 MB)")
			return
		}
		writeError(w, http.StatusBadRequest, "upload a recording in the \"audio\" field")
		return
	}
	defer file.Close()
	audio, err := io.ReadAll(io.LimitReader(file, stt.MaxAudioBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read recording")
		return
	}
	if len(audio) > stt.MaxAudioBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "recording is too long (max 25 MB)")
		return
	}
	if len(audio) < stt.MinAudioBytes {
		writeError(w, http.StatusBadRequest, "the recording is too short: hold on a moment longer after tapping the mic")
		return
	}
	key, err := s.speechKey(r.Context(), store.STTKey, st, st.STTBaseURL)
	if err != nil {
		s.speechKeyError(w, r, err)
		return
	}
	c := &stt.Client{BaseURL: st.STTBaseURL, APIKey: key}
	start := time.Now()
	text, err := c.Transcribe(r.Context(), audio, hdr.Filename, hdr.Header.Get("Content-Type"), st.STTModel, st.STTLanguage)
	if err != nil {
		s.Log.Warn("transcription failed", "bytes", len(audio), "ms", time.Since(start).Milliseconds(), "err", err)
		writeError(w, http.StatusBadGateway, "speech to text failed: "+err.Error())
		return
	}
	s.Log.Info("transcribed", "bytes", len(audio), "ms", time.Since(start).Milliseconds())
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

// sttOverrides lets the admin try settings before saving them. An empty
// field falls back to the saved value.
type sttOverrides struct {
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"api_key"`
	Model    string `json:"model"`
	Language string `json:"language"`
}

// sttClient builds a client from saved settings plus overrides.
func (s *Server) sttClient(w http.ResponseWriter, r *http.Request, o sttOverrides) (*stt.Client, store.SystemSettings, bool) {
	st, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return nil, st, false
	}
	saved := st
	if o.BaseURL = strings.TrimRight(strings.TrimSpace(o.BaseURL), "/"); o.BaseURL != "" {
		st.STTBaseURL = o.BaseURL
	}
	if o.Model = strings.TrimSpace(o.Model); o.Model != "" {
		st.STTModel = o.Model
	}
	if o.Language = strings.TrimSpace(o.Language); o.Language != "" {
		st.STTLanguage = o.Language
	}
	if !validSpeechURL(st.STTBaseURL) {
		writeError(w, http.StatusBadRequest, "enter the speech server's base URL first, e.g. http://whisper:8000/v1")
		return nil, st, false
	}
	key := strings.TrimSpace(o.APIKey)
	if key == "" {
		if key, err = s.speechKey(r.Context(), store.STTKey, saved, st.STTBaseURL); err != nil {
			s.speechKeyError(w, r, err)
			return nil, st, false
		}
	}
	return &stt.Client{BaseURL: st.STTBaseURL, APIKey: key}, st, true
}

func (s *Server) adminSTTModels(w http.ResponseWriter, r *http.Request) {
	var o sttOverrides
	if !readJSON(w, r, &o) {
		return
	}
	c, _, ok := s.sttClient(w, r, o)
	if !ok {
		return
	}
	ids, err := c.ListModels(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"models": ids})
}

// adminTestSTT transcribes a short bundled clip with the given settings.
func (s *Server) adminTestSTT(w http.ResponseWriter, r *http.Request) {
	var o sttOverrides
	if !readJSON(w, r, &o) {
		return
	}
	c, st, ok := s.sttClient(w, r, o)
	if !ok {
		return
	}
	if st.STTModel == "" {
		writeError(w, http.StatusBadRequest, "choose a model first")
		return
	}
	start := time.Now()
	text, err := c.Transcribe(r.Context(), stt.Sample, "sample.wav", "audio/wav", st.STTModel, st.STTLanguage)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text, "ms": time.Since(start).Milliseconds()})
}
