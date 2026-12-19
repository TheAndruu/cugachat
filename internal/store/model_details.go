package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

// ModelDetails are what a custom provider's model can do and costs. The admin
// fills them in, or the server's own API says. nil means unknown or unchanged.
type ModelDetails struct {
	ContextLength           *int     `json:"context_length,omitempty"`
	SupportsTools           *bool    `json:"supports_tools,omitempty"`
	SupportsVision          *bool    `json:"supports_vision,omitempty"`
	Reasoning               *string  `json:"reasoning,omitempty"`
	InputCentsPerMTok       *float64 `json:"input_cents_per_mtok,omitempty"`
	OutputCentsPerMTok      *float64 `json:"output_cents_per_mtok,omitempty"`
	CachedInputCentsPerMTok *float64 `json:"cached_input_cents_per_mtok,omitempty"`
}

// DetectedDetails are what the server said.
type DetectedDetails struct {
	ModelDetails
	// MaxContextLength is the most the model supports. The server may run it
	// with less; ContextLength is only set when that's known.
	MaxContextLength int `json:"max_context_length,omitempty"`
}

// DetectedModel is a model a custom provider's server lists.
type DetectedModel struct {
	Name        string
	Description string
	DetectedDetails
}

// assumedContext is what chats assume when a model's context isn't known.
const assumedContext = 32_000

// detailColumns are the columns ModelDetails covers, and what "not set" is.
var detailColumns = map[string]any{
	"context_length": 0, "supports_tools": 0, "supports_vision": 0, "reasoning": "",
	"input_cents_per_mtok": 0, "output_cents_per_mtok": 0, "cached_input_cents_per_mtok": 0,
}

// IsModelDetail reports whether name is one of ModelDetails' columns.
func IsModelDetail(name string) bool {
	_, ok := detailColumns[name]
	return ok
}

// values maps column → value for the details that are set.
func (d ModelDetails) values() map[string]any {
	out := map[string]any{}
	if d.ContextLength != nil {
		out["context_length"] = *d.ContextLength
	}
	if d.SupportsTools != nil {
		out["supports_tools"] = boolInt(*d.SupportsTools)
	}
	if d.SupportsVision != nil {
		out["supports_vision"] = boolInt(*d.SupportsVision)
	}
	if d.Reasoning != nil {
		out["reasoning"] = *d.Reasoning
	}
	if d.InputCentsPerMTok != nil {
		out["input_cents_per_mtok"] = *d.InputCentsPerMTok
	}
	if d.OutputCentsPerMTok != nil {
		out["output_cents_per_mtok"] = *d.OutputCentsPerMTok
	}
	if d.CachedInputCentsPerMTok != nil {
		out["cached_input_cents_per_mtok"] = *d.CachedInputCentsPerMTok
	}
	return out
}

func loadDetails(ctx context.Context, tx *sql.Tx, id int64) (detected DetectedDetails, edited []string, err error) {
	var d, e string
	err = tx.QueryRowContext(ctx, `SELECT detected, edited FROM models WHERE id = ?`, id).Scan(&d, &e)
	if errors.Is(err, sql.ErrNoRows) {
		return detected, nil, ErrNotFound
	}
	if err != nil {
		return detected, nil, err
	}
	if err = json.Unmarshal([]byte(d), &detected); err == nil {
		err = json.Unmarshal([]byte(e), &edited)
	}
	return detected, edited, err
}

// setColumns updates the given columns of a model and leaves the others as
// they are: a missing one is passed as NULL.
func setColumns(ctx context.Context, tx *sql.Tx, id int64, cols map[string]any) error {
	_, err := tx.ExecContext(ctx, `UPDATE models SET
			context_length = COALESCE(?, context_length),
			supports_tools = COALESCE(?, supports_tools),
			supports_vision = COALESCE(?, supports_vision),
			reasoning = COALESCE(?, reasoning),
			input_cents_per_mtok = COALESCE(?, input_cents_per_mtok),
			output_cents_per_mtok = COALESCE(?, output_cents_per_mtok),
			cached_input_cents_per_mtok = COALESCE(?, cached_input_cents_per_mtok),
			detected = COALESCE(?, detected),
			edited = COALESCE(?, edited)
		WHERE id = ?`,
		cols["context_length"], cols["supports_tools"], cols["supports_vision"], cols["reasoning"],
		cols["input_cents_per_mtok"], cols["output_cents_per_mtok"], cols["cached_input_cents_per_mtok"],
		cols["detected"], cols["edited"], id)
	return err
}

// editDetails saves what the admin set, and returns the reset ones to what
// the server said. A context window of 0 means the admin doesn't know it, so
// that's a reset too.
func editDetails(ctx context.Context, tx *sql.Tx, id int64, d ModelDetails, reset []string) error {
	detected, edited, err := loadDetails(ctx, tx, id)
	if err != nil {
		return err
	}
	if d.ContextLength != nil && *d.ContextLength == 0 {
		d.ContextLength = nil
		reset = append(slices.Clone(reset), "context_length")
	}
	cols := map[string]any{}
	said := detected.values()
	for _, name := range reset {
		if !IsModelDetail(name) {
			continue
		}
		cols[name] = detailColumns[name]
		if v, ok := said[name]; ok {
			cols[name] = v
		}
		edited = slices.DeleteFunc(edited, func(e string) bool { return e == name })
	}
	for name, v := range d.values() {
		cols[name] = v
		if !slices.Contains(edited, name) {
			edited = append(edited, name)
		}
	}
	slices.Sort(edited)
	b, _ := json.Marshal(append([]string{}, edited...))
	cols["edited"] = string(b)
	return setColumns(ctx, tx, id, cols)
}

// mergeDetected records what the server says now. What it doesn't say this
// time (e.g. the context of a model that isn't loaded) stays as last known,
// and what the admin set stays.
func mergeDetected(ctx context.Context, tx *sql.Tx, id int64, d DetectedDetails) error {
	detected, edited, err := loadDetails(ctx, tx, id)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(d) // only what's set
	if err := json.Unmarshal(b, &detected); err != nil {
		return err
	}
	// The model can't hold as much as chats would assume.
	if most := detected.MaxContextLength; detected.ContextLength == nil && most > 0 && most < assumedContext {
		detected.ContextLength = &most
	}
	cols := detected.values()
	for _, name := range edited {
		delete(cols, name)
	}
	b, _ = json.Marshal(detected)
	cols["detected"] = string(b)
	return setColumns(ctx, tx, id, cols)
}

// SetDetectedContext records the context a server is running a model with.
func (s *Store) SetDetectedContext(ctx context.Context, id int64, n int) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		return mergeDetected(ctx, tx, id, DetectedDetails{ModelDetails: ModelDetails{ContextLength: &n}})
	})
}
