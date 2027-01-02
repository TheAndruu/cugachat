package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// --- attachments ---

type Attachment struct {
	ID            string `json:"id"`
	UserID        int64  `json:"-"`
	MessageID     string `json:"-"`
	Kind          string `json:"kind"`
	Filename      string `json:"filename"`
	Mime          string `json:"mime"`
	Size          int64  `json:"size"`
	Path          string `json:"-"`
	ExtractedText string `json:"-"`
	CreatedAt     int64  `json:"created_at"`
	// Tokens is a rough estimate of what the attachment adds to a request
	// (≈4 characters per token for text, a flat 1000 for an image).
	Tokens int `json:"tokens"`
}

func (a *Attachment) estimateTokens() int {
	if a.Kind == "image" {
		return 1000
	}
	return (len(a.ExtractedText)+len(a.Filename))/4 + 8
}

const attCols = `id, user_id, COALESCE(message_id, ''), kind, filename, mime, size, path, extracted_text, created_at`

func scanAtt(row interface{ Scan(...any) error }) (*Attachment, error) {
	var a Attachment
	err := row.Scan(&a.ID, &a.UserID, &a.MessageID, &a.Kind, &a.Filename, &a.Mime, &a.Size, &a.Path, &a.ExtractedText, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	a.Tokens = a.estimateTokens()
	return &a, err
}

func (s *Store) CreateAttachment(ctx context.Context, a *Attachment) error {
	a.CreatedAt = now()
	a.Tokens = a.estimateTokens()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO attachments (id, user_id, kind, filename, mime, size, path, extracted_text, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, a.ID, a.UserID, a.Kind, a.Filename, a.Mime, a.Size, a.Path, a.ExtractedText, a.CreatedAt)
	return err
}

func (s *Store) GetAttachment(ctx context.Context, userID int64, id string) (*Attachment, error) {
	return scanAtt(s.DB.QueryRowContext(ctx, `SELECT `+attCols+` FROM attachments WHERE id = ? AND user_id = ?`, id, userID))
}

func (s *Store) attachmentsForConversation(ctx context.Context, convID string) ([]*Attachment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+attCols+` FROM attachments
		WHERE message_id IN (SELECT id FROM messages WHERE conversation_id = ?) ORDER BY created_at`, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Attachment
	for rows.Next() {
		a, err := scanAtt(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DeleteUnsentAttachment removes a draft upload the user removed from the composer.
func (s *Store) DeleteUnsentAttachment(ctx context.Context, userID int64, id string) (*Attachment, error) {
	a, err := scanAtt(s.DB.QueryRowContext(ctx, `SELECT `+attCols+` FROM attachments WHERE id = ? AND user_id = ? AND message_id IS NULL`, id, userID))
	if err != nil {
		return nil, err
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, id)
	return a, err
}

// --- purge ---

// TrashRetention is how long trashed conversations are kept before hard deletion.
const TrashRetention = 30 * 24 * time.Hour

// DeleteConversationsPermanently hard-deletes conversations (and their
// messages, FTS rows and attachment files). If userID is non-zero only that
// user's conversations are touched.
func (s *Store) DeleteConversationsPermanently(ctx context.Context, uploadsDir string, userID int64, ids []string) (int, error) {
	n := 0
	for _, id := range ids {
		cond, args := "c.id = ?", []any{id}
		if userID != 0 {
			cond, args = cond+" AND c.user_id = ?", append(args, userID)
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT a.path FROM attachments a JOIN messages m ON m.id = a.message_id
			JOIN conversations c ON c.id = m.conversation_id WHERE `+cond, args...)
		if err != nil {
			return n, err
		}
		var paths []string
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return n, err
			}
			paths = append(paths, p)
		}
		rows.Close()
		q := `DELETE FROM conversations WHERE id = ?`
		if userID != 0 {
			q += ` AND user_id = ?`
		}
		res, err := s.DB.ExecContext(ctx, q, args...)
		if err != nil {
			return n, err
		}
		if c, _ := res.RowsAffected(); c > 0 {
			n++
			for _, p := range paths {
				// Forked chats share upload files with the original, so only
				// remove a file once no attachment row points at it.
				var refs int
				if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments WHERE path = ?`, p).Scan(&refs); err != nil || refs > 0 {
					continue
				}
				removeUpload(uploadsDir, p)
			}
		}
	}
	return n, nil
}

func removeUpload(uploadsDir, rel string) {
	if rel == "" || strings.Contains(rel, "..") {
		return
	}
	_ = os.Remove(filepath.Join(uploadsDir, rel))
}

// TrashedIDs lists a user's trashed conversation ids (for "empty trash").
func (s *Store) TrashedIDs(ctx context.Context, userID int64) ([]string, error) {
	return column[string](ctx, s.DB, `SELECT id FROM conversations WHERE user_id = ? AND deleted_at IS NOT NULL`, userID)
}

// column returns the values of a query with a single column.
func column[T any](ctx context.Context, db *sql.DB, q string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		var v T
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Purge hard-deletes conversations trashed longer than TrashRetention and
// draft uploads that were never sent within a day.
func (s *Store) Purge(ctx context.Context, uploadsDir string) (conversations, drafts int, err error) {
	cutoff := time.Now().Add(-TrashRetention).UnixMilli()
	ids, err := column[string](ctx, s.DB, `SELECT id FROM conversations WHERE deleted_at IS NOT NULL AND deleted_at < ?`, cutoff)
	if err != nil {
		return 0, 0, err
	}
	if conversations, err = s.DeleteConversationsPermanently(ctx, uploadsDir, 0, ids); err != nil {
		return
	}
	draftCutoff := time.Now().Add(-24 * time.Hour).UnixMilli()
	rows, err := s.DB.QueryContext(ctx, `SELECT id, path FROM attachments WHERE message_id IS NULL AND created_at < ?`, draftCutoff)
	if err != nil {
		return
	}
	type d struct{ id, path string }
	var ds []d
	for rows.Next() {
		var x d
		if err = rows.Scan(&x.id, &x.path); err != nil {
			rows.Close()
			return
		}
		ds = append(ds, x)
	}
	rows.Close()
	for _, x := range ds {
		if _, err = s.DB.ExecContext(ctx, `DELETE FROM attachments WHERE id = ?`, x.id); err != nil {
			return
		}
		removeUpload(uploadsDir, x.path)
		drafts++
	}
	return
}

// --- backups ---

type BackupFile struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"created_at"`
}

// Backup writes a consistent snapshot with VACUUM INTO, then keeps one
// backup per calendar day (that day's newest) for the `keep` most recent
// days, so a burst of backups (e.g. restarts) can't push out older days.
func (s *Store) Backup(ctx context.Context, dir string, keep int) (string, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	name := fmt.Sprintf("cugachat-%s.db", time.Now().UTC().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	if _, err := s.DB.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return "", err
	}
	return name, pruneBackups(dir, keep)
}

func pruneBackups(dir string, keep int) error {
	files, err := ListBackups(dir) // newest first
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, f := range files {
		day := time.UnixMilli(f.CreatedAt).In(time.Local).Format("2006-01-02")
		if seen[day] || len(seen) >= keep {
			_ = os.Remove(filepath.Join(dir, f.Name))
			continue
		}
		seen[day] = true
	}
	return nil
}

// ListBackups returns backups newest first.
func ListBackups(dir string) ([]BackupFile, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []BackupFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []BackupFile{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "cugachat-") || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		// The name holds the UTC time it was written, which survives copying
		// the folder elsewhere; fall back to the file's modification time.
		created := info.ModTime()
		if t, err := time.Parse("20060102-150405", strings.TrimSuffix(strings.TrimPrefix(e.Name(), "cugachat-"), ".db")); err == nil {
			created = t
		}
		out = append(out, BackupFile{Name: e.Name(), Size: info.Size(), CreatedAt: created.UnixMilli()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// --- export ---

type ExportConversation struct {
	*Conversation
	Folder   string     `json:"folder,omitempty"`
	Messages []*Message `json:"messages"`
}

// ExportUser returns all of a user's conversations (including trashed) with full message trees.
func (s *Store) ExportUser(ctx context.Context, userID int64) ([]ExportConversation, error) {
	folders, err := s.ListFolders(ctx, userID)
	if err != nil {
		return nil, err
	}
	fname := map[int64]string{}
	for _, f := range folders {
		fname[f.ID] = f.Name
	}
	var convs []*Conversation
	for _, trashed := range []bool{false, true} {
		cs, err := s.ListConversations(ctx, userID, trashed)
		if err != nil {
			return nil, err
		}
		convs = append(convs, cs...)
	}
	out := make([]ExportConversation, 0, len(convs))
	for _, c := range convs {
		msgs, err := s.ListMessages(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		ec := ExportConversation{Conversation: c, Messages: msgs}
		if c.FolderID != nil {
			ec.Folder = fname[*c.FolderID]
		}
		out = append(out, ec)
	}
	return out, nil
}
