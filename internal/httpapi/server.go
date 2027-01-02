// Package httpapi exposes the JSON/SSE API and serves the embedded web app.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"cugachat/internal/auth"
	"cugachat/internal/chat"
	"cugachat/internal/livewire"
	"cugachat/internal/provider"
	"cugachat/internal/store"
)

type Server struct {
	Store      *store.Store
	Sessions   *auth.Sessions
	Chat       *chat.Service
	Live       *livewire.Service
	Providers  *provider.Registry
	Log        *slog.Logger
	Static     fs.FS // built web app (may be nil in tests)
	Version    string
	UploadsDir string
	BackupsDir string
	DBPath     string

	limiter       *auth.Limiter // failed logins per username
	globalLimiter *auth.Limiter // failed logins overall, against password spraying

	setupMu    sync.Mutex
	setupToken string

	settingsMu sync.Mutex // held while the system settings are changed
}

// SetSetupToken enables the first-run setup flow with a one-time token.
func (s *Server) SetSetupToken(tok string) {
	s.setupMu.Lock()
	s.setupToken = tok
	s.setupMu.Unlock()
}

func (s *Server) Handler() http.Handler {
	s.limiter = auth.NewLimiter(8, 15*time.Minute)
	s.globalLimiter = auth.NewLimiter(40, 15*time.Minute)
	mux := http.NewServeMux()

	// public
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/setup", s.setupStatus)
	mux.HandleFunc("POST /api/setup", s.setup)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)

	// signed-in users
	u := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.requireUser(h, false)) }
	u("GET /api/me", s.me)
	u("POST /api/me/password", s.changePassword)
	u("PUT /api/me/settings", s.updateSettings)
	u("GET /api/bootstrap", s.bootstrap)
	u("GET /api/models", s.listUserModels)
	u("GET /api/folders", s.listFolders)
	u("POST /api/folders", s.createFolder)
	u("PATCH /api/folders/{id}", s.updateFolder)
	u("DELETE /api/folders/{id}", s.deleteFolder)
	u("GET /api/conversations", s.listConversations)
	u("POST /api/conversations", s.createConversation)
	u("GET /api/conversations/{id}", s.getConversation)
	u("PATCH /api/conversations/{id}", s.updateConversation)
	u("DELETE /api/conversations/{id}", s.trashConversation)
	u("POST /api/conversations/{id}/restore", s.restoreConversation)
	u("DELETE /api/conversations/{id}/permanent", s.deleteConversationPermanently)
	u("POST /api/trash/empty", s.emptyTrash)
	u("POST /api/conversations/{id}/messages", s.sendMessage)
	u("POST /api/conversations/{id}/messages/{mid}/regenerate", s.regenerate)
	u("POST /api/conversations/{id}/messages/{mid}/fork", s.forkConversation)
	u("PUT /api/conversations/{id}/leaf", s.setLeaf)
	u("GET /api/context", s.contextEstimate)
	u("GET /api/generations/{id}/stream", s.streamGeneration)
	u("POST /api/generations/{id}/stop", s.stopGeneration)
	u("POST /api/attachments", s.uploadAttachment)
	u("GET /api/attachments/{id}", s.getAttachment)
	u("DELETE /api/attachments/{id}", s.deleteAttachment)
	u("GET /api/search", s.search)
	u("GET /api/export", s.export)
	u("POST /api/stt/transcribe", s.transcribe)
	u("POST /api/tts/speak", s.speak)
	u("GET /api/live", s.liveFeed)
	u("GET /api/live/unread", s.liveUnread)
	u("POST /api/live/opened", s.liveOpened)
	u("GET /api/live/entries/{id}/image", s.liveImage)
	u("GET /api/live/settings", s.liveSettings)
	u("POST /api/live/preview", s.livePreview)
	u("POST /api/live/sources", s.liveAddSource)
	u("PUT /api/live/sources/{id}", s.liveFollow)
	u("DELETE /api/live/sources/{id}", s.liveUnfollow)
	u("POST /api/live/excludes", s.liveChangeExcludes)

	// admin
	a := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.requireUser(h, true)) }
	a("GET /api/admin/users", s.adminListUsers)
	a("POST /api/admin/users", s.adminCreateUser)
	a("PATCH /api/admin/users/{id}", s.adminUpdateUser)
	a("DELETE /api/admin/users/{id}", s.adminDeleteUser)
	a("POST /api/admin/users/{id}/reset-password", s.adminResetPassword)
	a("GET /api/admin/providers", s.adminListProviders)
	a("PUT /api/admin/providers/{id}", s.adminSetProviderKey)
	a("DELETE /api/admin/providers/{id}", s.adminDeleteProvider)
	a("POST /api/admin/providers", s.adminCreateProvider)
	a("PATCH /api/admin/providers/{id}", s.adminUpdateProvider)
	a("POST /api/admin/providers/test", s.adminTestProvider)
	a("GET /api/admin/models", s.adminListModels)
	a("POST /api/admin/models", s.adminAddModel)
	a("DELETE /api/admin/models/{id}", s.adminDeleteModel)
	a("POST /api/admin/models/sync", s.adminSyncModels)
	a("PATCH /api/admin/models/{id}", s.adminUpdateModel)
	a("GET /api/admin/settings", s.adminGetSettings)
	a("PUT /api/admin/settings", s.adminSetSettings)
	a("POST /api/admin/search/test", s.adminTestSearch)
	a("GET /api/admin/search/stats", s.adminSearchStats)
	a("GET /api/admin/stt/key", s.adminGetSpeechKey(store.STTKey))
	a("PUT /api/admin/stt/key", s.adminSetSpeechKey(store.STTKey))
	a("DELETE /api/admin/stt/key", s.adminDeleteSpeechKey(store.STTKey))
	a("POST /api/admin/stt/models", s.adminSTTModels)
	a("POST /api/admin/stt/test", s.adminTestSTT)
	a("GET /api/admin/tts/key", s.adminGetSpeechKey(store.TTSKey))
	a("PUT /api/admin/tts/key", s.adminSetSpeechKey(store.TTSKey))
	a("DELETE /api/admin/tts/key", s.adminDeleteSpeechKey(store.TTSKey))
	a("POST /api/admin/tts/models", s.adminTTSModels)
	a("POST /api/admin/tts/voices", s.adminTTSVoices)
	a("POST /api/admin/tts/test", s.adminTestTTS)
	a("GET /api/admin/live", s.adminLive)
	a("POST /api/admin/live/run", s.adminLiveRun)
	a("POST /api/admin/live/sources", s.adminLiveAddSource)
	a("DELETE /api/admin/live/sources/{id}", s.adminLiveRemoveSource)
	a("GET /api/admin/usage", s.adminUsage)
	a("GET /api/admin/system", s.adminSystem)
	a("POST /api/admin/backup", s.adminBackup)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/", s.staticHandler())

	return s.securityHeaders(s.csrf(mux))
}

// --- middleware ---

// media-src allows blob: for replies read aloud, which the page fetches and
// then plays.
const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; " +
	"font-src 'self' data:; connect-src 'self'; manifest-src 'self'; worker-src 'self'; frame-ancestors 'none'; " +
	"base-uri 'none'; form-action 'self'; object-src 'none'"

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(self), microphone=(self), geolocation=(), interest-cohort=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// csrf requires a custom header on state-changing API calls. Browsers can't
// send custom headers cross-origin without a CORS preflight, which this
// server never approves, so forged cross-site requests are rejected.
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("X-CugaChat") != "1" {
				writeError(w, http.StatusForbidden, "missing X-CugaChat header")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireUser(next http.HandlerFunc, admin bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.Sessions.Resolve(w, r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "not signed in")
			return
		}
		if u.MustChangePassword {
			switch r.URL.Path {
			case "/api/me", "/api/me/password", "/api/bootstrap":
			default:
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "password change required", "code": "password_change_required"})
				return
			}
		}
		if admin && !u.IsAdmin() {
			writeError(w, http.StatusForbidden, "admins only")
			return
		}
		next(w, r.WithContext(auth.WithUser(r.Context(), u)))
	})
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// storeError maps store errors to responses.
func (s *Server) storeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.internalError(w, r, err)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DB.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.Version})
}

// --- static web app ---

func (s *Server) staticHandler() http.Handler {
	if s.Static == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "web app not built", http.StatusNotFound)
		})
	}
	fileServer := http.FileServerFS(s.Static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p != "" {
			if f, err := s.Static.Open(p); err == nil {
				st, _ := f.Stat()
				f.Close()
				if st != nil && !st.IsDir() {
					if strings.HasPrefix(p, "assets/") {
						w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
					} else {
						w.Header().Set("Cache-Control", "no-cache")
					}
					fileServer.ServeHTTP(w, r)
					return
				}
			}
		}
		// SPA fallback: every other path renders the app shell.
		b, err := fs.ReadFile(s.Static, "index.html")
		if err != nil {
			http.Error(w, "web app not built", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	})
}
