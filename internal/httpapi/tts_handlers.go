package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"cugachat/internal/store"
	"cugachat/internal/stt"
	"cugachat/internal/tts"
)

// --- text to speech ---
//
// Text goes browser → CugaChat → speech server and the audio comes back the
// same way, so the key stays on the server. Neither is logged or stored.

// speak reads a piece of a reply aloud. The web app splits replies into short
// pieces and asks for them one by one.
func (s *Server) speak(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !st.TTSReady() {
		writeError(w, http.StatusNotFound, "text to speech is turned off")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	text := strings.TrimSpace(req.Text)
	chars := utf8.RuneCountInString(text)
	if chars == 0 {
		writeError(w, http.StatusBadRequest, "there is no text to read")
		return
	}
	if chars > tts.MaxInputChars {
		writeError(w, http.StatusBadRequest, "that's too much text to read at once (max "+strconv.Itoa(tts.MaxInputChars)+" characters)")
		return
	}
	key, err := s.speechKey(r.Context(), store.TTSKey, st, st.TTSBaseURL)
	if err != nil {
		s.speechKeyError(w, r, err)
		return
	}
	c := &tts.Client{BaseURL: st.TTSBaseURL, APIKey: key}
	start := time.Now()
	audio, ctype, err := c.Speak(r.Context(), text, st.TTSModel, st.TTSVoice, st.TTSSpeed)
	if err != nil {
		if r.Context().Err() != nil {
			return // the listener pressed stop
		}
		s.Log.Warn("text to speech failed", "chars", chars, "ms", time.Since(start).Milliseconds(), "err", err)
		writeError(w, http.StatusBadGateway, "text to speech failed: "+err.Error())
		return
	}
	s.Log.Info("spoke", "chars", chars, "bytes", len(audio), "ms", time.Since(start).Milliseconds())
	writeAudio(w, audio, ctype)
}

func writeAudio(w http.ResponseWriter, audio []byte, ctype string) {
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(audio)))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(audio)
}

// validTTSSpeed is the range OpenAI's API takes.
func validTTSSpeed(v float64) bool { return v >= 0.25 && v <= 4 }

// ttsOverrides lets the admin try settings before saving them. An empty
// field falls back to the saved value.
type ttsOverrides struct {
	BaseURL string  `json:"base_url"`
	APIKey  string  `json:"api_key"`
	Model   string  `json:"model"`
	Voice   string  `json:"voice"`
	Speed   float64 `json:"speed"`
}

// ttsSetup reads overrides from the request and applies them to the saved
// settings. The returned key is the one to use.
func (s *Server) ttsSetup(w http.ResponseWriter, r *http.Request) (st store.SystemSettings, key string, ok bool) {
	var o ttsOverrides
	if !readJSON(w, r, &o) {
		return st, "", false
	}
	st, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return st, "", false
	}
	saved := st
	if o.BaseURL = strings.TrimRight(strings.TrimSpace(o.BaseURL), "/"); o.BaseURL != "" {
		st.TTSBaseURL = o.BaseURL
	}
	if o.Model = strings.TrimSpace(o.Model); o.Model != "" {
		st.TTSModel = o.Model
	}
	if o.Voice = strings.TrimSpace(o.Voice); o.Voice != "" {
		st.TTSVoice = o.Voice
	}
	if o.Speed != 0 {
		st.TTSSpeed = o.Speed
	}
	if !validSpeechURL(st.TTSBaseURL) {
		writeError(w, http.StatusBadRequest, "enter the speech server's base URL first, e.g. http://kokoro:8880/v1")
		return st, "", false
	}
	if key = strings.TrimSpace(o.APIKey); key == "" {
		if key, err = s.speechKey(r.Context(), store.TTSKey, saved, st.TTSBaseURL); err != nil {
			s.speechKeyError(w, r, err)
			return st, "", false
		}
	}
	return st, key, true
}

func (s *Server) adminTTSModels(w http.ResponseWriter, r *http.Request) {
	st, key, ok := s.ttsSetup(w, r)
	if !ok {
		return
	}
	// The model list is the same call on any OpenAI-compatible server.
	ids, err := (&stt.Client{BaseURL: st.TTSBaseURL, APIKey: key}).ListModels(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"models": ids})
}

func (s *Server) adminTTSVoices(w http.ResponseWriter, r *http.Request) {
	st, key, ok := s.ttsSetup(w, r)
	if !ok {
		return
	}
	voices, err := (&tts.Client{BaseURL: st.TTSBaseURL, APIKey: key}).ListVoices(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"voices": voices})
}

// adminTestTTS speaks a short sentence with the given settings.
func (s *Server) adminTestTTS(w http.ResponseWriter, r *http.Request) {
	st, key, ok := s.ttsSetup(w, r)
	if !ok {
		return
	}
	if st.TTSModel == "" || st.TTSVoice == "" {
		writeError(w, http.StatusBadRequest, "choose a model and a voice first")
		return
	}
	if !validTTSSpeed(st.TTSSpeed) {
		writeError(w, http.StatusBadRequest, "speed must be between 0.25 and 4")
		return
	}
	audio, ctype, err := (&tts.Client{BaseURL: st.TTSBaseURL, APIKey: key}).Speak(r.Context(), tts.Sample, st.TTSModel, st.TTSVoice, st.TTSSpeed)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeAudio(w, audio, ctype)
}
