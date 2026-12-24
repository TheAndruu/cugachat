package httpapi

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"cugachat/internal/auth"
	"cugachat/internal/store"
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{2,32}$`)

func validUsername(u string) bool { return usernameRe.MatchString(u) }

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.CountUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needed": n == 0})
}

// setup creates the first admin. It requires the one-time token printed in
// the server log, so whoever reaches the page first can't claim the server.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token       string `json:"token"`
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	n, err := s.Store.CountUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n > 0 || s.setupToken == "" {
		writeError(w, http.StatusConflict, "setup is already complete")
		return
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Token)), []byte(s.setupToken)) != 1 {
		writeError(w, http.StatusForbidden, "wrong setup token: copy it from the server log")
		return
	}
	if !validUsername(req.Username) {
		writeError(w, http.StatusBadRequest, "username must be 2-32 letters, digits, dots, dashes or underscores")
		return
	}
	if err := auth.ValidatePassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, err := s.Store.CreateUser(r.Context(), req.Username, strings.TrimSpace(req.DisplayName), hash, "admin", false)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.setupToken = ""
	if err := s.Sessions.Start(w, r, u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.Log.Info("setup complete", "admin", u.Username)
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	userKey := "u:" + strings.ToLower(strings.TrimSpace(req.Username))
	if !s.limiter.Allowed(userKey) || !s.globalLimiter.Allowed("all") {
		writeError(w, http.StatusTooManyRequests, "too many failed sign-in attempts; try again in 15 minutes")
		return
	}
	u, err := s.Store.GetUserByUsername(r.Context(), strings.TrimSpace(req.Username))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	hash := ""
	if u != nil {
		hash = u.PasswordHash
	}
	if !auth.CheckPasswordOrDummy(hash, req.Password) || u == nil || u.Disabled {
		s.limiter.Fail(userKey)
		s.globalLimiter.Fail("all")
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	s.limiter.Reset(userKey)
	if err := s.Sessions.Start(w, r, u.ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.Sessions.End(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, auth.UserFrom(r.Context()))
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	var req struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Current) {
		writeError(w, http.StatusForbidden, "current password is wrong")
		return
	}
	if err := auth.ValidatePassword(req.New); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.New == req.Current {
		writeError(w, http.StatusBadRequest, "choose a different password")
		return
	}
	hash, err := auth.HashPassword(req.New)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.Store.SetPassword(r.Context(), u.ID, hash, false); err != nil {
		s.internalError(w, r, err)
		return
	}
	// Sign out other devices; keep this one.
	_ = s.Store.DeleteUserSessions(r.Context(), u.ID, auth.CurrentTokenHash(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	var st store.UserSettings
	if !readJSON(w, r, &st) {
		return
	}
	switch st.Theme {
	case "system", "light", "dark":
	default:
		st.Theme = "system"
	}
	if len(st.SystemPrompt) > 8000 {
		writeError(w, http.StatusBadRequest, "system prompt is too long")
		return
	}
	if err := s.Store.SetUserSettings(r.Context(), u.ID, st); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type userModel struct {
	ID             int64  `json:"id"`
	Label          string `json:"label"`
	Name           string `json:"name"`
	Provider       string `json:"provider"` // its name, e.g. "DeepInfra"
	ZDR            bool   `json:"zdr"`
	SupportsVision bool   `json:"supports_vision"`
	SupportsTools  bool   `json:"supports_tools"`
	ContextLength  int    `json:"context_length"`
	// Prices are per 1M tokens in cents, as charged now (after discounts).
	InputCentsPerMTok       float64 `json:"input_cents_per_mtok"`
	OutputCentsPerMTok      float64 `json:"output_cents_per_mtok"`
	CachedInputCentsPerMTok float64 `json:"cached_input_cents_per_mtok"`
	Discount                float64 `json:"discount"`
	Reasoning               string  `json:"reasoning"`
	Description             string  `json:"description"`
}

func (s *Server) usableModels(r *http.Request) ([]userModel, store.SystemSettings, error) {
	sys, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		return nil, sys, err
	}
	all, err := s.Store.ListModels(r.Context())
	if err != nil {
		return nil, sys, err
	}
	names, err := s.providerNames(r.Context())
	if err != nil {
		return nil, sys, err
	}
	out := []userModel{}
	for _, m := range all {
		if m.Usable(sys.ZDROnly) {
			out = append(out, userModel{ID: m.ID, Label: m.Label(), Name: m.Name, Provider: names[m.Provider], ZDR: m.ZDR,
				SupportsVision: m.SupportsVision, SupportsTools: m.SupportsTools, ContextLength: m.ContextLength,
				InputCentsPerMTok: m.InputCentsPerMTok, OutputCentsPerMTok: m.OutputCentsPerMTok,
				CachedInputCentsPerMTok: m.CachedInputCentsPerMTok, Discount: m.Discount,
				Reasoning: m.Reasoning, Description: m.Description})
		}
	}
	return out, sys, nil
}

func (s *Server) listUserModels(w http.ResponseWriter, r *http.Request) {
	models, _, err := s.usableModels(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, models)
}

// bootstrap returns everything the app needs on launch in one round trip.
func (s *Server) bootstrap(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFrom(r.Context())
	models, sys, err := s.usableModels(r)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	folders, err := s.Store.ListFolders(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	unread := 0
	if sys.LiveEnabled {
		if unread, err = s.Store.LiveUnread(r.Context(), u.ID); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":        u,
		"models":      models,
		"folders":     folders,
		"live_unread": unread,
		"config": map[string]any{
			"web_search_enabled": sys.WebSearchEnabled,
			"fetch_enabled":      sys.FetchEnabled,
			"default_model_id":   sys.DefaultModelID,
			"zdr_only":           sys.ZDROnly,
			"stt_enabled":        sys.STTReady(),
			"stt_max_seconds":    sys.STTMaxSeconds,
			"tts_enabled":        sys.TTSReady(),
			"live_enabled":       sys.LiveEnabled,
			"version":            s.Version,
		},
	})
}
