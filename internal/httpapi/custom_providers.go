package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"cugachat/internal/provider"
	"cugachat/internal/provider/custom"
	"cugachat/internal/store"
)

// Custom providers are OpenAI-compatible servers the admin adds by URL. Like
// the speech servers' keys, a saved key only goes to the server it was saved
// for: changing the URL to another server needs the key again.

func customStatus(p *store.CustomProvider) providerStatus {
	return providerStatus{
		Info:       provider.Info{ID: p.ID, Name: p.Name},
		Custom:     true,
		Kind:       p.Kind,
		BaseURL:    p.BaseURL,
		Configured: true, // a key is optional
		HasKey:     len(p.KeyEnc) > 0,
		Last4:      p.Last4,
		UpdatedAt:  p.KeyUpdatedAt,
	}
}

// cleanBaseURL checks a base URL and drops a trailing slash or endpoint path.
// We know where the API is for every kind but the generic one, so a bare
// address is enough for those.
func cleanBaseURL(kind, raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	raw = strings.TrimSuffix(raw, "/chat/completions")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(raw) > 500 {
		return "", errors.New("enter the server's base URL, e.g. http://192.168.1.50:11434/v1")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the base URL can't contain a password, ? or #; put the key in the API key field")
	}
	if u.Path == "" {
		switch kind {
		case custom.OpenAI:
		case custom.OpenRouter:
			raw += "/api/v1"
		default:
			raw += "/v1"
		}
	}
	return raw, nil
}

// cleanCustomKey checks a key. Local servers accept anything, so short ones are fine.
func cleanCustomKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if len(key) > 512 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", errors.New("that doesn't look like an API key")
	}
	return key, nil
}

// customProviderForm is what the admin fills in. When editing, an empty
// api_key keeps the saved one.
type customProviderForm struct {
	ID        string `json:"id"`   // only for a test of a saved provider
	Kind      string `json:"kind"` // fixed once it's added; empty means "openai"
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	RemoveKey bool   `json:"remove_key"`
}

// knownKind fills in the default kind and reports whether it's one we know.
func (f *customProviderForm) knownKind() bool {
	if f.Kind == "" {
		f.Kind = custom.OpenAI
	}
	return slices.Contains(custom.Kinds, f.Kind)
}

// checkCustomForm validates the form and seals a new key. old is nil for a new provider.
func (s *Server) checkCustomForm(w http.ResponseWriter, r *http.Request, f *customProviderForm, old *store.CustomProvider) (store.ProviderKeyChange, bool) {
	var change store.ProviderKeyChange
	bad := func(msg string) (store.ProviderKeyChange, bool) {
		writeError(w, http.StatusBadRequest, msg)
		return change, false
	}
	if old != nil {
		f.Kind = old.Kind
	}
	if !f.knownKind() {
		return bad("unknown kind of provider")
	}
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" || len([]rune(f.Name)) > 40 {
		return bad("give the provider a name of up to 40 characters")
	}
	for _, p := range s.Providers.All() {
		if strings.EqualFold(p.Info().Name, f.Name) {
			return bad(store.ErrNameTaken.Error())
		}
	}
	var err error
	if f.BaseURL, err = cleanBaseURL(f.Kind, f.BaseURL); err != nil {
		return bad(err.Error())
	}
	key, err := cleanCustomKey(f.APIKey)
	if err != nil {
		return bad(err.Error())
	}
	if key != "" {
		if change.Enc, err = s.Chat.Secrets.Seal([]byte(key)); err != nil {
			s.internalError(w, r, err)
			return change, false
		}
		if len(key) >= 8 { // more would give away a short key
			change.Last4 = key[len(key)-4:]
		}
		return change, true
	}
	change.Remove = f.RemoveKey
	if old != nil && len(old.KeyEnc) > 0 && !f.RemoveKey {
		if from := speechServer(old.BaseURL); from != speechServer(f.BaseURL) {
			return bad(keyServerError{from}.Error())
		}
	}
	return change, true
}

func (s *Server) customProviderSaved(w http.ResponseWriter, r *http.Request, status int, id string, err error) {
	if errors.Is(err, store.ErrNameTaken) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err == nil {
		var p *store.CustomProvider
		if p, err = s.Store.GetCustomProvider(r.Context(), id); err == nil {
			writeJSON(w, status, customStatus(p))
			return
		}
	}
	s.storeError(w, r, err)
}

func (s *Server) adminCreateProvider(w http.ResponseWriter, r *http.Request) {
	var f customProviderForm
	if !readJSON(w, r, &f) {
		return
	}
	key, ok := s.checkCustomForm(w, r, &f, nil)
	if !ok {
		return
	}
	id, err := s.Store.CreateCustomProvider(r.Context(), f.Kind, f.Name, f.BaseURL, key)
	s.customProviderSaved(w, r, http.StatusCreated, id, err)
}

func (s *Server) adminUpdateProvider(w http.ResponseWriter, r *http.Request) {
	old, err := s.Store.GetCustomProvider(r.Context(), r.PathValue("id"))
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	var f customProviderForm
	if !readJSON(w, r, &f) {
		return
	}
	key, ok := s.checkCustomForm(w, r, &f, old)
	if !ok {
		return
	}
	err = s.Store.UpdateCustomProvider(r.Context(), old.ID, old.BaseURL, f.Name, f.BaseURL, key)
	s.customProviderSaved(w, r, http.StatusOK, old.ID, err)
}

// adminTestProvider asks a custom provider's server for its model list, using
// the form's values before they're saved. With only an ID, it checks the
// saved provider.
func (s *Server) adminTestProvider(w http.ResponseWriter, r *http.Request) {
	var f customProviderForm
	if !readJSON(w, r, &f) {
		return
	}
	srv, key := &custom.Server{Name: "The server"}, ""
	if f.ID != "" {
		p, err := s.Store.GetCustomProvider(r.Context(), f.ID)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		f.Kind = p.Kind
		if f.BaseURL == "" {
			f.BaseURL = p.BaseURL
		}
		if len(p.KeyEnc) > 0 && f.APIKey == "" && !f.RemoveKey {
			if from := speechServer(p.BaseURL); from != speechServer(f.BaseURL) {
				writeError(w, http.StatusBadRequest, keyServerError{from}.Error())
				return
			}
			if srv, key, err = s.Chat.ConnectCustom(p); err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
		}
	}
	var err error
	if !f.knownKind() {
		writeError(w, http.StatusBadRequest, "unknown kind of provider")
		return
	}
	srv.Kind = f.Kind
	if srv.BaseURL, err = cleanBaseURL(f.Kind, f.BaseURL); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if f.APIKey != "" {
		if key, err = cleanCustomKey(f.APIKey); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), listTimeout)
	defer cancel()
	models, hasDetails, err := srv.Models(ctx, key)
	if err != nil && !errors.Is(err, custom.ErrNoList) {
		writeError(w, http.StatusBadGateway, adminError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": len(models), "has_list": err == nil, "has_details": hasDetails, "ms": time.Since(start).Milliseconds()})
}

// adminError is an error with its cause, which chats leave out.
func adminError(err error) string {
	var off *custom.UnreachableError
	if errors.As(err, &off) {
		return "the server can't be reached: " + off.Err.Error()
	}
	return err.Error()
}

// listTimeout covers a server's model list and details: Ollama is asked about
// each model.
const listTimeout = time.Minute

// syncCustom refreshes a custom provider's models and what's known about them. A server without a
// model list, or with an empty one, leaves its models as they are.
func (s *Server) syncCustom(ctx context.Context, p *store.CustomProvider) (store.SyncResult, error) {
	none := store.SyncResult{AutoDisabled: []string{}}
	srv, key, err := s.Chat.ConnectCustom(p)
	if err != nil {
		return none, err
	}
	lctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	models, _, err := srv.Models(lctx, key)
	if errors.Is(err, custom.ErrNoList) || (err == nil && len(models) == 0) {
		return none, nil
	}
	if err != nil {
		return none, errors.New(adminError(err))
	}
	return s.Store.SyncCustomModels(ctx, p.ID, models)
}

// adminAddModel adds a model to a custom provider by name.
func (s *Server) adminAddModel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Name     string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 200 {
		writeError(w, http.StatusBadRequest, "enter the model's name as the server knows it")
		return
	}
	id, err := s.Store.AddModel(r.Context(), req.Provider, req.Name)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	m, err := s.Store.GetModel(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

// adminDeleteModel removes a model that was added by name.
func (s *Server) adminDeleteModel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if err := s.Store.DeleteModel(r.Context(), id); err != nil {
		s.storeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkModelDetails returns what's wrong with details an admin entered, or "".
func checkModelDetails(d store.ModelDetails) string {
	if c := d.ContextLength; c != nil && *c != 0 && (*c < 1000 || *c > 100_000_000) {
		return "the context window must be at least 1,000 tokens, or 0 if you don't know it"
	}
	if d.Reasoning != nil {
		switch *d.Reasoning {
		case store.ReasoningNone, store.ReasoningEffort, store.ReasoningToggle:
		default:
			return "unknown reasoning setting"
		}
	}
	for _, p := range []*float64{d.InputCentsPerMTok, d.OutputCentsPerMTok, d.CachedInputCentsPerMTok} {
		if p != nil && (*p < 0 || *p > 1_000_000) {
			return "enter a price of 0 or more"
		}
	}
	return ""
}

// providerNames maps every provider's ID to its name, including custom ones
// that were removed.
func (s *Server) providerNames(ctx context.Context) (map[string]string, error) {
	names, err := s.Store.CustomProviderNames(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range s.Providers.All() {
		names[p.Info().ID] = p.Info().Name
	}
	return names, nil
}
