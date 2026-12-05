package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

type UserSettings struct {
	Theme          string `json:"theme"` // system | light | dark
	DefaultModelID int64  `json:"default_model_id"`
	SystemPrompt   string `json:"system_prompt"`
	WebSearch      bool   `json:"web_search"` // composer toggle default
}

type User struct {
	ID                 int64        `json:"id"`
	Username           string       `json:"username"`
	DisplayName        string       `json:"display_name"`
	PasswordHash       string       `json:"-"`
	Role               string       `json:"role"`
	MustChangePassword bool         `json:"must_change_password"`
	Disabled           bool         `json:"disabled"`
	Settings           UserSettings `json:"settings"`
	CreatedAt          int64        `json:"created_at"`
}

func (u *User) IsAdmin() bool { return u.Role == "admin" }

var ErrUsernameTaken = errors.New("username already taken")

const userCols = `id, username, display_name, password_hash, role, must_change_password, disabled, settings, created_at`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	var settings string
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role,
		&u.MustChangePassword, &u.Disabled, &settings, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(settings), &u.Settings)
	if u.Settings.Theme == "" {
		u.Settings.Theme = "system"
	}
	return &u, nil
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(ctx context.Context, username, displayName, passwordHash, role string, mustChange bool) (*User, error) {
	t := now()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO users (username, display_name, password_hash, role, must_change_password, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, username, displayName, passwordHash, role, boolInt(mustChange), t, t)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrUsernameTaken
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetUser(ctx, id)
}

func (s *Store) GetUser(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ?`, username))
}

func (s *Store) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY role, username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

type UserPatch struct {
	DisplayName *string
	Role        *string
	Disabled    *bool
}

func (s *Store) UpdateUser(ctx context.Context, id int64, p UserPatch) error {
	sets, args := []string{"updated_at = ?"}, []any{now()}
	if p.DisplayName != nil {
		sets, args = append(sets, "display_name = ?"), append(args, *p.DisplayName)
	}
	if p.Role != nil {
		sets, args = append(sets, "role = ?"), append(args, *p.Role)
	}
	if p.Disabled != nil {
		sets, args = append(sets, "disabled = ?"), append(args, boolInt(*p.Disabled))
	}
	args = append(args, id)
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	return affected(res, err)
}

func (s *Store) SetPassword(ctx context.Context, id int64, hash string, mustChange bool) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = ?, updated_at = ? WHERE id = ?`,
		hash, boolInt(mustChange), now(), id)
	return affected(res, err)
}

func (s *Store) SetUserSettings(ctx context.Context, id int64, st UserSettings) error {
	b, _ := json.Marshal(st)
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET settings = ?, updated_at = ? WHERE id = ?`, string(b), now(), id)
	return affected(res, err)
}

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&n)
	return n, err
}

// DeleteUser removes the user, their chats and their upload rows. The caller
// removes the user's upload directory.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- sessions ---

type Session struct {
	UserID    int64
	ExpiresAt int64
	LastSeen  int64
}

func (s *Store) CreateSession(ctx context.Context, tokenHash []byte, userID int64, expiresAt int64, userAgent string) error {
	t := now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at, user_agent)
		VALUES (?, ?, ?, ?, ?, ?)`, tokenHash, userID, t, t, expiresAt, userAgent)
	return err
}

func (s *Store) GetSession(ctx context.Context, tokenHash []byte) (*Session, error) {
	var ss Session
	err := s.DB.QueryRowContext(ctx, `SELECT user_id, expires_at, last_seen_at FROM sessions WHERE token_hash = ?`, tokenHash).
		Scan(&ss.UserID, &ss.ExpiresAt, &ss.LastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &ss, err
}

func (s *Store) TouchSession(ctx context.Context, tokenHash []byte, expiresAt int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ?, expires_at = ? WHERE token_hash = ?`, now(), expiresAt, tokenHash)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteUserSessions logs a user out everywhere, optionally keeping one session.
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, keep []byte) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash IS NOT ?`, userID, keep)
	return err
}

func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now())
	return err
}
