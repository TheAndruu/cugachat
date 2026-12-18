package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"cugachat/internal/store"
)

// What speech to text and text to speech share: each has its own server URL
// and optional API key, set by the admin.

// speechKeyStatus is what the admin screen shows for a key; never the key.
type speechKeyStatus struct {
	Configured bool   `json:"configured"`
	Last4      string `json:"last4,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
}

// validSpeechURL reports whether raw is an http(s) URL with a host.
func validSpeechURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// speechKey returns the saved key, or "" if there is none.
func (s *Server) speechKey(ctx context.Context, name store.SpeechKeyName) (string, error) {
	k, err := s.Store.GetSpeechKey(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	b, err := s.Chat.Secrets.Open(k.KeyEnc)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Server) adminGetSpeechKey(name store.SpeechKeyName) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		k, err := s.Store.GetSpeechKey(r.Context(), name)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, speechKeyStatus{})
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, speechKeyStatus{Configured: true, Last4: k.Last4, UpdatedAt: k.UpdatedAt})
	}
}

func (s *Server) adminSetSpeechKey(name store.SpeechKeyName) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			APIKey string `json:"api_key"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		key := strings.TrimSpace(req.APIKey)
		if len(key) < 8 || len(key) > 512 || strings.ContainsAny(key, " \t\r\n") {
			writeError(w, http.StatusBadRequest, "that doesn't look like an API key")
			return
		}
		enc, err := s.Chat.Secrets.Seal([]byte(key))
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if err := s.Store.SetSpeechKey(r.Context(), name, enc, key[len(key)-4:]); err != nil {
			s.internalError(w, r, err)
			return
		}
		s.adminGetSpeechKey(name)(w, r)
	}
}

func (s *Server) adminDeleteSpeechKey(name store.SpeechKeyName) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.DeleteSpeechKey(r.Context(), name); err != nil {
			s.internalError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
