package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Rebuilding the usage table for Live Wire keeps every row and its links.
func TestLiveMigrationKeepsUsage(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	mustUser(t, s, "old")
	// Back to the schema before migration 008.
	for _, q := range []string{
		`DROP TABLE live_entry_links`, `DROP TABLE live_entries`, `DROP TABLE live_items`, `DROP TABLE live_seen`,
		`DROP TABLE live_subscriptions`, `DROP TABLE live_sources`, `DROP TABLE live_prefs`, `DROP TABLE live_runs`, `DROP TABLE usage`,
		`CREATE TABLE usage (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			message_id TEXT REFERENCES messages(id) ON DELETE SET NULL, model_name TEXT NOT NULL, kind TEXT NOT NULL CHECK (kind IN ('chat', 'title')),
			prompt_tokens INTEGER NOT NULL DEFAULT 0, completion_tokens INTEGER NOT NULL DEFAULT 0, cost_cents REAL NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL, provider TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX usage_created ON usage(created_at)`,
		`DELETE FROM schema_migrations WHERE version = '008_live_wire'`,
		`INSERT INTO conversations (id, user_id, created_at, updated_at) VALUES ('c', 1, 1, 1)`,
		`INSERT INTO messages (id, conversation_id, role, model_name, created_at) VALUES ('a', 'c', 'assistant', 'm', 2)`,
		`INSERT INTO usage VALUES (3, 1, 'a', 'm', 'chat', 10, 20, 1.5, 5, 'deepinfra'), (9, 1, NULL, 'm', 'title', 1, 2, 0.5, 6, 'deepinfra')`,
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
	rows, err := s.UsageBetween(ctx, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].PromptTokens != 11 || rows[0].CostCents != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
	var msg string
	if err := s.DB.QueryRowContext(ctx, `SELECT message_id FROM usage WHERE id = 3`).Scan(&msg); err != nil || msg != "a" {
		t.Errorf("message link: %q %v", msg, err)
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO usage (user_id, model_name, kind, created_at) VALUES (1, 'm', 'live', 7)`); err != nil {
		t.Errorf("live usage: %v", err)
	}
	if rows, _ := s.UsageBetween(ctx, 0, 10); len(rows) != 2 {
		t.Errorf("live usage isn't on its own line: %+v", rows)
	}
}

func liveTitles(list []*LiveSource) (out []string) {
	for _, l := range list {
		out = append(out, l.Title)
	}
	return out
}

func TestLiveSources(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	ann, bob := mustUser(t, s, "ann").ID, mustUser(t, s, "bob").ID
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(user int64, want ...string) []*LiveSource {
		t.Helper()
		list, err := s.LiveSourcesFor(ctx, user)
		if err != nil || !slices.Equal(liveTitles(list), want) {
			t.Fatalf("sources: %v %v, want %v", liveTitles(list), err, want)
		}
		return list
	}
	check(s.SuggestLiveSource(ctx, NewLiveSource{URL: "https://a.example/feed", SiteURL: "https://a.example", Title: "A"}))
	check(s.AddLiveSource(ctx, ann, NewLiveSource{URL: "https://p.example/feed", Title: "Private"}))

	private := want(ann, "A", "Private")[1]
	suggested := want(bob, "A")[0] // not what Ann added
	if suggested.Following {
		t.Error("suggestions are on by default")
	}
	if list, _ := s.SuggestedLiveSources(ctx); len(list) != 1 {
		t.Errorf("the admin sees %v", liveTitles(list))
	}
	// Bob can't get at Ann's source by guessing its ID.
	if err := s.FollowSuggestedLiveSource(ctx, bob, private.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("followed a private source: %v", err)
	}
	if err := s.UnfollowLiveSource(ctx, bob, private.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("unfollowed someone else's: %v", err)
	}
	if list, _ := s.FollowedLiveSources(ctx); !slices.Equal(liveTitles(list), []string{"Private"}) {
		t.Errorf("followed: %v", liveTitles(list))
	}

	// Taken off the list, it stays with those who follow it and no one else.
	check(s.FollowSuggestedLiveSource(ctx, bob, suggested.ID))
	check(s.UnsuggestLiveSource(ctx, suggested.ID))
	want(ann, "Private")
	want(bob, "A")
	// A source nobody has any more is deleted, also with its last account.
	check(s.UnfollowLiveSource(ctx, bob, suggested.ID))
	want(bob)
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, ann); err != nil {
		t.Fatal(err)
	}
	check(s.PruneLive(ctx, filepath.Join(t.TempDir(), "none")))
	var n int
	if s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM live_sources`).Scan(&n); n != 0 {
		t.Errorf("%d sources left", n)
	}
}

func TestLiveFeedAndPruning(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	dir := t.TempDir()
	ann, bob := mustUser(t, s, "ann").ID, mustUser(t, s, "bob").ID
	var list []*LiveEntry
	for i := range 5 {
		name := fmt.Sprintf("%d.jpg", i)
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(filepath.Join(dir, name), time.Time{}, time.Now().Add(-48*time.Hour))
		list = append(list, &LiveEntry{Title: name, Image: name, Links: []LiveLink{{"A", "a", "https://a"}, {"B", "b", "https://b"}}})
	}
	if err := s.SaveLiveEntries(ctx, ann, list, []string{"k1"}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListLiveEntries(ctx, ann, 0, 2)
	if err != nil || len(page) != 2 || page[0].Title != "4.jpg" || len(page[1].Links) != 2 || page[1].Links[1].Source != "B" {
		t.Fatalf("page 1: %+v %v", page, err)
	}
	if page, _ = s.ListLiveEntries(ctx, ann, page[1].ID, 10); len(page) != 3 || page[0].Title != "2.jpg" {
		t.Fatalf("page 2: %+v", page)
	}
	if page, _ := s.ListLiveEntries(ctx, bob, 0, 10); len(page) != 0 {
		t.Error("bob sees ann's feed")
	}
	if _, err := s.LiveEntryImage(ctx, bob, page[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob gets ann's picture: %v", err)
	}

	unread := func(want int) {
		t.Helper()
		if n, err := s.LiveUnread(ctx, ann); err != nil || n != want {
			t.Errorf("unread = %d %v, want %d", n, err, want)
		}
	}
	unread(5)
	if err := s.SetLiveOpened(ctx, ann); err != nil {
		t.Fatal(err)
	}
	unread(0)

	// A week later, entries go, and so do their pictures.
	old := time.Now().Add(-LiveRetention - time.Hour).UnixMilli()
	if _, err := s.DB.ExecContext(ctx, `UPDATE live_entries SET created_at = ? WHERE image < '3'`, old); err != nil {
		t.Fatal(err)
	}
	if page, _ := s.ListLiveEntries(ctx, ann, 0, 10); len(page) != 2 {
		t.Errorf("%d entries before the cleanup", len(page))
	}
	os.WriteFile(filepath.Join(dir, "new.jpg"), nil, 0o600) // a refresh is about to use it
	if err := s.PruneLive(ctx, dir); err != nil {
		t.Fatal(err)
	}
	var files []string
	left, _ := os.ReadDir(dir)
	for _, f := range left {
		files = append(files, f.Name())
	}
	if !slices.Equal(files, []string{"3.jpg", "4.jpg", "new.jpg"}) {
		t.Errorf("pictures left: %v", files)
	}
	var links, seen int
	s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM live_entry_links`).Scan(&links)
	s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM live_seen`).Scan(&seen)
	if links != 4 || seen != 1 {
		t.Errorf("%d links and %d seen left", links, seen)
	}
}

func TestLiveExcludes(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	ann := mustUser(t, s, "ann").ID
	if err := s.SetLiveOpened(ctx, ann); err != nil {
		t.Fatal(err)
	}
	list, err := s.ChangeLiveExcludes(ctx, ann, []string{" Crime ", "crime", "celebrity   gossip", "", "golf"}, nil)
	if err != nil || !slices.Equal(list, []string{"Crime", "celebrity gossip", "golf"}) {
		t.Fatalf("%q %v", list, err)
	}
	if list, _ = s.ChangeLiveExcludes(ctx, ann, nil, []string{"CRIME"}); !slices.Equal(list, []string{"celebrity gossip", "golf"}) {
		t.Fatalf("after removing: %q", list)
	}
	var many []string
	for i := range LiveMaxExcludes {
		many = append(many, fmt.Sprint("topic ", i))
	}
	if _, err := s.ChangeLiveExcludes(ctx, ann, many, nil); !errors.Is(err, ErrTooManyExcludes) {
		t.Errorf("too many: %v", err)
	}
	if list, _ = s.LiveExcludes(ctx, ann); len(list) != 2 {
		t.Errorf("a refused change was saved: %q", list)
	}
}
