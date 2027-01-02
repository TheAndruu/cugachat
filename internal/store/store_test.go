package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustUser(t *testing.T, s *Store, name string) *User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), name, "", "x", "user", false)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func finish(t *testing.T, s *Store, id, content string) {
	t.Helper()
	if err := s.FinishAssistant(context.Background(), id, content, "", nil, "done", ""); err != nil {
		t.Fatal(err)
	}
}

func TestUsernameUniqueCaseInsensitive(t *testing.T) {
	s := newTestStore(t)
	mustUser(t, s, "Alice")
	if _, err := s.CreateUser(context.Background(), "alice", "", "x", "user", false); err != ErrUsernameTaken {
		t.Fatalf("want ErrUsernameTaken, got %v", err)
	}
}

func TestBranchingTree(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	u := mustUser(t, s, "a")
	c, err := s.CreateConversation(ctx, u.ID, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	u1, a1, err := s.CreateTurn(ctx, NewTurn{ConversationID: c.ID, UserID: u.ID, Content: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, a1.ID, "hi")
	_, a2, err := s.CreateTurn(ctx, NewTurn{ConversationID: c.ID, UserID: u.ID, ParentID: &a1.ID, Content: "more"})
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, a2.ID, "sure")

	// Regenerate the first reply: a sibling of a1.
	time.Sleep(2 * time.Millisecond)
	a1b, err := s.CreateRegeneration(ctx, c.ID, u1.ID, "deepinfra", "m", false)
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, a1b.ID, "hello again")

	all, _ := s.ListMessages(ctx, c.ID)
	path := PathTo(all, a1b.ID)
	if len(path) != 2 || path[0].ID != u1.ID || path[1].ID != a1b.ID {
		t.Fatalf("unexpected path %+v", path)
	}
	// Switching back to a1 follows its latest descendant.
	if leaf := DeepestLeaf(all, a1.ID); leaf != a2.ID {
		t.Fatalf("DeepestLeaf = %s, want %s", leaf, a2.ID)
	}
	if err := s.SetCurrentLeaf(ctx, u.ID, c.ID, a2.ID); err != nil {
		t.Fatal(err)
	}
	// Replying to a user message (not an assistant) is rejected.
	if _, _, err := s.CreateTurn(ctx, NewTurn{ConversationID: c.ID, UserID: u.ID, ParentID: &u1.ID, Content: "x"}); err != ErrNotFound {
		t.Fatalf("want ErrNotFound for user-message parent, got %v", err)
	}
}

func TestForkSharesAttachmentFile(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	u := mustUser(t, s, "a")
	uploads := t.TempDir()
	c, err := s.CreateConversation(ctx, u.ID, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	userMsg, asst, err := s.CreateTurn(ctx, NewTurn{ConversationID: c.ID, UserID: u.ID, Content: "see file"})
	if err != nil {
		t.Fatal(err)
	}
	finish(t, s, asst.ID, "read it")
	if err := os.MkdirAll(filepath.Join(uploads, "1"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uploads, "1", "f.txt"), []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAttachment(ctx, &Attachment{ID: "att1", UserID: u.ID, Kind: "file", Filename: "f.txt", Mime: "text/plain", Path: "1/f.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE attachments SET message_id = ? WHERE id = 'att1'`, userMsg.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ForkConversation(ctx, u.ID, c.ID, "missing-message"); err != ErrNotFound {
		t.Fatalf("fork missing message: want ErrNotFound, got %v", err)
	}
	fork, err := s.ForkConversation(ctx, u.ID, c.ID, asst.ID)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := s.ListMessages(ctx, fork.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || len(msgs[0].Attachments) != 1 || msgs[0].Attachments[0].ID == "att1" {
		t.Fatalf("forked attachments: %+v", msgs)
	}
	// Deleting the original leaves the shared file for the fork.
	if _, err := s.DeleteConversationsPermanently(ctx, uploads, u.ID, []string{c.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(uploads, "1", "f.txt")); err != nil {
		t.Fatalf("shared file removed with original: %v", err)
	}
	// Deleting the source also clears the fork's provenance link.
	forked, err := s.GetConversation(ctx, u.ID, fork.ID)
	if err != nil || forked.ForkedFromID != nil || forked.ForkedFromMessageID != nil {
		t.Fatalf("fork provenance after deleting source: %+v, %v", forked, err)
	}
	if _, err := s.DeleteConversationsPermanently(ctx, uploads, u.ID, []string{fork.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(uploads, "1", "f.txt")); !os.IsNotExist(err) {
		t.Fatal("attachment file should be deleted with the last reference")
	}
}

func TestSearchScopedToUser(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	alice, bob := mustUser(t, s, "alice"), mustUser(t, s, "bob")
	for _, u := range []*User{alice, bob} {
		c, _ := s.CreateConversation(ctx, u.ID, nil, nil, "")
		_, a, err := s.CreateTurn(ctx, NewTurn{ConversationID: c.ID, UserID: u.ID, Content: "tell me about pelicans " + u.Username})
		if err != nil {
			t.Fatal(err)
		}
		finish(t, s, a.ID, "Pelicans are large water birds.")
	}
	hits, err := s.Search(ctx, alice.ID, "pelican", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("want 1 hit for alice, got %d", len(hits))
	}
	// FTS syntax characters must not cause errors.
	if _, err := s.Search(ctx, alice.ID, `"unbalanced AND (* NEAR`, 10); err != nil {
		t.Fatalf("search with punctuation: %v", err)
	}
	// Trashed conversations are excluded.
	cs, _ := s.ListConversations(ctx, alice.ID, false)
	if err := s.TrashConversation(ctx, alice.ID, cs[0].ID); err != nil {
		t.Fatal(err)
	}
	if hits, _ := s.Search(ctx, alice.ID, "pelican", 10); len(hits) != 0 {
		t.Fatalf("trashed conversation still searchable")
	}
	// Bob can't trash Alice's conversation.
	if err := s.RestoreConversation(ctx, bob.ID, cs[0].ID); err != ErrNotFound {
		t.Fatalf("cross-user restore: want ErrNotFound, got %v", err)
	}
}

func TestPurgeOldTrash(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	u := mustUser(t, s, "a")
	uploads := t.TempDir()
	old, _ := s.CreateConversation(ctx, u.ID, nil, nil, "")
	recent, _ := s.CreateConversation(ctx, u.ID, nil, nil, "")
	userMsg, _, err := s.CreateTurn(ctx, NewTurn{ConversationID: old.ID, UserID: u.ID, Content: "x"})
	if err != nil {
		t.Fatal(err)
	}
	// An attachment file on the old conversation must be removed from disk.
	if err := os.MkdirAll(filepath.Join(uploads, "1"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uploads, "1", "f.txt"), []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAttachment(ctx, &Attachment{ID: "att1", UserID: u.ID, Kind: "file", Filename: "f.txt", Mime: "text/plain", Path: "1/f.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE attachments SET message_id = ? WHERE id = 'att1'`, userMsg.ID); err != nil {
		t.Fatal(err)
	}
	s.TrashConversation(ctx, u.ID, old.ID)
	s.TrashConversation(ctx, u.ID, recent.ID)
	longAgo := time.Now().Add(-TrashRetention - time.Hour).UnixMilli()
	if _, err := s.DB.Exec(`UPDATE conversations SET deleted_at = ? WHERE id = ?`, longAgo, old.ID); err != nil {
		t.Fatal(err)
	}
	n, _, err := s.Purge(ctx, uploads)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("purged %d, want 1", n)
	}
	if _, err := s.GetConversation(ctx, u.ID, old.ID); err != ErrNotFound {
		t.Fatal("old conversation should be gone")
	}
	if _, err := s.GetConversation(ctx, u.ID, recent.ID); err != nil {
		t.Fatal("recent trash should survive")
	}
	if _, err := os.Stat(filepath.Join(uploads, "1", "f.txt")); !os.IsNotExist(err) {
		t.Fatal("attachment file should be deleted")
	}
}

func TestSyncModelsAutoDisablesLostZDR(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	list := []SyncedModel{{Name: "a/zdr", ZDR: true, SupportsTools: true}, {Name: "b/partner", ZDR: false}}
	res, err := s.SyncModels(ctx, "deepinfra", list, true)
	if err != nil || res.Added != 2 {
		t.Fatalf("sync: %+v %v", res, err)
	}
	models, _ := s.ListModels(ctx)
	var zdrID int64
	for _, m := range models {
		if m.Name == "a/zdr" {
			zdrID = m.ID
			if !m.SupportsTools {
				t.Fatal("tools flag from tags not applied on insert")
			}
		}
	}
	on := true
	if err := s.UpdateModel(ctx, zdrID, ModelPatch{Enabled: &on}); err != nil {
		t.Fatal(err)
	}
	// The provider stops covering the model with ZDR.
	list[0].ZDR = false
	res, err = s.SyncModels(ctx, "deepinfra", list, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || len(res.AutoDisabled) != 1 {
		t.Fatalf("unexpected result %+v", res)
	}
	m, _ := s.GetModel(ctx, zdrID)
	if m.Enabled || m.Flag != "lost_zdr" || m.Usable(true) {
		t.Fatalf("model should be disabled and flagged: %+v", m)
	}
	// A model that disappears is disabled too.
	list[0].ZDR = true
	s.SyncModels(ctx, "deepinfra", list, true)
	s.UpdateModel(ctx, zdrID, ModelPatch{Enabled: &on})
	res, _ = s.SyncModels(ctx, "deepinfra", list[1:], true)
	if m, _ := s.GetModel(ctx, zdrID); m.Enabled || m.Flag != "unavailable" {
		t.Fatalf("vanished model should be disabled: %+v", m)
	}
}

func TestBackupKeepsOnePerDay(t *testing.T) {
	s := newTestStore(t)
	dir := t.TempDir()
	// Older backups: two on Dec 1, one on Dec 2, three on Dec 3 (times
	// in UTC, chosen to fall on the same local day in US time zones too).
	for _, n := range []string{"20261201-150000", "20261201-160000", "20261202-150000",
		"20261203-150000", "20261203-160000", "20261203-170000"} {
		if err := os.WriteFile(filepath.Join(dir, "cugachat-"+n+".db"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A new backup today, keeping 3 days: today, Dec 3's newest, Dec 2.
	name, err := s.Backup(context.Background(), dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := ListBackups(dir)
	var got []string
	for _, f := range files {
		got = append(got, f.Name)
	}
	want := []string{name, "cugachat-20261203-170000.db", "cugachat-20261202-150000.db"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("kept %v, want %v", got, want)
	}
	// A second backup the same day replaces the first rather than pushing
	// out an older day.
	time.Sleep(1100 * time.Millisecond) // names have second resolution
	name2, err := s.Backup(context.Background(), dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	files, _ = ListBackups(dir)
	if len(files) != 3 || files[0].Name != name2 || files[2].Name != "cugachat-20261202-150000.db" {
		t.Fatalf("after second backup today: %+v", files)
	}
}

// Messages and usage from before custom providers were all DeepInfra's.
func TestProviderBackfill(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	u := mustUser(t, s, "old")
	// Back to the schema before migration 006, with a row in it.
	for _, q := range []string{
		`DROP TABLE custom_providers`,
		`ALTER TABLE models DROP COLUMN manual`,
		`ALTER TABLE messages DROP COLUMN provider`,
		`ALTER TABLE usage DROP COLUMN provider`,
		`DELETE FROM schema_migrations WHERE version = '006_custom_providers'`,
		`INSERT INTO conversations (id, user_id, created_at, updated_at) VALUES ('c', 1, 1, 1)`,
		`INSERT INTO messages (id, conversation_id, role, model_name, created_at) VALUES ('q', 'c', 'user', '', 1), ('a', 'c', 'assistant', 'm', 2)`,
		`INSERT INTO usage (user_id, model_name, kind, created_at) VALUES (1, 'm', 'chat', 5)`,
	} {
		if _, err := s.DB.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	s.Close()
	if s, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, err := s.GetMessage(ctx, "a")
	if err != nil || a.Provider != "deepinfra" {
		t.Fatalf("%+v %v", a, err)
	}
	if q, _ := s.GetMessage(ctx, "q"); q.Provider != "" {
		t.Fatalf("user message has provider %q", q.Provider)
	}
	rows, err := s.UsageBetween(ctx, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Provider != "deepinfra" || rows[0].UserID != u.ID {
		t.Fatalf("%+v %v", rows, err)
	}
}
