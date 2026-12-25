package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// SystemSettings are admin-controlled and apply to every user.
type SystemSettings struct {
	ZDROnly          bool   `json:"zdr_only"`
	WebSearchEnabled bool   `json:"web_search_enabled"`
	SearxngURL       string `json:"searxng_url"`
	SearchResults    int    `json:"search_results"`
	SafeSearch       int    `json:"safe_search"` // 0 off, 1 moderate, 2 strict
	// MaxToolRounds caps rounds of tool calls (searches and page reads) per
	// reply; calls the model makes together count as one round.
	MaxToolRounds  int   `json:"max_tool_rounds"`
	FetchEnabled   bool  `json:"fetch_enabled"`
	TitleModelID   int64 `json:"title_model_id"`
	DefaultModelID int64 `json:"default_model_id"`

	// Speech to text through an OpenAI-compatible server. The API key is
	// stored separately, encrypted (see GetSpeechKey).
	STTEnabled    bool   `json:"stt_enabled"`
	STTBaseURL    string `json:"stt_base_url"`
	STTModel      string `json:"stt_model"`
	STTLanguage   string `json:"stt_language"`
	STTMaxSeconds int    `json:"stt_max_seconds"`

	// Text to speech, likewise through an OpenAI-compatible server.
	TTSEnabled bool    `json:"tts_enabled"`
	TTSBaseURL string  `json:"tts_base_url"`
	TTSModel   string  `json:"tts_model"`
	TTSVoice   string  `json:"tts_voice"`
	TTSSpeed   float64 `json:"tts_speed"` // 1 is normal

	// Live Wire: everyone's news feeds, refreshed together (see internal/livewire).
	LiveEnabled         bool   `json:"live_enabled"`
	LiveModelID         int64  `json:"live_model_id"`         // 0 = not picked, so it can't run
	LiveEffort          string `json:"live_reasoning_effort"` // see Model.EffortFor
	LiveIntervalMinutes int    `json:"live_interval_minutes"`
	// No refreshes from LiveQuietStart to LiveQuietEnd (hours of the day in
	// the server's time zone). The same hour twice means no quiet hours.
	LiveQuietStart int `json:"live_quiet_start"`
	LiveQuietEnd   int `json:"live_quiet_end"`
	// LiveItemCap is how many new items to take from a source per refresh.
	LiveItemCap int `json:"live_item_cap"`
}

// LiveIntervals are the choices for LiveIntervalMinutes.
var LiveIntervals = []int{30, 60, 120, 180, 360, 720, 1440}

// STTReady reports whether speech to text is on and fully set up.
func (st SystemSettings) STTReady() bool {
	return st.STTEnabled && st.STTBaseURL != "" && st.STTModel != ""
}

// TTSReady reports whether text to speech is on and fully set up.
func (st SystemSettings) TTSReady() bool {
	return st.TTSEnabled && st.TTSBaseURL != "" && st.TTSModel != "" && st.TTSVoice != ""
}

func DefaultSystemSettings() SystemSettings {
	return SystemSettings{
		ZDROnly:          true,
		WebSearchEnabled: false,
		SearxngURL:       "http://searxng:8080",
		SearchResults:    6,
		SafeSearch:       1,
		MaxToolRounds:    5,
		FetchEnabled:     true,
		STTMaxSeconds:    120,
		TTSSpeed:         1,

		LiveIntervalMinutes: 120,
		// Clear of the nightly backup (3:00) and updates (4:30 to 5:00).
		LiveQuietStart: 0,
		LiveQuietEnd:   6,
		LiveItemCap:    20,
	}
}

// setting returns a row of the settings table, or ErrNotFound.
func (s *Store) setting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return value, err
}

func (s *Store) putSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (s *Store) GetSystemSettings(ctx context.Context) (SystemSettings, error) {
	st := DefaultSystemSettings()
	raw, err := s.setting(ctx, "system")
	if errors.Is(err, ErrNotFound) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	err = json.Unmarshal([]byte(raw), &st)
	return st, err
}

func (s *Store) SetSystemSettings(ctx context.Context, st SystemSettings) error {
	b, _ := json.Marshal(st)
	return s.putSetting(ctx, "system", string(b))
}

// --- speech server keys ---

// SpeechKey is a speech server's API key, sealed by the caller.
type SpeechKey struct {
	KeyEnc    []byte `json:"enc"`
	Last4     string `json:"last4"`
	UpdatedAt int64  `json:"updated_at"`
	// Server is the only server the key may be sent to, e.g.
	// "http://whisper:8000". Empty for keys saved before this was recorded.
	Server string `json:"server,omitempty"`
}

// SpeechKeyName says which server a key is for: the settings row it's in.
type SpeechKeyName string

const (
	STTKey SpeechKeyName = "stt_api_key"
	TTSKey SpeechKeyName = "tts_api_key"
)

func (s *Store) GetSpeechKey(ctx context.Context, name SpeechKeyName) (*SpeechKey, error) {
	raw, err := s.setting(ctx, string(name))
	if err != nil {
		return nil, err
	}
	var k SpeechKey
	if err := json.Unmarshal([]byte(raw), &k); err != nil {
		return nil, err
	}
	if len(k.KeyEnc) == 0 {
		return nil, ErrNotFound
	}
	return &k, nil
}

func (s *Store) SetSpeechKey(ctx context.Context, name SpeechKeyName, enc []byte, last4, server string) error {
	return s.putSpeechKey(ctx, name, SpeechKey{KeyEnc: enc, Last4: last4, UpdatedAt: now(), Server: server})
}

// BindSpeechKey records which server a saved key is for.
func (s *Store) BindSpeechKey(ctx context.Context, name SpeechKeyName, k SpeechKey, server string) error {
	k.Server = server
	return s.putSpeechKey(ctx, name, k)
}

func (s *Store) putSpeechKey(ctx context.Context, name SpeechKeyName, k SpeechKey) error {
	b, _ := json.Marshal(k)
	return s.putSetting(ctx, string(name), string(b))
}

func (s *Store) DeleteSpeechKey(ctx context.Context, name SpeechKeyName) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, string(name))
	return err
}

// --- providers ---

type ProviderKey struct {
	ID        string
	KeyEnc    []byte
	Last4     string
	UpdatedAt int64
}

func (s *Store) GetProviderKey(ctx context.Context, id string) (*ProviderKey, error) {
	var p ProviderKey
	err := s.DB.QueryRowContext(ctx, `SELECT id, api_key_enc, api_key_last4, updated_at FROM providers WHERE id = ?`, id).
		Scan(&p.ID, &p.KeyEnc, &p.Last4, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if len(p.KeyEnc) == 0 {
		return nil, ErrNotFound
	}
	return &p, nil
}

func (s *Store) SetProviderKey(ctx context.Context, id string, enc []byte, last4 string) error {
	return setProviderKey(ctx, s.DB, id, enc, last4)
}

func setProviderKey(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, id string, enc []byte, last4 string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO providers(id, api_key_enc, api_key_last4, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET api_key_enc = excluded.api_key_enc, api_key_last4 = excluded.api_key_last4, updated_at = excluded.updated_at`,
		id, enc, last4, now())
	return err
}

func (s *Store) DeleteProviderKey(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM providers WHERE id = ?`, id)
	return err
}

// --- models ---

type Model struct {
	ID                 int64   `json:"id"`
	Provider           string  `json:"provider"`
	Name               string  `json:"name"`
	DisplayName        string  `json:"display_name"`
	Description        string  `json:"description"`
	Enabled            bool    `json:"enabled"`
	ZDR                bool    `json:"zdr"`
	Available          bool    `json:"available"`
	Deprecated         bool    `json:"deprecated"`
	ReplacedBy         string  `json:"replaced_by"`
	SupportsTools      bool    `json:"supports_tools"`
	SupportsVision     bool    `json:"supports_vision"`
	ContextLength      int     `json:"context_length"`
	InputCentsPerMTok  float64 `json:"input_cents_per_mtok"`
	OutputCentsPerMTok float64 `json:"output_cents_per_mtok"`
	// Prices above are what's charged now, after Discount (fraction off list).
	Discount                float64 `json:"discount"`
	CachedInputCentsPerMTok float64 `json:"cached_input_cents_per_mtok"`
	// Custom is true for a model on a server the admin added. The admin vouches
	// for that server, so the ZDR-only policy doesn't apply, and fills in the
	// model's details.
	Custom bool `json:"custom"`
	// Manual is true when the admin typed the model's name.
	Manual bool `json:"manual"`
	// ProviderConfigured is true when the model's provider has an API key, or
	// is a server the admin added (those may need none).
	ProviderConfigured bool `json:"provider_configured"`
	// Reasoning says how reasoning can be controlled: ReasoningNone,
	// ReasoningEffort or ReasoningToggle.
	Reasoning string `json:"reasoning"`
	// For custom providers' models: what the server said about the model, and
	// which details the admin set instead.
	Detected DetectedDetails `json:"detected"`
	Edited   []string        `json:"edited"`
	Flag     string          `json:"flag"`
	SyncedAt int64           `json:"synced_at"`
}

const (
	ReasoningNone   = ""       // not a reasoning model, or no control
	ReasoningEffort = "effort" // low / medium / high; can't be turned off
	ReasoningToggle = "toggle" // off / low / medium / high
)

// EffortFor maps a requested reasoning effort ("", "none", "low", "medium",
// "high") to what should be sent for this model. Anything unset or not
// supported becomes the model's lowest setting ("none" where reasoning can be
// turned off, else "low"), so the default never depends on the model.
// Models without reasoning control get "" (send nothing).
func (m *Model) EffortFor(requested string) string {
	switch m.Reasoning {
	case ReasoningToggle:
		switch requested {
		case "none", "low", "medium", "high":
			return requested
		}
		return "none"
	case ReasoningEffort:
		switch requested {
		case "low", "medium", "high":
			return requested
		}
		return "low"
	}
	return ""
}

// Label is what users see.
func (m *Model) Label() string {
	if m.DisplayName != "" {
		return m.DisplayName
	}
	if i := strings.LastIndex(m.Name, "/"); i >= 0 {
		return m.Name[i+1:]
	}
	return m.Name
}

// Usable reports whether users may chat with the model under the given policy.
func (m *Model) Usable(zdrOnly bool) bool {
	return m.Enabled && m.Available && m.ProviderConfigured && m.Allowed(zdrOnly)
}

// Allowed reports whether the ZDR-only policy lets the model be turned on.
func (m *Model) Allowed(zdrOnly bool) bool {
	return m.ZDR || m.Custom || !zdrOnly
}

const modelCols = `id, provider, name, display_name, description, enabled, zdr, available, deprecated, replaced_by,
	supports_tools, supports_vision, context_length, input_cents_per_mtok, output_cents_per_mtok, discount, cached_input_cents_per_mtok,
	manual, EXISTS (SELECT 1 FROM custom_providers c WHERE c.id = models.provider AND c.deleted_at IS NULL),
	EXISTS (SELECT 1 FROM providers p WHERE p.id = models.provider AND length(p.api_key_enc) > 0), COALESCE(reasoning, ''), detected, edited, flag, synced_at`

func scanModel(row interface{ Scan(...any) error }) (*Model, error) {
	var m Model
	var detected, edited string
	err := row.Scan(&m.ID, &m.Provider, &m.Name, &m.DisplayName, &m.Description, &m.Enabled, &m.ZDR, &m.Available,
		&m.Deprecated, &m.ReplacedBy, &m.SupportsTools, &m.SupportsVision, &m.ContextLength, &m.InputCentsPerMTok, &m.OutputCentsPerMTok,
		&m.Discount, &m.CachedInputCentsPerMTok, &m.Manual, &m.Custom, &m.ProviderConfigured, &m.Reasoning, &detected, &edited, &m.Flag, &m.SyncedAt)
	m.ProviderConfigured = m.ProviderConfigured || m.Custom
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err == nil {
		err = json.Unmarshal([]byte(detected), &m.Detected)
	}
	if err == nil {
		err = json.Unmarshal([]byte(edited), &m.Edited)
	}
	return &m, err
}

func (s *Store) ListModels(ctx context.Context) ([]*Model, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+modelCols+` FROM models ORDER BY enabled DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Model
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetModel(ctx context.Context, id int64) (*Model, error) {
	return scanModel(s.DB.QueryRowContext(ctx, `SELECT `+modelCols+` FROM models WHERE id = ?`, id))
}

// SyncedModel is what a provider reports about a model during sync.
type SyncedModel struct {
	Name               string
	Description        string
	ZDR                bool
	Deprecated         bool
	ReplacedBy         string
	SupportsVision     bool
	SupportsTools      bool
	ContextLength      int
	InputCentsPerMTok  float64
	OutputCentsPerMTok float64
	// Discount is the fraction off list price already applied to the prices
	// above; CachedInputCentsPerMTok is 0 when the provider doesn't say.
	Discount                float64
	CachedInputCentsPerMTok float64
	Reasoning               string // see Model.Reasoning
}

type SyncResult struct {
	Total        int      `json:"total"`
	Added        int      `json:"added"`
	AutoDisabled []string `json:"auto_disabled"`
}

// SyncModels upserts the provider's model list. Enabled models that lost ZDR
// (when zdrOnly) or disappeared are disabled and flagged.
func (s *Store) SyncModels(ctx context.Context, provider string, list []SyncedModel, zdrOnly bool) (SyncResult, error) {
	var res SyncResult
	res.AutoDisabled = []string{}
	t := now()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var before int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM models WHERE provider = ?`, provider).Scan(&before); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE models SET available = 0 WHERE provider = ?`, provider); err != nil {
			return err
		}
		for _, m := range list {
			// Capabilities (vision, tools, reasoning mode, context window)
			// always follow the provider's listing: a model has them or it
			// doesn't, and the provider's API enforces it, so there's
			// nothing for an admin to choose.
			_, err := tx.ExecContext(ctx, `INSERT INTO models (provider, name, description, zdr, available, deprecated, replaced_by,
					supports_vision, supports_tools, context_length, input_cents_per_mtok, output_cents_per_mtok, discount, cached_input_cents_per_mtok, reasoning, synced_at)
				VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(provider, name) DO UPDATE SET description = excluded.description, zdr = excluded.zdr, available = 1,
					flag = CASE flag WHEN 'unavailable' THEN '' ELSE flag END,
					deprecated = excluded.deprecated, replaced_by = excluded.replaced_by, context_length = excluded.context_length,
					supports_vision = excluded.supports_vision, supports_tools = excluded.supports_tools,
					input_cents_per_mtok = excluded.input_cents_per_mtok, output_cents_per_mtok = excluded.output_cents_per_mtok,
					discount = excluded.discount, cached_input_cents_per_mtok = excluded.cached_input_cents_per_mtok,
					reasoning = excluded.reasoning, synced_at = excluded.synced_at`,
				provider, m.Name, m.Description, boolInt(m.ZDR), boolInt(m.Deprecated), m.ReplacedBy, boolInt(m.SupportsVision),
				boolInt(m.SupportsTools), m.ContextLength, m.InputCentsPerMTok, m.OutputCentsPerMTok, m.Discount, m.CachedInputCentsPerMTok, m.Reasoning, t)
			if err != nil {
				return err
			}
		}
		res.Total = len(list)
		var after int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM models WHERE provider = ?`, provider).Scan(&after); err != nil {
			return err
		}
		res.Added = after - before
		// Auto-disable enabled models that are gone, or no longer ZDR under a ZDR-only policy.
		rows, err := tx.QueryContext(ctx, `SELECT id, name, available, zdr FROM models WHERE provider = ? AND enabled = 1
			AND (available = 0 OR (zdr = 0 AND ?))`, provider, boolInt(zdrOnly))
		if err != nil {
			return err
		}
		type dis struct {
			id   int64
			flag string
		}
		var disable []dis
		for rows.Next() {
			var id int64
			var name string
			var avail, zdr bool
			if err := rows.Scan(&id, &name, &avail, &zdr); err != nil {
				rows.Close()
				return err
			}
			flag := "lost_zdr"
			if !avail {
				flag = "unavailable"
			}
			disable = append(disable, dis{id, flag})
			res.AutoDisabled = append(res.AutoDisabled, name)
		}
		rows.Close()
		for _, d := range disable {
			if _, err := tx.ExecContext(ctx, `UPDATE models SET enabled = 0, flag = ? WHERE id = ?`, d.flag, d.id); err != nil {
				return err
			}
		}
		return nil
	})
	return res, err
}

type ModelPatch struct {
	Enabled     *bool
	DisplayName *string
	// The rest only apply to custom providers' models. Reset names details
	// (as in their JSON) to return to what the server said.
	ModelDetails
	Reset []string
}

func (s *Store) UpdateModel(ctx context.Context, id int64, p ModelPatch) error {
	sets, args := []string{}, []any{}
	if p.Enabled != nil {
		sets, args = append(sets, "enabled = ?"), append(args, boolInt(*p.Enabled))
		if *p.Enabled {
			sets = append(sets, "flag = ''")
		}
	}
	if p.DisplayName != nil {
		sets, args = append(sets, "display_name = ?"), append(args, *p.DisplayName)
	}
	details := len(p.Reset) > 0 || p.ModelDetails != (ModelDetails{})
	if len(sets) == 0 && !details {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if len(sets) > 0 {
			res, err := tx.ExecContext(ctx, `UPDATE models SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, id)...)
			if err := affected(res, err); err != nil {
				return err
			}
		}
		if details {
			return editDetails(ctx, tx, id, p.ModelDetails, p.Reset)
		}
		return nil
	})
}

// DisableNonZDR disables every enabled non-ZDR model (used when ZDR-only is
// switched on), except on servers the admin added.
func (s *Store) DisableNonZDR(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE models SET enabled = 0, flag = 'not_zdr' WHERE enabled = 1 AND zdr = 0
		AND provider NOT IN (SELECT id FROM custom_providers)`)
	return err
}
