package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// CustomProvider is an OpenAI-compatible server the admin added.
type CustomProvider struct {
	ID      string
	Kind    string // what kind of server; see provider/custom
	Name    string
	BaseURL string
	// The API key, sealed by the caller; empty when the server needs none.
	KeyEnc       []byte
	Last4        string
	KeyUpdatedAt int64
}

// ErrNameTaken means another provider already has that name.
var ErrNameTaken = errors.New("another provider already has that name")

// ProviderKeyChange is what to do with a custom provider's key when saving it.
// The zero value keeps the key as it is.
type ProviderKeyChange struct {
	Remove bool
	Enc    []byte // a new key, if set
	Last4  string
}

// The key comes from the same query as the URL, so a key is never paired with
// a URL it wasn't saved for.
const customProviderQuery = `SELECT c.id, c.kind, c.name, c.base_url, p.api_key_enc, COALESCE(p.api_key_last4, ''), COALESCE(p.updated_at, 0)
	FROM custom_providers c LEFT JOIN providers p ON p.id = c.id WHERE c.deleted_at IS NULL`

func scanCustomProvider(row interface{ Scan(...any) error }) (*CustomProvider, error) {
	var p CustomProvider
	err := row.Scan(&p.ID, &p.Kind, &p.Name, &p.BaseURL, &p.KeyEnc, &p.Last4, &p.KeyUpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

// ListCustomProviders returns them in the order they were added.
func (s *Store) ListCustomProviders(ctx context.Context) ([]*CustomProvider, error) {
	rows, err := s.DB.QueryContext(ctx, customProviderQuery+` ORDER BY c.created_at, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*CustomProvider
	for rows.Next() {
		p, err := scanCustomProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetCustomProvider(ctx context.Context, id string) (*CustomProvider, error) {
	return scanCustomProvider(s.DB.QueryRowContext(ctx, customProviderQuery+` AND c.id = ?`, id))
}

// CustomProviderNames maps ID → name, including removed providers.
func (s *Store) CustomProviderNames(ctx context.Context) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name FROM custom_providers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

func (s *Store) CreateCustomProvider(ctx context.Context, kind, name, baseURL string, key ProviderKeyChange) (string, error) {
	id := "custom-" + NewID()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO custom_providers (id, kind, name, base_url, created_at) VALUES (?, ?, ?, ?, ?)`,
			id, kind, name, baseURL, now()); err != nil {
			return nameTaken(err)
		}
		return changeProviderKey(ctx, tx, id, key)
	})
	return id, err
}

// UpdateCustomProvider saves a provider that was read with base URL oldURL. If
// the URL has changed since, it returns ErrNotFound: the caller's check of
// where the key may go no longer holds.
func (s *Store) UpdateCustomProvider(ctx context.Context, id, oldURL, name, baseURL string, key ProviderKeyChange) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE custom_providers SET name = ?, base_url = ? WHERE id = ? AND base_url = ? AND deleted_at IS NULL`,
			name, baseURL, id, oldURL)
		if err := affected(res, err); err != nil {
			return nameTaken(err)
		}
		return changeProviderKey(ctx, tx, id, key)
	})
}

func nameTaken(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrNameTaken
	}
	return err
}

func changeProviderKey(ctx context.Context, tx *sql.Tx, id string, key ProviderKeyChange) error {
	if key.Remove {
		_, err := tx.ExecContext(ctx, `DELETE FROM providers WHERE id = ?`, id)
		return err
	}
	if len(key.Enc) == 0 {
		return nil
	}
	return setProviderKey(ctx, tx, id, key.Enc, key.Last4)
}

// DeleteCustomProvider removes a provider, its key and its models. Chats and
// usage stay; chats that used one of its models go back to the default model.
func (s *Store) DeleteCustomProvider(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE custom_providers SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL`, now(), id)
		if err := affected(res, err); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM providers WHERE id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM models WHERE provider = ?`, id); err != nil {
			return err
		}
		return forgetMissingModels(ctx, tx)
	})
}

// forgetMissingModels resets the default, title and Live Wire models if they
// were deleted.
func forgetMissingModels(ctx context.Context, tx *sql.Tx) error {
	for _, key := range []string{"$.default_model_id", "$.title_model_id", "$.live_model_id"} {
		if _, err := tx.ExecContext(ctx, `UPDATE settings SET value = json_set(value, ?, 0) WHERE key = 'system'
			AND COALESCE(json_extract(value, ?), 0) NOT IN (SELECT 0 UNION ALL SELECT id FROM models)`, key, key); err != nil {
			return err
		}
	}
	return nil
}

func customProviderExists(ctx context.Context, tx *sql.Tx, id string) error {
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM custom_providers WHERE id = ? AND deleted_at IS NULL`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// SyncCustomModels records which models a custom provider's server lists now.
// What it says about them is filled in, except details the admin set. Enabled
// models that disappeared are disabled and flagged, except ones the admin added
// by name. The flag goes when they're back, but turning them on is up to the
// admin.
func (s *Store) SyncCustomModels(ctx context.Context, provider string, list []DetectedModel) (SyncResult, error) {
	res := SyncResult{Total: len(list), AutoDisabled: []string{}}
	t := now()
	err := s.tx(ctx, func(tx *sql.Tx) error {
		// It may have been removed while its server was being asked.
		if err := customProviderExists(ctx, tx, provider); err != nil {
			return err
		}
		var before, after int
		count := `SELECT COUNT(*) FROM models WHERE provider = ?`
		if err := tx.QueryRowContext(ctx, count, provider).Scan(&before); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE models SET available = manual WHERE provider = ?`, provider); err != nil {
			return err
		}
		for _, m := range list {
			var id int64
			if err := tx.QueryRowContext(ctx, `INSERT INTO models (provider, name, description, synced_at) VALUES (?, ?, ?, ?)
				ON CONFLICT(provider, name) DO UPDATE SET available = 1, flag = '', description = excluded.description, synced_at = excluded.synced_at
				RETURNING id`, provider, m.Name, truncateRunes(m.Description, 500), t).Scan(&id); err != nil {
				return err
			}
			if err := mergeDetected(ctx, tx, id, m.DetectedDetails); err != nil {
				return err
			}
		}
		if err := tx.QueryRowContext(ctx, count, provider).Scan(&after); err != nil {
			return err
		}
		res.Added = after - before
		rows, err := tx.QueryContext(ctx, `UPDATE models SET enabled = 0, flag = 'unavailable'
			WHERE provider = ? AND enabled = 1 AND available = 0 RETURNING name`, provider)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return err
			}
			res.AutoDisabled = append(res.AutoDisabled, name)
		}
		return rows.Err()
	})
	return res, err
}

// AddModel adds a model to a custom provider by name, for servers that don't
// list theirs, and returns its ID. If it's there already, it's kept as it is.
func (s *Store) AddModel(ctx context.Context, provider, name string) (int64, error) {
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := customProviderExists(ctx, tx, provider); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `INSERT INTO models (provider, name, manual, synced_at) VALUES (?, ?, 1, ?)
			ON CONFLICT(provider, name) DO UPDATE SET manual = 1, available = 1, flag = '' RETURNING id`, provider, name, now()).Scan(&id)
	})
	return id, err
}

// DeleteModel removes a model that was added by name.
func (s *Store) DeleteModel(ctx context.Context, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM models WHERE id = ? AND manual = 1`, id)
		if err := affected(res, err); err != nil {
			return err
		}
		return forgetMissingModels(ctx, tx)
	})
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
