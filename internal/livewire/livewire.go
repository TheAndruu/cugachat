// Package livewire keeps everyone's news feeds: on the admin's schedule, it
// reads the sources people follow and has a model turn what's new into one
// feed per person, with coverage of the same story combined.
//
// Reading is shared: a source or article is downloaded once per refresh, no
// matter how many people follow it. Sorting is per person, as everyone has
// their own sources and excluded topics.
package livewire

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"cugachat/internal/chat"
	"cugachat/internal/store"
	"cugachat/internal/tools/fetch"
)

const (
	tickEvery = 30 * time.Second
	// maxRefresh ends a refresh that got stuck. What it wrote is kept, and
	// the next one carries on.
	maxRefresh = 3 * time.Hour
	// maxTries is how often something that fails is tried, once per refresh: an
	// article that doesn't load, or an item the model can't deal with.
	maxTries       = 3
	maxExcerpt     = 500
	callsHosted    = 4 // to the model, at the same time
	callsAtHome    = 1 // a server at home handles one request at a time best
	maxImagesTried = 3
)

type Service struct {
	Store     *store.Store
	Chat      *chat.Service // for its providers and usage records
	Fetcher   *fetch.Fetcher
	ImagesDir string
	Log       *slog.Logger

	mu      sync.Mutex
	running bool
	probed  map[string]probed
	// trouble counts the refreshes in which the model couldn't deal with an
	// item, by its key and user ID.
	trouble map[string]map[int64]int
	base    context.Context // cancelled at shutdown
	wg      sync.WaitGroup
}

// Status is the state of Live Wire as a whole.
type Status struct {
	Running bool  `json:"running"`
	NextRun int64 `json:"next_run"` // 0 if off or paused
	// Paused says why refreshes aren't happening although it's on.
	Paused string `json:"paused"`
}

func (s *Service) Status(ctx context.Context) (Status, error) {
	sys, err := s.Store.GetSystemSettings(ctx)
	if err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	st := Status{Running: s.running}
	s.mu.Unlock()
	if !sys.LiveEnabled {
		return st, nil
	}
	if _, err := s.usableModel(ctx, sys); err != nil {
		st.Paused = err.Error()
		return st, nil
	}
	st.NextRun = scheduleOf(sys).next(time.Now()).UnixMilli()
	return st, nil
}

var (
	ErrNoModel = errors.New("Pick a model for Live Wire first.")
	errModel   = errors.New("The model picked for Live Wire is no longer available.")
	// ErrRunning means a refresh is already going on.
	ErrRunning = errors.New("A refresh is already running.")
)

// usableModel is the admin's pick. There is deliberately no fallback: another
// model could cost a lot more.
func (s *Service) usableModel(ctx context.Context, sys store.SystemSettings) (*store.Model, error) {
	if sys.LiveModelID == 0 {
		return nil, ErrNoModel
	}
	m, err := s.Store.GetModel(ctx, sys.LiveModelID)
	if errors.Is(err, store.ErrNotFound) || err == nil && !m.Usable(sys.ZDROnly) {
		return nil, errModel
	}
	return m, err
}

const restarted = "The server restarted during this refresh."

// Start runs the schedule until ctx ends.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	s.base = ctx
	s.mu.Unlock()
	if err := s.Store.EndInterruptedLiveRuns(ctx, restarted); err != nil {
		s.Log.Error("live wire: close interrupted runs", "err", err)
	}
	s.wg.Go(func() {
		t := time.NewTicker(tickEvery)
		defer t.Stop()
		for {
			if err := s.tick(ctx, time.Now()); err != nil && ctx.Err() == nil {
				s.Log.Error("live wire: schedule", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
}

// Wait waits for a refresh to save its work after Start's ctx ended.
func (s *Service) Wait(ctx context.Context) {
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// tick starts a refresh if one is due. After downtime that's one refresh,
// however many were missed.
func (s *Service) tick(ctx context.Context, now time.Time) error {
	sys, err := s.Store.GetSystemSettings(ctx)
	if err != nil {
		return err
	}
	c := scheduleOf(sys)
	slot := c.last(now).UnixMilli()
	done, err := s.Store.LiveSlot(ctx)
	if err != nil {
		return err
	}
	if slot <= done && done <= now.UnixMilli() { // done is later if the clock was set back
		return nil
	}
	_, err = s.usableModel(ctx, sys)
	run := sys.LiveEnabled && err == nil
	if run {
		if c.quiet(now) {
			return nil // when they end, that's a new slot
		}
		if !s.begin() {
			return nil // still running; it's due as soon as that ends
		}
		defer s.end()
	}
	// Mark it first: if a refresh ever brings the server down, it won't be
	// started again right after.
	if err := s.Store.SetLiveSlot(ctx, slot); err != nil {
		return err
	}
	if run {
		s.refresh(ctx, false)
	}
	return nil
}

// SettingsChanged is called when the admin saved settings. If they turned Live
// Wire on or changed its times, the next refresh is the next one on the new
// schedule.
func (s *Service) SettingsChanged(ctx context.Context, old, sys store.SystemSettings) error {
	c := scheduleOf(sys)
	if sys.LiveEnabled == old.LiveEnabled && c == scheduleOf(old) {
		return nil
	}
	return s.Store.SetLiveSlot(ctx, c.last(time.Now()).UnixMilli())
}

// RunNow starts a refresh in the background, whatever the time.
func (s *Service) RunNow(ctx context.Context) error {
	sys, err := s.Store.GetSystemSettings(ctx)
	if err != nil {
		return err
	}
	if _, err := s.usableModel(ctx, sys); err != nil {
		return err
	}
	if !s.begin() {
		return ErrRunning
	}
	s.mu.Lock()
	base := s.base
	s.mu.Unlock()
	if base == nil {
		base = context.Background()
	}
	s.wg.Go(func() {
		defer s.end()
		s.refresh(base, true)
	})
	return nil
}

func (s *Service) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.running = true
	return true
}

func (s *Service) end() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

// refresh is one refresh in progress.
type refresh struct {
	*Service
	sys        store.SystemSettings
	model      *store.Model
	run        *store.LiveRun
	gate       *fetch.Gate
	modelTurns chan struct{}
	down       atomic.Pointer[errModelDown] // set once the model can't be used
	failed     int                          // stories that didn't make it because of the model
	failure    error                        // the last reason why

	mu        sync.Mutex
	feedTexts map[int64]map[string]string // source → item key → text from the feed
	written   map[string]*written         // by the IDs of the items in the story
}

type written struct {
	*writeup
	image string
	err   error // instead of the rest, if the model couldn't write it
}

func (s *Service) refresh(ctx context.Context, manual bool) {
	ctx, cancel := context.WithTimeout(ctx, maxRefresh)
	defer cancel()
	run, err := s.Store.StartLiveRun(ctx, manual)
	if err != nil {
		s.Log.Error("live wire: start", "err", err)
		return
	}
	r := &refresh{Service: s, run: run, gate: fetch.NewGate(maxFetches, maxFetchesPerSite),
		feedTexts: map[int64]map[string]string{}, written: map[string]*written{}}
	err = r.do(ctx)
	var down *errModelDown
	switch {
	case errors.As(err, &down):
		run.Error = down.Error()
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		run.Error = "The refresh took too long and was stopped."
	case ctx.Err() != nil:
		run.Error = restarted
	case err != nil:
		run.Error = "Something went wrong; see the server's log."
	}
	if err != nil {
		s.Log.Error("live wire: refresh", "err", err)
	}
	run.FinishedAt = store.Now()
	sctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	if err := s.Store.SaveLiveRun(sctx, run); err != nil {
		s.Log.Error("live wire: save run", "err", err)
	}
	s.Log.Info("live wire refreshed", "sources", run.Sources, "failed", run.Failed, "items", run.Items, "entries", run.Entries,
		"took", time.Since(time.UnixMilli(run.StartedAt)).Round(time.Second))
}

func (r *refresh) do(ctx context.Context) error {
	var err error
	if r.sys, err = r.Store.GetSystemSettings(ctx); err != nil {
		return err
	}
	if r.model, err = r.usableModel(ctx, r.sys); err != nil {
		return &errModelDown{err}
	}
	calls := callsHosted
	if r.model.Custom {
		calls = callsAtHome
	}
	r.modelTurns = make(chan struct{}, calls)
	if err := r.Store.PruneLive(ctx, r.ImagesDir); err != nil {
		r.Log.Error("live wire: cleanup", "err", err)
	}
	if err := r.readSources(ctx); err != nil {
		return err
	}
	if err := r.Store.SaveLiveRun(ctx, r.run); err != nil { // progress for the admin page
		return err
	}

	// Collect everyone's items first, to read each article only once.
	users, err := r.Store.LiveFollowers(ctx)
	if err != nil {
		return err
	}
	perUser := map[int64][]*store.LiveItem{}
	for _, u := range users {
		if perUser[u], err = r.newItems(ctx, u); err != nil {
			return err
		}
	}
	r.forgetTrouble(perUser)
	ready := r.readArticles(ctx, perUser)
	r.feedTexts = nil // the rest can take hours
	for _, u := range users {
		var items []*candidate
		for _, it := range perUser[u] {
			if c := ready[it.ID]; c != nil {
				items = append(items, c)
			}
		}
		if len(items) == 0 {
			continue
		}
		n, err := r.makeFeed(ctx, u, items)
		r.run.Entries += n
		var down *errModelDown
		if errors.As(err, &down) || ctx.Err() != nil {
			return err
		}
		if err != nil {
			r.Log.Error("live wire: feed", "user", u, "err", err)
		}
		if err := r.Store.SaveLiveRun(ctx, r.run); err != nil {
			return err
		}
	}
	// A few failures are normal, and tried again. If that's most of it, the
	// admin should know.
	if r.failed > 2*r.run.Entries {
		r.run.Error = fmt.Sprintf("New stories the model couldn't deal with: %d. The last problem: %v.", r.failed, r.failure)
	}
	return ctx.Err()
}

// readSources checks every followed source for new items.
func (r *refresh) readSources(ctx context.Context) error {
	sources, err := r.Store.FollowedLiveSources(ctx)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	var down *errModelDown
	for _, src := range sources {
		if !r.run.Manual && src.RetryAt > store.Now() {
			continue
		}
		r.run.Sources++
		wg.Go(func() {
			n, err := r.readSource(ctx, src)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.run.Items += n
			if err != nil && !errors.As(err, &down) {
				r.run.Failed++
			}
		})
	}
	wg.Wait()
	if down != nil {
		return down
	}
	return ctx.Err()
}

func (r *refresh) readSource(ctx context.Context, src *store.LiveSource) (int, error) {
	read := r.newFromFeed
	if src.Page {
		read = r.newFromPage
	}
	n, check, err := read(ctx, src)
	var down *errModelDown
	if ctx.Err() != nil || errors.As(err, &down) {
		return n, cmp.Or(ctx.Err(), err) // cut short; not the source's fault
	}
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil // the last person who followed it just removed it
	}
	if err != nil {
		check = store.LiveCheck{ETag: src.ETag, LastModified: src.LastModified, Error: sourceProblem(src, err), Failures: src.Failures + 1}
		// The first retry is at the next refresh; after that, wait longer
		// each time, up to a day. The slack is for refreshes that start or
		// get to a source a little earlier than the last time.
		if check.Failures > 1 {
			wait := time.Duration(math.Min(24*60, float64(r.sys.LiveIntervalMinutes)*math.Pow(2, float64(min(check.Failures-1, 10))))) * time.Minute
			check.RetryAt = time.Now().Add(wait - 10*time.Minute).UnixMilli()
		}
		r.Log.Warn("live wire: source failed", "source", src.ID, "failures", check.Failures, "err", withoutAddress(err))
	}
	if err := r.Store.SaveLiveCheck(ctx, src.ID, check); err != nil {
		r.Log.Error("live wire: save source", "source", src.ID, "err", err)
	}
	return n, err
}

// withoutAddress describes an error for the log, which admins can read, without
// giving away what someone follows. Go's network errors name the address.
func withoutAddress(err error) string {
	var status *fetch.StatusError
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var timeout net.Error
	switch {
	case errors.As(err, &status):
		return status.Error()
	case errors.As(err, &dns):
		return "looking up the site's name failed: " + dns.Err
	case errors.As(err, &cert):
		return "the site's certificate isn't valid"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "the site took too long to answer"
	}
	var no syscall.Errno
	if errors.As(err, &no) {
		return no.Error() // such as "connection refused"
	}
	for _, known := range []error{errLocked, errNoText, errGone, errOld, errNotFeed, errWebPage, errPageEmpty, errPageNews, errImage, fetch.ErrBlocked,
		fetch.ErrTooLarge, io.EOF, io.ErrUnexpectedEOF} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	for next := err; next != nil; next = errors.Unwrap(next) {
		err = next
	}
	return fmt.Sprintf("another problem (%T)", err)
}

func sourceProblem(src *store.LiveSource, err error) string {
	switch err := statusErr(err); {
	case errors.Is(err, errLocked):
		return "The site now needs a subscription or blocks automated readers."
	case errors.Is(err, errGone) && src.Page:
		return "The page is no longer at this address."
	case errors.Is(err, errGone):
		return "The feed is no longer at this address."
	case errors.Is(err, errPageEmpty):
		return "The page came without any text to read. The site may be blocking automated readers."
	case errors.Is(err, errPageNews):
		return "The model couldn't tell what's new on this page."
	case errors.Is(err, errWebPage):
		return "The site sent a web page instead of its feed. It may be blocking automated readers, or the feed may be gone."
	case errors.Is(err, errNotFeed):
		return "This address no longer has a feed."
	case errors.Is(err, fetch.ErrTooLarge):
		return "There's too much at this address to read it."
	}
	return "The site couldn't be reached."
}

// getSource downloads a source, or just finds out that it hasn't changed if
// ifChanged is set.
func (r *refresh) getSource(ctx context.Context, src *store.LiveSource, ifChanged bool, maxBytes int) (*fetch.Response, store.LiveCheck, error) {
	var check store.LiveCheck
	leave, err := r.gate.Enter(ctx, src.URL)
	if err != nil {
		return nil, check, err
	}
	defer leave()
	header := http.Header{}
	if !src.Page {
		header = feedHeader.Clone()
	}
	if ifChanged {
		if src.ETag != "" {
			header.Set("If-None-Match", src.ETag)
		}
		if src.LastModified != "" {
			header.Set("If-Modified-Since", src.LastModified)
		}
	}
	resp, err := r.Fetcher.Get(ctx, src.URL, header, maxBytes)
	if err != nil {
		return nil, check, err
	}
	check.ETag, check.LastModified = resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
	if resp.Status == http.StatusNotModified {
		check.ETag, check.LastModified = src.ETag, src.LastModified
	}
	return resp, check, nil
}

func (r *refresh) newFromFeed(ctx context.Context, src *store.LiveSource) (int, store.LiveCheck, error) {
	stored, err := r.Store.LiveItemLinks(ctx, src.ID)
	if err != nil {
		return 0, store.LiveCheck{}, err
	}
	// Ask for everything if there's nothing stored to add changes to.
	resp, check, err := r.getSource(ctx, src, len(stored) > 0, maxPageBytes)
	if err != nil || resp.Status == http.StatusNotModified {
		return 0, check, err
	}
	feed, err := ParseFeed(resp.Body, resp.URL)
	if err != nil {
		if strings.Contains(resp.Type, "html") {
			err = errWebPage
		}
		return 0, check, err
	}
	now := time.Now()
	texts := map[string]string{}
	var items []store.LiveItem
	keys, sharedLink := feed.itemKeys(src.URL, stored), feed.sharedLinks(src.URL, stored)
	for i, it := range feed.Items {
		undated := it.Published.IsZero()
		if undated || it.Published.After(now) {
			it.Published = now
		}
		// Some feeds list old favorites among the news.
		if now.Sub(it.Published) > store.LiveRetention {
			continue
		}
		key := keys[i]
		if _, dup := texts[key]; dup {
			continue
		}
		texts[key] = shorten(it.Text, maxArticleChars)
		item := store.LiveItem{Key: key, URL: it.URL, Title: it.Title, Excerpt: shorten(it.Text, maxExcerpt), ImageURL: it.ImageURL,
			PublishedAt: it.Published.UnixMilli(), Undated: undated}
		// The page has other items on it, so better go by what the feed says.
		if _, shared := sharedPage(key); shared {
			item.Body = texts[key]
			if item.Body == "" && sharedLink(it.URL) {
				item.Body = it.Title
			}
		}
		items = append(items, item)
	}
	r.mu.Lock()
	r.feedTexts[src.ID] = texts
	r.mu.Unlock()
	n, err := r.Store.SaveLiveItems(ctx, src.ID, items)
	return n, check, err
}

// newItems lists what's new for a person: at most the newest LiveItemCap items
// per source. Any others are passed over for good, so someone who just
// followed a source, or missed some refreshes, isn't flooded.
func (r *refresh) newItems(ctx context.Context, userID int64) ([]*store.LiveItem, error) {
	all, err := r.Store.LiveCandidates(ctx, userID)
	if err != nil {
		return nil, err
	}
	var items []*store.LiveItem
	perSource := map[int64]int{}
	taken := map[string]bool{} // by key: false if there was no room for it
	for _, it := range all {
		if taken[it.Key] {
			continue // also in another of their feeds
		}
		// That other feed may still have room for it.
		if taken[it.Key] = perSource[it.SourceID] < r.sys.LiveItemCap; taken[it.Key] {
			perSource[it.SourceID]++
			items = append(items, it)
		}
	}
	var over []string
	for key, ok := range taken {
		if !ok {
			over = append(over, key)
		}
	}
	return items, r.Store.MarkLiveSeen(ctx, userID, over)
}

// readArticles reads the articles behind everyone's items and returns the
// ones that can be used, by item ID.
func (r *refresh) readArticles(ctx context.Context, perUser map[int64][]*store.LiveItem) map[int64]*candidate {
	ready := map[int64]*candidate{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	started := map[int64]bool{}
	for _, items := range perUser {
		for _, it := range items {
			if started[it.ID] {
				continue
			}
			started[it.ID] = true
			wg.Go(func() {
				if c := r.readItem(ctx, it); c != nil {
					mu.Lock()
					ready[it.ID] = c
					mu.Unlock()
				}
			})
		}
	}
	wg.Wait()
	return ready
}

// readItem reads one item's article, or returns nil if there's nothing to
// use, now or ever.
func (r *refresh) readItem(ctx context.Context, it *store.LiveItem) *candidate {
	if it.Body != "" {
		return &candidate{LiveItem: it, text: it.Body}
	}
	leave, err := r.gate.Enter(ctx, it.URL)
	if err != nil {
		return nil
	}
	art, err := readArticle(ctx, r.Fetcher, it.URL)
	leave()
	if ctx.Err() != nil {
		return nil
	}
	c := &candidate{LiveItem: it, text: it.Excerpt}
	r.mu.Lock()
	if t := r.feedTexts[it.SourceID][it.Key]; len(t) > len(c.text) {
		c.text = t
	}
	r.mu.Unlock()
	if art != nil {
		c.image = art.ImageURL
		if len(art.Text) > len(c.text) {
			c.text = art.Text
		}
		if it.Undated && !art.Published.IsZero() {
			// Pages link to old articles too.
			if old := time.Now().Add(-store.LiveRetention); art.Published.Before(old) && art.Modified.Before(old) {
				err = errOld
			} else if art.Published.After(old) && art.Published.Before(time.Now()) {
				it.PublishedAt, it.Undated = art.Published.UnixMilli(), false
			}
		}
	}
	// The feed's own text can stand in for an article that didn't load, but
	// not for one that's locked: its link would lead to a paywall.
	usable := !errors.Is(err, errLocked) && !errors.Is(err, errGone) && !errors.Is(err, errOld) && (err == nil || len(c.text) >= minArticleChars)
	switch {
	case usable:
		if it.Excerpt == "" {
			it.Excerpt = shorten(c.text, maxExcerpt)
		}
	case permanent(err):
		it.Skipped = true
	default:
		it.Tries++
		it.Skipped = it.Tries >= maxTries
	}
	if err := r.Store.UpdateLiveItem(ctx, it); err != nil {
		r.Log.Error("live wire: save item", "err", err)
	}
	if !usable {
		r.Log.Debug("live wire: article skipped", "item", it.ID, "err", withoutAddress(err))
		return nil
	}
	return c
}

// makeFeed turns a person's new items into entries and returns how many.
func (r *refresh) makeFeed(ctx context.Context, userID int64, items []*candidate) (int, error) {
	excludes, err := r.Store.LiveExcludes(ctx, userID)
	if err != nil {
		return 0, err
	}
	s, err := r.sort(ctx, userID, excludes, items)
	var seen []string
	for _, c := range s.dropped {
		seen = append(seen, c.Key)
	}
	failed := s.failed
	if len(failed) > 0 {
		r.failed, r.failure = r.failed+len(failed), s.err
	}

	entries := make([]*store.LiveEntry, len(s.stories))
	errs := make([]error, len(s.stories))
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	var wg sync.WaitGroup
	if err == nil {
		for i, story := range s.stories {
			wg.Go(func() {
				entries[i], errs[i] = r.entry(wctx, userID, story)
				var down *errModelDown
				if errors.As(errs[i], &down) {
					stop() // the others would fail too
				}
			})
		}
		wg.Wait()
	}
	var done []*store.LiveEntry
	for i, e := range entries {
		var down *errModelDown
		var none *errNoAnswer
		switch {
		case e != nil:
			done = append(done, e)
			for _, c := range s.stories[i] {
				seen = append(seen, c.Key)
			}
		case errors.As(errs[i], &down):
			err = down
		case errors.As(errs[i], &none):
			r.Log.Warn("live wire: writing failed", "model", r.model.Name, "err", none)
			failed = append(failed, s.stories[i]...)
			r.failed, r.failure = r.failed+1, none
		}
	}
	// The items that failed stay new, so the next refresh tries again, but not
	// forever.
	seen = append(seen, r.giveUp(userID, failed)...)
	// The last one saved is on top.
	slices.SortStableFunc(done, func(a, b *store.LiveEntry) int { return int(a.PublishedAt - b.PublishedAt) })
	// Keep finished work even if the server is shutting down.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := r.Store.SaveLiveEntries(sctx, userID, done, seen); err != nil {
		return 0, err
	}
	return len(done), err
}

// apart splits items into those that are fine as far as we know, and those the
// model couldn't deal with before, for anyone.
func (s *Service) apart(items []*candidate) [][]*candidate {
	s.mu.Lock()
	defer s.mu.Unlock()
	var fine, trouble []*candidate
	for _, c := range items {
		if s.trouble[c.Key] == nil {
			fine = append(fine, c)
		} else {
			trouble = append(trouble, c)
		}
	}
	return [][]*candidate{fine, trouble}
}

// giveUp counts another failure for each of someone's items, and returns the
// keys of those that have had their last try. It's counted per person, as the
// topics they exclude can be what the model has trouble with.
func (s *Service) giveUp(userID int64, items []*candidate) (keys []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.trouble == nil {
		s.trouble = map[string]map[int64]int{}
	}
	for _, c := range items {
		if s.trouble[c.Key] == nil {
			s.trouble[c.Key] = map[int64]int{}
		}
		if s.trouble[c.Key][userID]++; s.trouble[c.Key][userID] >= maxTries {
			keys = append(keys, c.Key)
		}
	}
	return keys
}

// forgetTrouble drops the counts of items that nobody is waiting for any more.
func (s *Service) forgetTrouble(waiting map[int64][]*store.LiveItem) {
	keys := map[string]bool{}
	for _, items := range waiting {
		for _, it := range items {
			keys[it.Key] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.trouble, func(key string, _ map[int64]int) bool { return !keys[key] })
}

// entry writes a story, or reuses what was written for someone else who got
// exactly the same items.
func (r *refresh) entry(ctx context.Context, userID int64, story []*candidate) (*store.LiveEntry, error) {
	slices.SortStableFunc(story, func(a, b *candidate) int { return int(b.PublishedAt - a.PublishedAt) })
	ids := make([]string, len(story))
	for i, c := range story {
		ids[i] = strconv.FormatInt(c.ID, 10)
	}
	slices.Sort(ids)
	key := strings.Join(ids, ",")
	r.mu.Lock()
	w := r.written[key]
	r.mu.Unlock()
	if w == nil {
		w = &written{}
		w.writeup, w.err = r.write(ctx, userID, story)
		var none *errNoAnswer
		if w.err != nil && !errors.As(w.err, &none) {
			return nil, w.err
		}
		if w.err == nil {
			w.image = r.picture(ctx, story)
		}
		r.mu.Lock()
		r.written[key] = w
		r.mu.Unlock()
	}
	if w.err != nil {
		return nil, w.err
	}
	e := &store.LiveEntry{Title: w.Title, Summary: w.Summary, Topics: w.Topics, Image: w.image, PublishedAt: story[0].PublishedAt}
	for _, c := range story {
		// Several parts of a page can be one story.
		if !slices.ContainsFunc(e.Links, func(l store.LiveLink) bool { return l.URL == c.URL }) {
			e.Links = append(e.Links, store.LiveLink{Source: c.SourceTitle, Title: c.Title, URL: c.URL})
		}
	}
	return e, nil
}

// picture saves the first of a story's pictures that works.
func (r *refresh) picture(ctx context.Context, story []*candidate) string {
	var urls []string
	for _, c := range story {
		for _, u := range []string{c.image, c.ImageURL} {
			if u != "" && !slices.Contains(urls, u) {
				urls = append(urls, u)
			}
		}
	}
	for _, u := range urls[:min(len(urls), maxImagesTried)] {
		leave, err := r.gate.Enter(ctx, u)
		if err != nil {
			return ""
		}
		name, err := r.saveImage(ctx, u)
		leave()
		if err == nil {
			return name
		}
		r.Log.Debug("live wire: picture skipped", "err", withoutAddress(err))
	}
	return ""
}
