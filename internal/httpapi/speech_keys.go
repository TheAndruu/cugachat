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
// and optional API key, set by the admin. A key is tied to the server it was
// saved for, so pointing the URL somewhere else can't send it there: the app
// never shows a saved key, and that would be a way to get at it.

// speechKeyStatus is what the admin screen shows for a key; never the key.
type speechKeyStatus struct {
	Configured bool   `json:"configured"`
	Last4      string `json:"last4,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
	Server     string `json:"server,omitempty"`
}

// keyServerError means the saved key is for a different server.
type keyServerError struct{ server string }

func (e keyServerError) Error() string {
	if e.server == "" {
		return "enter the API key again to use it with this server, or remove the saved one"
	}
	return "the saved API key is for " + e.server + ": enter the key for this server, or remove the saved one"
}

// speechServer is the part of a base URL a key is tied to: scheme, host and
// port. The path may change.
func speechServer(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// savedSpeechURL is the base URL in the settings for the server a key is for.
func savedSpeechURL(st store.SystemSettings, name store.SpeechKeyName) string {
	if name == store.TTSKey {
		return st.TTSBaseURL
	}
	return st.STTBaseURL
}

// keyAllowedFor checks that k may be sent to baseURL. A key saved before
// servers were recorded is for the one in the settings.
func keyAllowedFor(k *store.SpeechKey, savedURL, baseURL string) error {
	server := k.Server
	if server == "" {
		server = speechServer(savedURL)
	}
	if server == "" || server != speechServer(baseURL) {
		return keyServerError{server}
	}
	return nil
}

// checkSpeechURLChange runs before settings with a new base URL are saved.
func (s *Server) checkSpeechURLChange(ctx context.Context, name store.SpeechKeyName, old, st store.SystemSettings) error {
	from, to := savedSpeechURL(old, name), savedSpeechURL(st, name)
	if speechServer(from) == speechServer(to) {
		return nil
	}
	k, err := s.Store.GetSpeechKey(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if to != "" {
		return keyAllowedFor(k, from, to)
	}
	// Clearing the URL is fine, but note whose key this is first.
	if k.Server == "" {
		return s.Store.BindSpeechKey(ctx, name, *k, speechServer(from))
	}
	return nil
}

// speechKeyError answers a request that failed on speechKey or
// checkSpeechURLChange.
func (s *Server) speechKeyError(w http.ResponseWriter, r *http.Request, err error) {
	var other keyServerError
	if errors.As(err, &other) {
		writeError(w, http.StatusBadRequest, other.Error())
		return
	}
	s.internalError(w, r, err)
}

// validSpeechURL reports whether raw is an http(s) URL with a host.
func validSpeechURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// speechKey returns the saved key for use with baseURL, or "" if there is
// none. It's a keyServerError if the key is for another server. saved is the
// settings as stored, without overrides.
func (s *Server) speechKey(ctx context.Context, name store.SpeechKeyName, saved store.SystemSettings, baseURL string) (string, error) {
	k, err := s.Store.GetSpeechKey(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if err := keyAllowedFor(k, savedSpeechURL(saved, name), baseURL); err != nil {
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
		writeJSON(w, http.StatusOK, speechKeyStatus{Configured: true, Last4: k.Last4, UpdatedAt: k.UpdatedAt, Server: k.Server})
	}
}

func (s *Server) adminSetSpeechKey(name store.SpeechKeyName) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			APIKey string `json:"api_key"`
			// BaseURL is the server the key is for; empty means the saved one.
			BaseURL string `json:"base_url"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		key := strings.TrimSpace(req.APIKey)
		if len(key) < 8 || len(key) > 512 || strings.ContainsAny(key, " \t\r\n") {
			writeError(w, http.StatusBadRequest, "that doesn't look like an API key")
			return
		}
		baseURL := strings.TrimSpace(req.BaseURL)
		if baseURL == "" {
			st, err := s.Store.GetSystemSettings(r.Context())
			if err != nil {
				s.internalError(w, r, err)
				return
			}
			baseURL = savedSpeechURL(st, name)
		}
		if !validSpeechURL(baseURL) {
			writeError(w, http.StatusBadRequest, "enter the speech server's base URL first: the key is only sent to that server")
			return
		}
		enc, err := s.Chat.Secrets.Seal([]byte(key))
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if err := s.Store.SetSpeechKey(r.Context(), name, enc, key[len(key)-4:], speechServer(baseURL)); err != nil {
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
