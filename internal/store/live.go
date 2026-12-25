package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Live Wire's tables; see migrations/008_live_wire.sql and 009_live_pages.sql.

const (
	// LiveRetention is how long entries and items are kept.
	LiveRetention = 7 * 24 * time.Hour
	// liveSeenRetention outlives LiveRetention, or items that feeds still
	// list would come back as new.
	liveSeenRetention = 30 * 24 * time.Hour
	liveRunsKept      = 50
	// LiveMaxExcludes and LiveMaxExcludeLen bound a person's exclude list.
	LiveMaxExcludes   = 200
	LiveMaxExcludeLen = 100
)

// --- sources ---

// LiveSource is a feed, or a web page that has none.
type LiveSource struct {
	ID           int64  `json:"id"`
	URL          string `json:"url"`
	SiteURL      string `json:"site_url"`
	Title        string `json:"title"`
	Page         bool   `json:"page"`
	Suggested    bool   `json:"suggested"`
	ETag         string `json:"-"`
	LastModified string `json:"-"`
	CheckedAt    int64  `json:"checked_at"` // 0 = not yet
	Error        string `json:"error"`      // why the last check failed
	Failures     int    `json:"-"`
	RetryAt      int64  `json:"retry_at"` // not checked before this
	// Following is whether the person asking follows it.
	Following bool `json:"following"`
}

const liveSourceCols = `s.id, s.url, s.site_url, s.title, s.page, s.suggested, s.etag, s.last_modified, s.checked_at, s.error, s.failures, s.retry_at`

func (s *Store) liveSources(ctx context.Context, q string, args ...any) ([]*LiveSource, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*LiveSource{}
	for rows.Next() {
		var l LiveSource
		if err := rows.Scan(&l.ID, &l.URL, &l.SiteURL, &l.Title, &l.Page, &l.Suggested, &l.ETag, &l.LastModified, &l.CheckedAt,
			&l.Error, &l.Failures, &l.RetryAt, &l.Following); err != nil {
			return nil, err
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

// LiveSourcesFor lists what a person can see: the admin's suggestions and the
// sources they follow. It never includes what other people added. How the last
// check went is left out if they didn't follow the source at the time: that
// would tell them that someone else does.
func (s *Store) LiveSourcesFor(ctx context.Context, userID int64) ([]*LiveSource, error) {
	return s.liveSources(ctx, `SELECT s.id, s.url, s.site_url, s.title, s.page, s.suggested, s.etag, s.last_modified,
			IIF(s.checked_at >= u.created_at, s.checked_at, 0), IIF(s.checked_at >= u.created_at, s.error, ''), s.failures,
			IIF(s.checked_at >= u.created_at, s.retry_at, 0), u.user_id IS NOT NULL
		FROM live_sources s LEFT JOIN live_subscriptions u ON u.source_id = s.id AND u.user_id = ?
		WHERE s.suggested = 1 OR u.user_id IS NOT NULL ORDER BY s.title COLLATE NOCASE, s.id`, userID)
}

// SuggestedLiveSources lists the admin's suggestions.
func (s *Store) SuggestedLiveSources(ctx context.Context) ([]*LiveSource, error) {
	return s.liveSources(ctx, `SELECT `+liveSourceCols+`, 0 FROM live_sources s WHERE s.suggested = 1 ORDER BY s.title COLLATE NOCASE, s.id`)
}

// FollowedLiveSources lists every source that someone with an active account
// follows.
func (s *Store) FollowedLiveSources(ctx context.Context) ([]*LiveSource, error) {
	return s.liveSources(ctx, `SELECT `+liveSourceCols+`, 1 FROM live_sources s WHERE EXISTS (
		SELECT 1 FROM live_subscriptions u JOIN users ON users.id = u.user_id WHERE u.source_id = s.id AND users.disabled = 0) ORDER BY s.id`)
}

// NewLiveSource is a source to add.
type NewLiveSource struct {
	URL, SiteURL, Title string
	Page                bool
}

// AddLiveSource adds a source to a person's list. The source itself is shared
// if someone else already has it.
func (s *Store) AddLiveSource(ctx context.Context, userID int64, src NewLiveSource) error {
	// In one step, so the source is never without a follower: those are
	// cleaned up.
	return s.tx(ctx, func(tx *sql.Tx) error {
		id, err := addLiveSource(ctx, tx, src, false)
		if err != nil {
			return err
		}
		return followLiveSource(ctx, tx, userID, id)
	})
}

// SuggestLiveSource adds a source to the admin's list.
func (s *Store) SuggestLiveSource(ctx context.Context, src NewLiveSource) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := addLiveSource(ctx, tx, src, true)
		return err
	})
}

// addLiveSource adds a source that was just seen to work, so if there's one
// with an error, that's over.
func addLiveSource(ctx context.Context, tx *sql.Tx, src NewLiveSource, suggested bool) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO live_sources (url, site_url, title, page, suggested, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(url) DO UPDATE SET suggested = MAX(suggested, excluded.suggested), error = '', failures = 0, retry_at = 0, page = excluded.page,
			etag = IIF(page = excluded.page, etag, ''), last_modified = IIF(page = excluded.page, last_modified, '') RETURNING id`,
		src.URL, src.SiteURL, src.Title, boolInt(src.Page), boolInt(suggested), now()).Scan(&id)
	return id, err
}

func followLiveSource(ctx context.Context, tx *sql.Tx, userID, sourceID int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO live_subscriptions (user_id, source_id, created_at) VALUES (?, ?, ?)
		ON CONFLICT DO NOTHING`, userID, sourceID, now())
	return err
}

// UnsuggestLiveSource takes a source off the admin's list. People who follow
// it keep it, as if they had added it themselves.
func (s *Store) UnsuggestLiveSource(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE live_sources SET suggested = 0 WHERE id = ? AND suggested = 1`, id)
	if err := affected(res, err); err != nil {
		return err
	}
	return s.dropUnusedLiveSources(ctx)
}

// FollowSuggestedLiveSource subscribes a person to a source on the admin's
// list. Any other ID is ErrNotFound, so IDs can't be used to find out what
// other people follow.
func (s *Store) FollowSuggestedLiveSource(ctx context.Context, userID, sourceID int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var ok bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM live_sources WHERE id = ? AND suggested = 1)`, sourceID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		// If it had trouble, find out if it still does.
		if _, err := tx.ExecContext(ctx, `UPDATE live_sources SET retry_at = 0 WHERE id = ?`, sourceID); err != nil {
			return err
		}
		return followLiveSource(ctx, tx, userID, sourceID)
	})
}

// UnfollowLiveSource removes a source from a person's feed.
func (s *Store) UnfollowLiveSource(ctx context.Context, userID, sourceID int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM live_subscriptions WHERE user_id = ? AND source_id = ?`, userID, sourceID)
	if err := affected(res, err); err != nil {
		return err
	}
	return s.dropUnusedLiveSources(ctx)
}

func (s *Store) dropUnusedLiveSources(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM live_sources WHERE suggested = 0
		AND id NOT IN (SELECT source_id FROM live_subscriptions)`)
	return err
}

// LiveCheck is the outcome of reading a source.
type LiveCheck struct {
	ETag, LastModified string
	Error              string // "" = it worked
	Failures           int
	RetryAt            int64
}

func (s *Store) SaveLiveCheck(ctx context.Context, sourceID int64, c LiveCheck) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE live_sources SET etag = ?, last_modified = ?, error = ?, failures = ?, retry_at = ?, checked_at = ? WHERE id = ?`,
		c.ETag, c.LastModified, c.Error, c.Failures, c.RetryAt, now(), sourceID)
	return err
}

// --- items ---

// LiveItem is one story as a source lists it.
type LiveItem struct {
	ID          int64
	SourceID    int64
	SourceTitle string
	Key         string
	URL         string
	Title       string
	Excerpt     string
	Body        string // the whole story, if there's no article behind URL
	ImageURL    string
	Skipped     bool
	Tries       int
	PublishedAt int64
	Undated     bool // PublishedAt is only when it was found
}

// SaveLiveItems records the items a feed lists that aren't known yet and
// returns how many there were. If the source was removed while it was being
// read, it's ErrNotFound.
func (s *Store) SaveLiveItems(ctx context.Context, sourceID int64, items []LiveItem) (int, error) {
	added := 0
	err := s.tx(ctx, func(tx *sql.Tx) (err error) {
		added, err = saveLiveItems(ctx, tx, sourceID, items)
		return err
	})
	return added, err
}

func saveLiveItems(ctx context.Context, tx *sql.Tx, sourceID int64, items []LiveItem) (added int, err error) {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM live_sources WHERE id = ?)`, sourceID).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, ErrNotFound
	}
	t := now()
	for _, it := range items {
		res, err := tx.ExecContext(ctx, `INSERT INTO live_items (source_id, key, url, title, excerpt, body, image_url, published_at, undated, found_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(source_id, key) DO NOTHING`,
			sourceID, it.Key, it.URL, it.Title, it.Excerpt, it.Body, it.ImageURL, it.PublishedAt, boolInt(it.Undated), t)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added++
		}
		// Still listed, so keep remembering it.
		if _, err := tx.ExecContext(ctx, `UPDATE live_seen SET seen_at = ? WHERE key = ?
			AND user_id IN (SELECT user_id FROM live_subscriptions WHERE source_id = ?)`, t, it.Key, sourceID); err != nil {
			return 0, err
		}
	}
	return added, nil
}

// LivePage is a page as it was when last read, and when that was (unix ms);
// 0 if it hasn't been read yet.
func (s *Store) LivePage(ctx context.Context, sourceID int64) (passages string, readAt int64, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT passages, read_at FROM live_pages WHERE source_id = ?`, sourceID).Scan(&passages, &readAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return passages, readAt, err
}

// SaveLivePage records what a page looks like now, along with what was new on
// it, so nothing is missed or found twice. It returns how many items weren't
// known yet.
func (s *Store) SaveLivePage(ctx context.Context, sourceID int64, passages string, readAt int64, items []LiveItem) (added int, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) (err error) {
		if added, err = saveLiveItems(ctx, tx, sourceID, items); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO live_pages (source_id, passages, read_at) VALUES (?, ?, ?)
			ON CONFLICT(source_id) DO UPDATE SET passages = excluded.passages, read_at = excluded.read_at`, sourceID, passages, readAt)
		return err
	})
	return added, err
}

// LiveSourceFollower picks one of the people who follow a source, to record
// the cost of reading it for everyone.
func (s *Store) LiveSourceFollower(ctx context.Context, sourceID int64) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT u.user_id FROM live_subscriptions u JOIN users ON users.id = u.user_id
		WHERE u.source_id = ? AND users.disabled = 0 ORDER BY u.created_at, u.user_id LIMIT 1`, sourceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// LiveItemLinks returns the links and titles of the items stored from a
// source, by key.
func (s *Store) LiveItemLinks(ctx context.Context, sourceID int64) (map[string]LiveItem, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT key, url, title FROM live_items WHERE source_id = ?`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]LiveItem{}
	for rows.Next() {
		var i LiveItem
		if err := rows.Scan(&i.Key, &i.URL, &i.Title); err != nil {
			return nil, err
		}
		out[i.Key] = i
	}
	return out, rows.Err()
}

// LiveCandidates lists the items of a person's sources that their feed hasn't
// dealt with, newest first.
func (s *Store) LiveCandidates(ctx context.Context, userID int64) ([]*LiveItem, error) {
	cutoff := time.Now().Add(-LiveRetention).UnixMilli()
	rows, err := s.DB.QueryContext(ctx, `SELECT i.id, i.source_id, s.title, i.key, i.url, i.title, i.excerpt, i.body, i.image_url, i.tries, i.published_at, i.undated
		FROM live_items i JOIN live_subscriptions u ON u.source_id = i.source_id JOIN live_sources s ON s.id = i.source_id
		WHERE u.user_id = ? AND i.skipped = 0 AND i.published_at >= ?
			AND NOT EXISTS (SELECT 1 FROM live_seen v WHERE v.user_id = u.user_id AND v.key = i.key)
		ORDER BY i.published_at DESC, i.id`, userID, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*LiveItem
	for rows.Next() {
		var i LiveItem
		if err := rows.Scan(&i.ID, &i.SourceID, &i.SourceTitle, &i.Key, &i.URL, &i.Title, &i.Excerpt, &i.Body, &i.ImageURL, &i.Tries, &i.PublishedAt, &i.Undated); err != nil {
			return nil, err
		}
		out = append(out, &i)
	}
	return out, rows.Err()
}

// UpdateLiveItem saves what was learned by reading an item's article.
func (s *Store) UpdateLiveItem(ctx context.Context, i *LiveItem) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE live_items SET excerpt = ?, image_url = ?, skipped = ?, tries = ?, published_at = ?, undated = ? WHERE id = ?`,
		i.Excerpt, i.ImageURL, boolInt(i.Skipped), i.Tries, i.PublishedAt, boolInt(i.Undated), i.ID)
	return err
}

// MarkLiveSeen marks items as dealt with, so they aren't offered to the
// person's feed again.
func (s *Store) MarkLiveSeen(ctx context.Context, userID int64, keys []string) error {
	return s.tx(ctx, func(tx *sql.Tx) error { return markLiveSeen(ctx, tx, userID, keys) })
}

func markLiveSeen(ctx context.Context, tx *sql.Tx, userID int64, keys []string) error {
	t := now()
	for _, k := range keys {
		if _, err := tx.ExecContext(ctx, `INSERT INTO live_seen (user_id, key, seen_at) VALUES (?, ?, ?)
			ON CONFLICT DO UPDATE SET seen_at = excluded.seen_at`, userID, k, t); err != nil {
			return err
		}
	}
	return nil
}

// --- entries ---

type LiveLink struct {
	Source string `json:"source"`
	Title  string `json:"title"`
	URL    string `json:"url"`
}

// LiveEntry is one story in a person's feed.
type LiveEntry struct {
	ID          int64      `json:"id"`
	Title       string     `json:"title"`
	Summary     string     `json:"summary"`
	Topics      []string   `json:"topics"`
	Image       string     `json:"-"` // file name
	HasImage    bool       `json:"has_image"`
	PublishedAt int64      `json:"published_at"`
	CreatedAt   int64      `json:"created_at"`
	Links       []LiveLink `json:"links"`
}

// SaveLiveEntries adds entries to a person's feed, the last one on top, and
// marks the items behind them as dealt with.
func (s *Store) SaveLiveEntries(ctx context.Context, userID int64, entries []*LiveEntry, seen []string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		t := now()
		for _, e := range entries {
			topics := e.Topics
			if topics == nil {
				topics = []string{}
			}
			b, _ := json.Marshal(topics)
			res, err := tx.ExecContext(ctx, `INSERT INTO live_entries (user_id, title, summary, topics, image, published_at, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, userID, e.Title, e.Summary, string(b), e.Image, e.PublishedAt, t)
			if err != nil {
				return err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			for i, l := range e.Links {
				if _, err := tx.ExecContext(ctx, `INSERT INTO live_entry_links (entry_id, position, source, title, url) VALUES (?, ?, ?, ?, ?)`,
					id, i, l.Source, l.Title, l.URL); err != nil {
					return err
				}
			}
		}
		return markLiveSeen(ctx, tx, userID, seen)
	})
}

// ListLiveEntries returns a page of a person's feed, newest first: entries
// below the given ID, or from the top if before is 0.
func (s *Store) ListLiveEntries(ctx context.Context, userID, before int64, limit int) ([]*LiveEntry, error) {
	q := `SELECT id, title, summary, topics, image, published_at, created_at FROM live_entries WHERE user_id = ? AND created_at >= ?`
	args := []any{userID, time.Now().Add(-LiveRetention).UnixMilli()}
	if before > 0 {
		q, args = q+` AND id < ?`, append(args, before)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*LiveEntry{}
	byID := map[int64]*LiveEntry{}
	var ids []string
	for rows.Next() {
		e := &LiveEntry{Links: []LiveLink{}}
		var topics string
		if err := rows.Scan(&e.ID, &e.Title, &e.Summary, &topics, &e.Image, &e.PublishedAt, &e.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(topics), &e.Topics); err != nil {
			return nil, err
		}
		e.HasImage = e.Image != ""
		out = append(out, e)
		byID[e.ID] = e
		ids = append(ids, strconv.FormatInt(e.ID, 10))
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	rows.Close()
	links, err := s.DB.QueryContext(ctx, `SELECT entry_id, source, title, url FROM live_entry_links WHERE entry_id IN (`+strings.Join(ids, ",")+`)
		ORDER BY entry_id, position`)
	if err != nil {
		return nil, err
	}
	defer links.Close()
	for links.Next() {
		var id int64
		var l LiveLink
		if err := links.Scan(&id, &l.Source, &l.Title, &l.URL); err != nil {
			return nil, err
		}
		byID[id].Links = append(byID[id].Links, l)
	}
	return out, links.Err()
}

// LiveEntryImage returns the file name of an entry's picture.
func (s *Store) LiveEntryImage(ctx context.Context, userID, id int64) (string, error) {
	var name string
	err := s.DB.QueryRowContext(ctx, `SELECT image FROM live_entries WHERE id = ? AND user_id = ? AND image != ''`, id, userID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return name, err
}

// --- a person's preferences ---

// LiveUnread counts the entries added since a person last opened Live Wire.
func (s *Store) LiveUnread(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM live_entries WHERE user_id = ? AND created_at >= ?
		AND created_at > COALESCE((SELECT opened_at FROM live_prefs WHERE user_id = ?), 0)`,
		userID, time.Now().Add(-LiveRetention).UnixMilli(), userID).Scan(&n)
	return n, err
}

// SetLiveOpened records that a person has seen their feed up to now.
func (s *Store) SetLiveOpened(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO live_prefs (user_id, opened_at) VALUES (?, ?)
		ON CONFLICT(user_id) DO UPDATE SET opened_at = excluded.opened_at`, userID, now())
	return err
}

// LiveExcludes lists the topics a person doesn't want to see.
func (s *Store) LiveExcludes(ctx context.Context, userID int64) ([]string, error) {
	return liveExcludes(ctx, s.DB, userID)
}

func liveExcludes(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, userID int64) ([]string, error) {
	out := []string{}
	var raw string
	err := db.QueryRowContext(ctx, `SELECT excludes FROM live_prefs WHERE user_id = ?`, userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

var ErrTooManyExcludes = errors.New("too many excluded topics")

// ChangeLiveExcludes adds and removes excluded topics, ignoring case, and
// returns the new list.
func (s *Store) ChangeLiveExcludes(ctx context.Context, userID int64, add, remove []string) ([]string, error) {
	var list []string
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if list, err = liveExcludes(ctx, tx, userID); err != nil {
			return err
		}
		has := func(topic string) func(string) bool {
			return func(x string) bool { return strings.EqualFold(x, topic) }
		}
		for _, t := range remove {
			list = slices.DeleteFunc(list, has(strings.TrimSpace(t)))
		}
		for _, t := range add {
			t = strings.Join(strings.Fields(t), " ")
			if r := []rune(t); len(r) > LiveMaxExcludeLen {
				t = strings.TrimSpace(string(r[:LiveMaxExcludeLen]))
			}
			if t != "" && !slices.ContainsFunc(list, has(t)) {
				list = append(list, t)
			}
		}
		if len(list) > LiveMaxExcludes {
			return ErrTooManyExcludes
		}
		b, _ := json.Marshal(list)
		_, err = tx.ExecContext(ctx, `INSERT INTO live_prefs (user_id, excludes) VALUES (?, ?)
			ON CONFLICT(user_id) DO UPDATE SET excludes = excluded.excludes`, userID, string(b))
		return err
	})
	return list, err
}

// LiveFollowers lists the active users who follow at least one source.
func (s *Store) LiveFollowers(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM users WHERE disabled = 0
		AND EXISTS (SELECT 1 FROM live_subscriptions u WHERE u.user_id = users.id) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// --- runs ---

// LiveRun is one refresh.
type LiveRun struct {
	ID         int64  `json:"id"`
	Manual     bool   `json:"manual"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"` // 0 = still going
	Sources    int    `json:"sources"`     // checked
	Failed     int    `json:"failed"`      // of those
	Items      int    `json:"items"`       // new ones found
	Entries    int    `json:"entries"`     // written, for everyone together
	Error      string `json:"error"`
}

func (s *Store) StartLiveRun(ctx context.Context, manual bool) (*LiveRun, error) {
	r := &LiveRun{Manual: manual, StartedAt: now()}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO live_runs (manual, started_at) VALUES (?, ?)`, boolInt(manual), r.StartedAt)
	if err != nil {
		return nil, err
	}
	r.ID, err = res.LastInsertId()
	return r, err
}

// SaveLiveRun saves a run's progress, or its end once FinishedAt is set.
func (s *Store) SaveLiveRun(ctx context.Context, r *LiveRun) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE live_runs SET finished_at = ?, sources = ?, failed = ?, items = ?, entries = ?, error = ? WHERE id = ?`,
		r.FinishedAt, r.Sources, r.Failed, r.Items, r.Entries, r.Error, r.ID)
	return err
}

func (s *Store) ListLiveRuns(ctx context.Context, limit int) ([]*LiveRun, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, manual, started_at, finished_at, sources, failed, items, entries, error
		FROM live_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*LiveRun{}
	for rows.Next() {
		var r LiveRun
		if err := rows.Scan(&r.ID, &r.Manual, &r.StartedAt, &r.FinishedAt, &r.Sources, &r.Failed, &r.Items, &r.Entries, &r.Error); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// EndInterruptedLiveRuns closes runs that a restart cut short.
func (s *Store) EndInterruptedLiveRuns(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE live_runs SET finished_at = ?, error = 'The server restarted during this refresh.' WHERE finished_at = 0`, now())
	return err
}

// LiveSlot is the scheduled time (unix ms) of the last refresh that was run
// or passed over, so a restart neither repeats nor forgets one.
func (s *Store) LiveSlot(ctx context.Context) (int64, error) {
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'live_slot'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(raw, 10, 64)
}

func (s *Store) SetLiveSlot(ctx context.Context, slot int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES ('live_slot', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.FormatInt(slot, 10))
	return err
}

// --- cleanup ---

// PruneLive deletes what Live Wire no longer needs: entries and items older
// than LiveRetention, old records, and pictures without an entry.
func (s *Store) PruneLive(ctx context.Context, imagesDir string) error {
	old := time.Now().Add(-LiveRetention).UnixMilli()
	for _, q := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM live_entries WHERE created_at < ?`, old},
		{`DELETE FROM live_items WHERE found_at < ?`, old},
		{`DELETE FROM live_seen WHERE seen_at < ?`, time.Now().Add(-liveSeenRetention).UnixMilli()},
		{`DELETE FROM live_runs WHERE id NOT IN (SELECT id FROM live_runs ORDER BY id DESC LIMIT ?)`, liveRunsKept},
	} {
		if _, err := s.DB.ExecContext(ctx, q.sql, q.arg); err != nil {
			return err
		}
	}
	// Deleting an account removes its subscriptions but not its sources.
	if err := s.dropUnusedLiveSources(ctx); err != nil {
		return err
	}

	files, err := os.ReadDir(imagesDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	used := map[string]bool{}
	names, err := s.ids(ctx, `SELECT DISTINCT image FROM live_entries WHERE image != ''`)
	if err != nil {
		return err
	}
	for _, n := range names {
		used[n] = true
	}
	for _, f := range files {
		// A refresh in progress saves pictures before their entries.
		if info, err := f.Info(); err != nil || f.IsDir() || used[f.Name()] || time.Since(info.ModTime()) < 24*time.Hour {
			continue
		}
		_ = os.Remove(filepath.Join(imagesDir, f.Name()))
	}
	return nil
}
