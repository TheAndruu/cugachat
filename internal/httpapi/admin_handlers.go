package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"cugachat/internal/attach"
	"cugachat/internal/auth"
	"cugachat/internal/provider"
	"cugachat/internal/store"
	"cugachat/internal/tools/search"
)

// --- users ---

func (s *Server) adminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) adminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if !validUsername(req.Username) {
		writeError(w, http.StatusBadRequest, "username must be 2-32 letters, digits, dots, dashes or underscores")
		return
	}
	if req.Role != "admin" {
		req.Role = "user"
	}
	temp := auth.RandomPassword()
	hash, err := auth.HashPassword(temp)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, err := s.Store.CreateUser(r.Context(), req.Username, strings.TrimSpace(req.DisplayName), hash, req.Role, true)
	if errors.Is(err, store.ErrUsernameTaken) {
		writeError(w, http.StatusConflict, "that username is taken")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// The temporary password is shown once; the user must change it on first sign-in.
	writeJSON(w, http.StatusCreated, map[string]any{"user": u, "temporary_password": temp})
}

func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request) {
	me := auth.UserFrom(r.Context())
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var req struct {
		DisplayName *string `json:"display_name"`
		Role        *string `json:"role"`
		Disabled    *bool   `json:"disabled"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Role != nil && *req.Role != "admin" && *req.Role != "user" {
		writeError(w, http.StatusBadRequest, "role must be admin or user")
		return
	}
	if id == me.ID && ((req.Role != nil && *req.Role != "admin") || (req.Disabled != nil && *req.Disabled)) {
		writeError(w, http.StatusBadRequest, "you can't demote or disable your own account")
		return
	}
	if err := s.Store.UpdateUser(r.Context(), id, store.UserPatch{DisplayName: req.DisplayName, Role: req.Role, Disabled: req.Disabled}); err != nil {
		s.storeError(w, r, err)
		return
	}
	if req.Disabled != nil && *req.Disabled {
		_ = s.Store.DeleteUserSessions(r.Context(), id, nil)
	}
	u, err := s.Store.GetUser(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request) {
	me := auth.UserFrom(r.Context())
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if id == me.ID {
		writeError(w, http.StatusBadRequest, "you can't delete your own account")
		return
	}
	if err := s.Store.DeleteUser(r.Context(), id); err != nil {
		s.storeError(w, r, err)
		return
	}
	if err := attach.RemoveUserDir(s.UploadsDir, id); err != nil {
		s.Log.Warn("remove user uploads", "user", id, "err", err)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) adminResetPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	temp := auth.RandomPassword()
	hash, err := auth.HashPassword(temp)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if err := s.Store.SetPassword(r.Context(), id, hash, true); err != nil {
		s.storeError(w, r, err)
		return
	}
	_ = s.Store.DeleteUserSessions(r.Context(), id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"temporary_password": temp})
}

// --- provider ---

// providerStatus is what the admin screen shows for one provider. The key
// itself never leaves the server.
type providerStatus struct {
	provider.Info
	Custom     bool   `json:"custom"`             // a server the admin added
	Kind       string `json:"kind,omitempty"`     // custom providers only: what kind of server
	BaseURL    string `json:"base_url,omitempty"` // custom providers only
	Configured bool   `json:"configured"`         // ready to use
	HasKey     bool   `json:"has_key"`
	Last4      string `json:"last4,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
}

func (s *Server) providerStatus(ctx context.Context, p provider.Provider) (providerStatus, error) {
	st := providerStatus{Info: p.Info()}
	pk, err := s.Store.GetProviderKey(ctx, st.ID)
	if errors.Is(err, store.ErrNotFound) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Configured, st.HasKey, st.Last4, st.UpdatedAt = true, true, pk.Last4, pk.UpdatedAt
	return st, nil
}

func (s *Server) adminListProviders(w http.ResponseWriter, r *http.Request) {
	out := []providerStatus{}
	for _, p := range s.Providers.All() {
		st, err := s.providerStatus(r.Context(), p)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out = append(out, st)
	}
	customs, err := s.Store.ListCustomProviders(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for _, c := range customs {
		out = append(out, customStatus(c))
	}
	writeJSON(w, http.StatusOK, out)
}

// pathProvider resolves {id} to a provider this build supports.
func (s *Server) pathProvider(w http.ResponseWriter, r *http.Request) (provider.Provider, bool) {
	p := s.Providers.Get(r.PathValue("id"))
	if p == nil {
		writeError(w, http.StatusNotFound, "unknown provider")
		return nil, false
	}
	return p, true
}

func (s *Server) adminSetProviderKey(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pathProvider(w, r)
	if !ok {
		return
	}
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
	if err := s.Store.SetProviderKey(r.Context(), p.Info().ID, enc, key[len(key)-4:]); err != nil {
		s.internalError(w, r, err)
		return
	}
	st, err := s.providerStatus(r.Context(), p)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// adminDeleteProvider removes a custom provider and its models. For a built-in
// provider it removes the key: its models stay configured but are hidden from
// users until a key is added again.
func (s *Server) adminDeleteProvider(w http.ResponseWriter, r *http.Request) {
	if id := r.PathValue("id"); s.Providers.Get(id) == nil {
		if err := s.Store.DeleteCustomProvider(r.Context(), id); err != nil {
			s.storeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	p, ok := s.pathProvider(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteProviderKey(r.Context(), p.Info().ID); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- models ---

func (s *Server) adminListModels(w http.ResponseWriter, r *http.Request) {
	models, err := s.Store.ListModels(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if models == nil {
		models = []*store.Model{}
	}
	writeJSON(w, http.StatusOK, models)
}

func (s *Server) adminSyncModels(w http.ResponseWriter, r *http.Request) {
	res, err := s.SyncModels(r.Context(), r.URL.Query().Get("provider"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// SyncSummary combines the sync results of every configured provider.
type SyncSummary struct {
	store.SyncResult
	// Failed maps provider name → error for providers that couldn't be synced;
	// their models are left unchanged.
	Failed map[string]string `json:"failed"`
}

// ErrNoProviders means no provider is set up yet, so there's nothing to sync.
var ErrNoProviders = errors.New("add a provider first")

// SyncModels refreshes the model list of every provider that's set up (also
// run daily), or just the one with the ID only, if it isn't empty. One
// provider failing doesn't stop the others.
func (s *Server) SyncModels(ctx context.Context, only string) (SyncSummary, error) {
	sum := SyncSummary{SyncResult: store.SyncResult{AutoDisabled: []string{}}, Failed: map[string]string{}}
	sys, err := s.Store.GetSystemSettings(ctx)
	if err != nil {
		return sum, err
	}
	tried := 0
	record := func(id, name string, res store.SyncResult, err error) {
		if err != nil {
			s.Log.Warn("model sync failed", "provider", id, "err", err)
			sum.Failed[name] = err.Error()
			return
		}
		sum.Total += res.Total
		sum.Added += res.Added
		sum.AutoDisabled = append(sum.AutoDisabled, res.AutoDisabled...)
	}
	for _, p := range s.Providers.All() {
		info := p.Info()
		if only != "" && info.ID != only {
			continue
		}
		key, err := s.Chat.APIKey(ctx, info.ID)
		if errors.Is(err, provider.ErrNoKey) {
			continue
		}
		tried++
		var res store.SyncResult
		if err == nil {
			res, err = s.syncProvider(ctx, p, key, sys.ZDROnly)
		}
		record(info.ID, info.Name, res, err)
	}
	customs, err := s.Store.ListCustomProviders(ctx)
	if err != nil {
		return sum, err
	}
	for _, c := range customs {
		if only != "" && c.ID != only {
			continue
		}
		tried++
		res, err := s.syncCustom(ctx, c)
		record(c.ID, c.Name, res, err)
	}
	if tried == 0 {
		return sum, ErrNoProviders
	}
	if len(sum.Failed) == tried {
		for name, msg := range sum.Failed {
			return sum, fmt.Errorf("%s: %s", name, msg)
		}
	}
	if len(sum.AutoDisabled) > 0 {
		s.Log.Warn("models auto-disabled during sync", "models", sum.AutoDisabled)
	}
	return sum, nil
}

func (s *Server) syncProvider(ctx context.Context, p provider.Provider, key string, zdrOnly bool) (store.SyncResult, error) {
	info := p.Info()
	list, err := p.ListModels(ctx, key)
	if err != nil {
		return store.SyncResult{}, err
	}
	if len(list) == 0 {
		return store.SyncResult{}, fmt.Errorf("%s returned no text models; not changing anything", info.Name)
	}
	return s.Store.SyncModels(ctx, info.ID, list, zdrOnly)
}

func (s *Server) adminUpdateModel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var req struct {
		Enabled     *bool   `json:"enabled"`
		DisplayName *string `json:"display_name"`
		store.ModelDetails
		Reset []string `json:"reset"` // details to return to what the server said
	}
	if !readJSON(w, r, &req) {
		return
	}
	m, err := s.Store.GetModel(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if req.Enabled != nil && *req.Enabled {
		sys, err := s.Store.GetSystemSettings(r.Context())
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if !m.Allowed(sys.ZDROnly) {
			writeError(w, http.StatusBadRequest, "this model isn't covered by zero data retention; turn off ZDR-only first if you really want it")
			return
		}
		if !m.Available {
			names, err := s.providerNames(r.Context())
			if err != nil {
				s.internalError(w, r, err)
				return
			}
			writeError(w, http.StatusBadRequest, "this model is no longer offered by "+names[m.Provider])
			return
		}
	}
	if req.DisplayName != nil {
		d := strings.TrimSpace(*req.DisplayName)
		if len([]rune(d)) > 60 {
			d = string([]rune(d)[:60])
		}
		req.DisplayName = &d
	}
	patch := store.ModelPatch{Enabled: req.Enabled, DisplayName: req.DisplayName}
	// Built-in providers' details always follow their model list.
	if m.Custom {
		if msg := checkModelDetails(req.ModelDetails); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
		patch.ModelDetails, patch.Reset = req.ModelDetails, req.Reset
	}
	if err := s.Store.UpdateModel(r.Context(), id, patch); err != nil {
		s.storeError(w, r, err)
		return
	}
	m, err = s.Store.GetModel(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// --- system settings ---

func (s *Server) adminGetSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// adminSetSettings changes the settings that are in the request, and keeps the
// others: they may have been changed on another page or device since.
func (s *Server) adminSetSettings(w http.ResponseWriter, r *http.Request) {
	change := json.RawMessage("{}")
	if !readJSON(w, r, &change) {
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	old, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	st := old
	if json.Unmarshal(change, &st) != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	st.SearxngURL = strings.TrimRight(strings.TrimSpace(st.SearxngURL), "/")
	if st.SearxngURL != "" {
		u, err := url.Parse(st.SearxngURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeError(w, http.StatusBadRequest, "SearXNG URL must be an http(s) URL")
			return
		}
	}
	st.STTBaseURL = strings.TrimRight(strings.TrimSpace(st.STTBaseURL), "/")
	if st.STTBaseURL != "" && !validSpeechURL(st.STTBaseURL) {
		writeError(w, http.StatusBadRequest, "speech server URL must be an http(s) URL")
		return
	}
	st.STTModel = strings.TrimSpace(st.STTModel)
	st.STTLanguage = strings.ToLower(strings.TrimSpace(st.STTLanguage))
	if st.STTLanguage != "" && !sttLanguage.MatchString(st.STTLanguage) {
		writeError(w, http.StatusBadRequest, "language should be a two-letter code such as \"en\", or empty to detect it")
		return
	}
	if st.STTMaxSeconds < 5 || st.STTMaxSeconds > 600 {
		st.STTMaxSeconds = 120
	}
	if st.STTEnabled && (st.STTBaseURL == "" || st.STTModel == "") {
		writeError(w, http.StatusBadRequest, "set the speech server URL and model before turning speech to text on")
		return
	}
	st.TTSBaseURL = strings.TrimRight(strings.TrimSpace(st.TTSBaseURL), "/")
	if st.TTSBaseURL != "" && !validSpeechURL(st.TTSBaseURL) {
		writeError(w, http.StatusBadRequest, "speech server URL must be an http(s) URL")
		return
	}
	st.TTSModel = strings.TrimSpace(st.TTSModel)
	st.TTSVoice = strings.TrimSpace(st.TTSVoice)
	if !validTTSSpeed(st.TTSSpeed) {
		writeError(w, http.StatusBadRequest, "speed must be between 0.25 and 4")
		return
	}
	if st.TTSEnabled && !st.TTSReady() {
		writeError(w, http.StatusBadRequest, "set the speech server URL, model and voice before turning text to speech on")
		return
	}
	for _, name := range []store.SpeechKeyName{store.STTKey, store.TTSKey} {
		if err := s.checkSpeechURLChange(r.Context(), name, old, st); err != nil {
			s.speechKeyError(w, r, err)
			return
		}
	}
	if st.SearchResults < 1 || st.SearchResults > 20 {
		st.SearchResults = 6
	}
	if st.MaxToolRounds < 1 || st.MaxToolRounds > 20 {
		st.MaxToolRounds = store.DefaultSystemSettings().MaxToolRounds
	}
	if st.SafeSearch < 0 || st.SafeSearch > 2 {
		st.SafeSearch = 1
	}
	switch st.LiveEffort {
	case "", "none", "low", "medium", "high":
	default:
		st.LiveEffort = ""
	}
	if !slices.Contains(store.LiveIntervals, st.LiveIntervalMinutes) {
		st.LiveIntervalMinutes = store.DefaultSystemSettings().LiveIntervalMinutes
	}
	if st.LiveQuietStart < 0 || st.LiveQuietStart > 23 || st.LiveQuietEnd < 0 || st.LiveQuietEnd > 23 {
		writeError(w, http.StatusBadRequest, "quiet hours must be hours of the day")
		return
	}
	if st.LiveItemCap < 1 || st.LiveItemCap > 100 {
		writeError(w, http.StatusBadRequest, "new items per source must be between 1 and 100")
		return
	}
	// Its model may be removed while it's on. That pauses it, and mustn't get
	// in the way of saving other settings.
	if st.LiveEnabled && st.LiveModelID == 0 && (!old.LiveEnabled || old.LiveModelID != 0) {
		writeError(w, http.StatusBadRequest, "pick a model before turning Live Wire on")
		return
	}
	for _, id := range []int64{st.TitleModelID, st.DefaultModelID, st.LiveModelID} {
		if id != 0 {
			if _, err := s.Store.GetModel(r.Context(), id); err != nil {
				writeError(w, http.StatusBadRequest, "unknown model selected")
				return
			}
		}
	}
	if st.ZDROnly && !old.ZDROnly {
		if err := s.Store.DisableNonZDR(r.Context()); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	if err := s.Store.SetSystemSettings(r.Context(), st); err != nil {
		s.internalError(w, r, err)
		return
	}
	if st.LiveEnabled != old.LiveEnabled || st.LiveIntervalMinutes != old.LiveIntervalMinutes ||
		st.LiveQuietStart != old.LiveQuietStart || st.LiveQuietEnd != old.LiveQuietEnd {
		if err := s.Live.Rescheduled(r.Context()); err != nil {
			s.internalError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) adminTestSearch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query      string `json:"query"`
		SearxngURL string `json:"searxng_url"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	st, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if req.SearxngURL != "" {
		st.SearxngURL = req.SearxngURL
	}
	if req.Query == "" {
		req.Query = "weather"
	}
	sp := &search.SearXNG{BaseURL: st.SearxngURL, SafeSearch: st.SafeSearch}
	results, err := sp.Search(r.Context(), req.Query, 5)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, results)
}

// adminSearchStats reports per-engine health from SearXNG (bundled instance:
// counts since it last started).
func (s *Server) adminSearchStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.GetSystemSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if u := r.URL.Query().Get("searxng_url"); u != "" {
		st.SearxngURL = u
	}
	stats, err := (&search.SearXNG{BaseURL: st.SearxngURL}).Stats(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// --- usage ---

func (s *Server) adminUsage(w http.ResponseWriter, r *http.Request) {
	month := r.URL.Query().Get("month") // YYYY-MM, default current
	start, err := time.ParseInLocation("2006-01", month, time.Local)
	if err != nil {
		n := time.Now()
		start = time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, time.Local)
	}
	end := start.AddDate(0, 1, 0)
	rows, err := s.Store.UsageBetween(r.Context(), start.UnixMilli(), end.UnixMilli())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	names, err := s.providerNames(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range rows {
		rows[i].ProviderName = names[rows[i].Provider]
	}
	writeJSON(w, http.StatusOK, map[string]any{"month": start.Format("2006-01"), "rows": rows})
}

// --- system ---

func fileSize(p string) int64 {
	if st, err := os.Stat(p); err == nil {
		return st.Size()
	}
	return 0
}

func (s *Server) adminSystem(w http.ResponseWriter, r *http.Request) {
	backups, err := store.ListBackups(s.BackupsDir)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":    s.Version,
		"go_version": runtime.Version(),
		"arch":       runtime.GOOS + "/" + runtime.GOARCH,
		"db_bytes":   fileSize(s.DBPath) + fileSize(s.DBPath+"-wal"),
		"backups":    backups,
	})
}

func (s *Server) adminBackup(w http.ResponseWriter, r *http.Request) {
	name, err := s.Store.Backup(r.Context(), s.BackupsDir, 14)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}
