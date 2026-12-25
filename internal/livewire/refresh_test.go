package livewire

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cugachat/internal/chat"
	"cugachat/internal/provider"
	"cugachat/internal/secrets"
	"cugachat/internal/store"
	"cugachat/internal/tools/fetch"
)

// fakeModel sorts and writes by simple rules: items whose text has the same
// "event-…" word are one story, "[ad]" is an ad, and an excluded topic is
// matched as a word.
type fakeModel struct {
	mu            sync.Mutex
	sorts, writes int
	lastSort      string
	err           error  // fail every call
	failWrite     string // answer nonsense for stories containing this
	omit          string // leave items containing this out, always
	pages         int    // how many times it was asked what's new on a page
	lastPage      string
	failPage      bool // answer nonsense about pages
	fail          func(system, user string) error
	calls         int
	lastWrite     string
}

func init() {
	for i := range modelWaits {
		modelWaits[i] = time.Millisecond
	}
}

func (f *fakeModel) Info() provider.Info { return provider.Info{ID: "deepinfra", Name: "Fake"} }
func (f *fakeModel) ListModels(context.Context, string) ([]store.SyncedModel, error) {
	return []store.SyncedModel{{Name: "test/model", ZDR: true, ContextLength: 100_000, InputCentsPerMTok: 10, OutputCentsPerMTok: 40}}, nil
}

var (
	itemRe  = regexp.MustCompile(`(?s)\[(\d+)\] Source: (.*?)\n\n`)
	eventRe = regexp.MustCompile(`event-\w+`)
	newsRe  = regexp.MustCompile(`(?m)^\[(\d+)(→?)\] (.*NEWS.*)\n(?:    Before: (.*))?`)
)

func (f *fakeModel) ChatStream(_ context.Context, _ string, req provider.ChatRequest, _ func(provider.Delta)) (*provider.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	usage := &provider.Usage{PromptTokens: 100, CompletionTokens: 10}
	user := req.Messages[1].Content.(string)
	if f.fail != nil {
		if err := f.fail(req.Messages[0].Content.(string), user); err != nil {
			return nil, err
		}
	}
	if user == testQuestion {
		return &provider.Result{Content: `{"ok": true}`, Usage: usage}, nil
	}
	if req.Messages[0].Content == writePrompt {
		f.writes++
		f.lastWrite = user
		if f.failWrite != "" && strings.Contains(user, f.failWrite) {
			return &provider.Result{Content: "Sorry.", Usage: usage}, nil
		}
		title := regexp.MustCompile(`headline="([^"]*)"`).FindStringSubmatch(user)[1]
		b, _ := json.Marshal(map[string]any{"title": title, "summary": []string{fmt.Sprintf("From %d articles.", strings.Count(user, "<article")), "More."}, "topics": []string{"news"}})
		return &provider.Result{Content: string(b), Usage: usage}, nil
	}
	if req.Messages[0].Content == pagePrompt {
		// Every passage with "NEWS" is a story, unless its link said that before.
		// Only a status is news each time.
		f.pages++
		f.lastPage = user
		if f.failPage {
			return &provider.Result{Content: "Nothing much.", Usage: usage}, nil
		}
		stories := []map[string]any{}
		for _, m := range newsRe.FindAllStringSubmatch(user, -1) {
			link := "0"
			if m[2] != "" {
				link = m[1]
			}
			if m[2] != "" && strings.Contains(m[4], "NEWS") && !strings.Contains(m[3], " | ") {
				continue
			}
			stories = append(stories, map[string]any{"headline": "New: " + strings.TrimSpace(strings.Split(m[3], ".")[0]), "passages": []string{m[1]}, "link": link})
		}
		b, _ := json.Marshal(map[string]any{"stories": stories})
		return &provider.Result{Content: string(b), Usage: usage}, nil
	}
	f.sorts++
	f.lastSort = user
	head, list, _ := strings.Cut(user, "Items:\n")
	var excludes []string
	for _, l := range strings.Split(head, "\n") {
		if t, ok := strings.CutPrefix(l, "- "); ok {
			excludes = append(excludes, t)
		}
	}
	out := map[string]any{}
	var excluded, ads []string
	stories := map[string][]string{}
	for _, m := range itemRe.FindAllStringSubmatch(list+"\n\n", -1) {
		n, text := m[1], m[2]
		switch {
		case f.omit != "" && strings.Contains(text, f.omit):
		case slices.ContainsFunc(excludes, func(e string) bool { return strings.Contains(text, e) }):
			excluded = append(excluded, n)
		case strings.Contains(text, "[ad]"):
			ads = append(ads, n)
		default:
			k := eventRe.FindString(text)
			if k == "" {
				k = n
			}
			stories[k] = append(stories[k], n)
		}
	}
	var groups [][]string
	for _, g := range stories {
		groups = append(groups, g)
	}
	out["stories"], out["excluded"], out["ads"] = groups, excluded, ads
	b, _ := json.Marshal(out)
	return &provider.Result{Content: string(b), Usage: usage}, nil
}

// site is a fake news site. Feeds are at /feed/<name>, articles anywhere.
type site struct {
	*httptest.Server
	mu    sync.Mutex
	feeds map[string][]string  // name → headlines, newest first
	times map[string]time.Time // headline → when it was published
	texts map[string]string    // headline → the feed\'s own text for it
	pages map[string]int       // path → status to answer with instead of an article
	html  map[string]string    // path → a page of its own
	etags bool                 // pages of their own say if they have changed
	pic   []byte               // every article's picture; small, as scaling big ones takes long under the race detector
	hits  map[string]int
}

const filler = "This is a long enough paragraph of article text for the reader to find, with several sentences in it. It goes on for a while, because short pages are taken for videos and galleries. "

func picture(w, h int) []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

func articlePage(published string) string {
	return `<html><head><meta property="article:published_time" content="` + published + `"></head><body><article><p>` + strings.Repeat(filler, 4) + `</p></article></body></html>`
}

func newSite(t *testing.T) *site {
	s := &site{feeds: map[string][]string{}, times: map[string]time.Time{}, texts: map[string]string{}, pages: map[string]int{}, html: map[string]string{}, hits: map[string]int{},
		pic: picture(minImageWidth, minImageHeight)}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.hits[r.URL.Path]++
		if code := s.pages[r.URL.Path]; code < 0 {
			panic(http.ErrAbortHandler) // hang up
		} else if code != 0 {
			w.WriteHeader(code)
			return
		}
		if h, ok := s.html[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "text/html")
			if etag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(h))); s.etags {
				w.Header().Set("ETag", etag)
				if r.Header.Get("If-None-Match") == etag {
					w.WriteHeader(http.StatusNotModified)
					return
				}
			}
			io.WriteString(w, h)
			return
		}
		if r.URL.Path == "/pic.png" {
			w.Write(s.pic)
			return
		}
		if name, ok := strings.CutPrefix(r.URL.Path, "/feed/"); ok {
			list, ok := s.feeds[name]
			if !ok {
				http.NotFound(w, r)
				return
			}
			etag := fmt.Sprintf(`"%d"`, len(strings.Join(list, "")))
			w.Header().Set("ETag", etag)
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Content-Type", "application/rss+xml")
			fmt.Fprintf(w, "<rss><channel><title>%s</title>", name)
			for _, h := range list {
				fmt.Fprintf(w, "<item><title>%s</title><link>%s/%s?utm_source=%s</link><pubDate>%s</pubDate><description>%s</description></item>", h, s.URL,
					strings.ReplaceAll(h, " ", "-"), name, s.times[h].Format(time.RFC1123Z), s.texts[h])
			}
			io.WriteString(w, "</channel></rss>")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<html><head><title>x</title><meta property="og:image" content="/pic.png"></head><body><article><h1>x</h1><p>%s</p><p>%s</p></article></body></html>`,
			strings.Repeat(filler, 3), strings.Repeat(filler, 3))
	}))
	t.Cleanup(s.Close)
	return s
}

// set publishes headlines, newest first. Each new one is a minute newer than
// everything before it.
func (s *site) set(feed string, headlines ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.feeds[feed] = headlines
	for _, h := range slices.Backward(headlines) {
		if s.times[h].IsZero() {
			s.times[h] = time.Now().Add(-5*time.Hour + time.Duration(len(s.times))*time.Minute)
		}
	}
}

func (s *site) page(path, body string) {
	s.mu.Lock()
	s.html[path] = body
	s.mu.Unlock()
}

func (s *site) answer(path string, code int) {
	s.mu.Lock()
	s.pages[path] = code
	s.mu.Unlock()
}

type rig struct {
	t *testing.T
	*Service
	model *fakeModel
	site  *site
}

func newRig(t *testing.T) *rig {
	t.Helper()
	ctx, dir := t.Context(), t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, _ := secrets.New(strings.Repeat("k", 32))
	enc, _ := box.Seal([]byte("key"))
	if err := st.SetProviderKey(ctx, "deepinfra", enc, "key"); err != nil {
		t.Fatal(err)
	}
	m := &fakeModel{}
	models, _ := m.ListModels(ctx, "")
	st.SyncModels(ctx, "deepinfra", models, true)
	on := true
	if err := st.UpdateModel(ctx, 1, store.ModelPatch{Enabled: &on}); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := &rig{t: t, model: m, site: newSite(t), Service: &Service{Store: st, Fetcher: fetch.NewInsecureForTests(), Log: log, ImagesDir: filepath.Join(dir, "images"),
		Chat: &chat.Service{Store: st, Providers: provider.NewRegistry(m), Secrets: box, Log: log}}}
	r.settings(func(s *store.SystemSettings) { s.LiveEnabled, s.LiveModelID = true, 1 })
	return r
}

func (r *rig) settings(change func(*store.SystemSettings)) {
	r.t.Helper()
	sys, err := r.Store.GetSystemSettings(r.t.Context())
	if err != nil {
		r.t.Fatal(err)
	}
	change(&sys)
	if err := r.Store.SetSystemSettings(r.t.Context(), sys); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) user(name string, feeds ...string) int64 {
	r.t.Helper()
	u, err := r.Store.CreateUser(r.t.Context(), name, "", "x", "user", false)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, f := range feeds {
		r.follow(u.ID, f)
	}
	return u.ID
}

func (r *rig) add(user int64, src store.NewLiveSource) {
	r.t.Helper()
	if err := r.Store.AddLiveSource(r.t.Context(), user, src); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) follow(user int64, feed string) {
	r.t.Helper()
	r.add(user, store.NewLiveSource{URL: r.site.URL + "/feed/" + feed, Title: feed})
}

func (r *rig) followPage(user int64, path string) {
	r.t.Helper()
	r.add(user, store.NewLiveSource{URL: r.site.URL + path, Title: path, Page: true})
}

// sources lists what a person follows, by title.
func (r *rig) sources(user int64) []*store.LiveSource {
	r.t.Helper()
	list, err := r.Store.LiveSourcesFor(r.t.Context(), user)
	if err != nil {
		r.t.Fatal(err)
	}
	return list
}

func (r *rig) run(manual bool) *store.LiveRun {
	r.t.Helper()
	r.refresh(r.t.Context(), manual)
	runs, err := r.Store.ListLiveRuns(r.t.Context(), 1)
	if err != nil || len(runs) != 1 || runs[0].FinishedAt == 0 {
		r.t.Fatalf("runs: %+v, %v", runs, err)
	}
	return runs[0]
}

// feed lists a person's entries, newest first, as "title/links".
func (r *rig) feed(user int64) []string {
	r.t.Helper()
	entries, err := r.Store.ListLiveEntries(r.t.Context(), user, 0, 100)
	if err != nil {
		r.t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		out = append(out, fmt.Sprintf("%s/%d", e.Title, len(e.Links)))
	}
	return out
}

func (r *rig) wantFeed(user int64, want ...string) {
	r.t.Helper()
	if got := r.feed(user); !slices.Equal(got, want) {
		r.t.Fatalf("feed = %q, want %q", got, want)
	}
}

func TestRefresh(t *testing.T) {
	r := newRig(t)
	r.site.pic = picture(1200, 600)
	r.site.set("wire", "Big event-storm damage", "Council meets")
	r.site.set("post", "Storm event-storm hits", "Man charged crime", "Buy this [ad]", "Council meets") // the last is the same article
	ann, bob := r.user("ann", "post", "wire"), r.user("bob", "wire")
	if _, err := r.Store.ChangeLiveExcludes(t.Context(), ann, []string{"crime"}, nil); err != nil {
		t.Fatal(err)
	}

	run := r.run(false)
	if run.Sources != 2 || run.Failed != 0 || run.Items != 6 || run.Entries != 4 || run.Error != "" {
		t.Errorf("run: %+v", run)
	}
	// Ann's two storm articles are one entry; the excluded story and the ad
	// are gone; the article in both feeds appears once.
	r.wantFeed(ann, "Storm event-storm hits/2", "Council meets/1")
	r.wantFeed(bob, "Big event-storm damage/1", "Council meets/1")
	entries, _ := r.Store.ListLiveEntries(t.Context(), ann, 0, 10)
	storm := entries[0]
	if storm.Summary != "From 2 articles.\n\nMore." || !storm.HasImage || storm.Links[0].Source != "post" || !strings.HasPrefix(storm.Links[0].URL, r.site.URL) {
		t.Errorf("storm: %+v", storm)
	}
	f, err := os.Open(filepath.Join(r.ImagesDir, storm.Image))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if cfg, kind, err := image.DecodeConfig(f); err != nil || kind != "jpeg" || cfg.Width != imageWidth || cfg.Height != 480 {
		t.Errorf("picture: %v %s %v", cfg, kind, err)
	}
	if h := r.site.hits["/feed/wire"]; h != 1 {
		t.Errorf("a feed with two followers was read %d times", h)
	}
	usage, _ := r.Store.UsageBetween(t.Context(), 0, store.Now()+1)
	if len(usage) != 2 || !usage[0].Live || usage[0].CostCents <= 0 {
		t.Errorf("usage: %+v", usage)
	}

	// Nothing new: no model calls, no repeats.
	calls := r.model.sorts + r.model.writes
	if run := r.run(false); run.Items != 0 || run.Entries != 0 || r.model.sorts+r.model.writes != calls {
		t.Errorf("idle run: %+v, %d calls", run, r.model.sorts+r.model.writes-calls)
	}
	// A new article on an old story is a new entry, on top.
	r.site.set("wire", "Later event-storm news", "Big event-storm damage", "Council meets")
	r.run(false)
	r.wantFeed(ann, "Later event-storm news/1", "Storm event-storm hits/2", "Council meets/1")
}

func TestSameStoryIsWrittenOnce(t *testing.T) {
	r := newRig(t)
	r.site.set("wire", "One", "Two")
	ann, bob := r.user("ann", "wire"), r.user("bob", "wire")
	r.run(false)
	r.wantFeed(ann, "One/1", "Two/1")
	r.wantFeed(bob, "One/1", "Two/1")
	if r.model.writes != 2 || r.model.sorts != 2 {
		t.Errorf("%d writes, %d sorts", r.model.writes, r.model.sorts)
	}
}

// Different feeds of a site link to the same articles.
func TestSameArticleInTwoFeeds(t *testing.T) {
	r := newRig(t)
	r.site.set("main", "One")
	r.site.set("politics", "One")
	ann, bob := r.user("ann", "main"), r.user("bob", "politics")
	r.run(false)
	r.wantFeed(ann, "One/1")
	r.wantFeed(bob, "One/1")
	if n := r.site.hits["/One"]; n != 1 || r.model.writes != 1 {
		t.Errorf("read %d times, written %d times", n, r.model.writes)
	}
}

func TestItemCap(t *testing.T) {
	r := newRig(t)
	r.settings(func(s *store.SystemSettings) { s.LiveItemCap = 2 })
	r.site.set("wire", "A", "B", "C", "D")
	ann := r.user("ann", "wire")
	r.run(false)
	r.wantFeed(ann, "A/1", "B/1")
	// The rest are skipped for good, not queued.
	r.site.set("wire", "New", "A", "B", "C", "D")
	r.run(false)
	r.wantFeed(ann, "New/1", "A/1", "B/1")
	// Someone who follows it later gets the newest ones too, though the feed
	// itself hasn't changed since.
	bob := r.user("bob", "wire")
	r.run(false)
	r.wantFeed(bob, "New/1", "A/1")
	r.run(false)
	r.wantFeed(bob, "New/1", "A/1")
}

// A story that's over the limit of one feed can still come from another.
func TestItemCapWithTwoFeeds(t *testing.T) {
	r := newRig(t)
	r.settings(func(s *store.SystemSettings) { s.LiveItemCap = 2 })
	r.site.set("main", "A", "B", "Moon", "Mars", "Sun", "C")
	r.site.set("science", "Moon", "Mars", "Sun")
	// The stories of the feed that's read first come first.
	r.user("bob", "main")
	r.run(false)
	ann := r.user("ann", "main", "science")
	r.run(false)
	r.wantFeed(ann, "A/1", "B/1", "Moon/1", "Mars/1")
	// What neither had room for is skipped for good.
	r.run(false)
	r.wantFeed(ann, "A/1", "B/1", "Moon/1", "Mars/1")
}

func TestUnreadableArticles(t *testing.T) {
	r := newRig(t)
	r.site.set("wire", "Fine", "Blocked", "Paid", "Video", "Flaky")
	r.site.answer("/Blocked", 403)
	r.site.html["/Paid"] = `<html><script type="application/ld+json">{"isAccessibleForFree": false}</script><article><p>` + strings.Repeat(filler, 4) + `</p></article></html>`
	r.site.html["/Video"] = `<html><body><p>Watch this.</p></body></html>`
	r.site.answer("/Flaky", 503)
	ann := r.user("ann", "wire")
	r.run(false)
	r.wantFeed(ann, "Fine/1")
	// Only the temporary failure is tried again.
	r.site.answer("/Blocked", 0)
	r.site.answer("/Flaky", 0)
	r.run(false)
	r.wantFeed(ann, "Flaky/1", "Fine/1")
	if r.site.hits["/Blocked"] != 1 || r.site.hits["/Flaky"] != 2 {
		t.Errorf("hits: %v", r.site.hits)
	}
	// The feed's own text stands in for an article that doesn't load, but not
	// for one that's behind a paywall.
	r.site.texts["Down"], r.site.texts["Walled"] = strings.Repeat(filler, 3), strings.Repeat(filler, 3)
	r.site.answer("/Down", 503)
	r.site.answer("/Walled", 402)
	r.site.set("wire", "Down", "Walled")
	r.run(false)
	r.wantFeed(ann, "Down/1", "Flaky/1", "Fine/1")
	// One that keeps failing is given up on.
	r.site.set("wire", "Dead")
	r.site.answer("/Dead", 500)
	for range 5 {
		r.run(false)
	}
	if r.site.hits["/Dead"] != maxTries {
		t.Errorf("a dead link was tried %d times", r.site.hits["/Dead"])
	}
}

func TestModelTrouble(t *testing.T) {
	r := newRig(t)
	r.site.set("wire", "One", "Two", "Three")
	ann := r.user("ann", "wire")

	// One bad entry, and one item the model overlooks, don't hold up the rest.
	r.model.failWrite, r.model.omit = "Two", "Three"
	if run := r.run(false); run.Entries != 1 || run.Error != "" {
		t.Fatalf("run: %+v", run)
	}
	r.wantFeed(ann, "One/1")
	// They come in the next refresh.
	r.model.failWrite, r.model.omit = "", ""
	r.run(false)
	r.wantFeed(ann, "Two/1", "Three/1", "One/1")

	// With the model down, the refresh says so and stops; nothing is lost.
	r.site.set("wire", "Four", "Five")
	r.model.err = &provider.APIError{Status: 402, Message: "out of credit"}
	if run := r.run(false); !strings.Contains(run.Error, "out of credit") {
		t.Errorf("run: %+v", run)
	}
	r.model.err = nil
	r.run(false)
	r.wantFeed(ann, "Four/1", "Five/1", "Two/1", "Three/1", "One/1")
}

// numbered makes up headlines.
func numbered(name string, n int) (out []string) {
	for i := range n {
		out = append(out, fmt.Sprintf("%s %d", name, i+1))
	}
	return out
}

// Providers refuse some texts. That's about one story, not about the model.
func TestRefusedStories(t *testing.T) {
	for _, status := range []int{400, 403} {
		for name, refuses := range map[string]func(system string) bool{
			"writing": func(system string) bool { return system == writePrompt },
			"sorting": func(system string) bool { return system == sortPrompt },
		} {
			r := newRig(t)
			r.model.fail = func(system, user string) error {
				if refuses(system) && strings.Contains(user, "Flagged") {
					return &provider.APIError{Status: status, Message: "flagged by moderation"}
				}
				return nil
			}
			r.settings(func(s *store.SystemSettings) { s.LiveItemCap = 50 })
			list := numbered("Story", 25)
			r.site.set("wire", slices.Insert(slices.Clone(list), 17, "Flagged")...)
			r.site.set("sports", "Match")
			ann, bob := r.user("ann", "wire"), r.user("bob", "sports")
			run := r.run(false)
			if got := r.feed(ann); len(got) != len(list) || slices.Contains(got, "Flagged/1") || run.Error != "" {
				t.Fatalf("%d while %s: ann has %d stories of %d, error %q", status, name, len(got), len(list), run.Error)
			}
			r.wantFeed(bob, "Match/1")

			// It's tried again, but not forever. If there's nothing else, that's
			// worth telling the admin.
			if run := r.run(false); !strings.Contains(run.Error, "flagged by moderation") {
				t.Errorf("%d while %s, nothing else to do: %q", status, name, run.Error)
			}
			r.run(false)
			calls := r.model.calls
			if run := r.run(false); r.model.calls != calls || run.Error != "" {
				t.Errorf("%d while %s, after %d refreshes: %d more calls, %q", status, name, maxTries, r.model.calls-calls, run.Error)
			}
		}
	}
	// People who follow the same things don't each pay for the same failure.
	var calls [2]int
	for i, names := range [][]string{{"ann"}, {"ann", "bob", "cat"}} {
		r := newRig(t)
		r.model.failWrite = "Flagged"
		r.site.set("wire", "Flagged", "Story")
		for _, name := range names {
			r.user(name, "wire")
		}
		r.run(false)
		calls[i] = r.model.writes
	}
	if calls[0] != calls[1] {
		t.Errorf("%d requests to write for one person, %d for three", calls[0], calls[1])
	}
	// A story with several articles can do without one of them.
	r := newRig(t)
	r.model.fail = func(system, user string) error {
		if system == writePrompt && strings.Contains(user, "Flagged") {
			return &provider.APIError{Status: 403, Message: "flagged by moderation"}
		}
		return nil
	}
	r.site.set("wire", "Big event-storm", "Flagged event-storm")
	ann := r.user("ann", "wire")
	r.run(false)
	r.wantFeed(ann, "Big event-storm/2")
}

// A provider that's busy for a moment doesn't cost anyone their news.
func TestBriefTrouble(t *testing.T) {
	for _, err := range []error{&provider.APIError{Status: 503, Message: "busy"}, &provider.APIError{Status: 429, Message: "slow down"},
		&provider.APIError{Status: 200, Message: "stopped in the middle"}, io.ErrUnexpectedEOF} {
		r := newRig(t)
		failed := 0
		r.model.fail = func(system, _ string) error {
			if system == writePrompt && failed < 3 {
				failed++
				return err
			}
			return nil
		}
		var users []int64
		for _, name := range []string{"ann", "bob", "cat"} {
			r.site.set(name, numbered(name, 8)...)
			users = append(users, r.user(name, name))
		}
		run := r.run(false)
		for _, u := range users {
			if n := len(r.feed(u)); n != 8 || run.Error != "" {
				t.Errorf("%v: %d of 8 stories, error %q", err, n, run.Error)
			}
		}
	}
}

// If the model is down, the refresh stops soon and says why. Nobody's sources
// or stories get the blame.
func TestModelDown(t *testing.T) {
	for _, err := range []error{&provider.APIError{Status: 503, Message: "out of order"}, &provider.APIError{Status: 402, Message: "out of order"},
		&provider.APIError{Status: 404, Message: "out of order"}, errors.New("out of order")} {
		r := newRig(t)
		r.site.html["/town"] = "<html><body><p>" + strings.Repeat(filler, 2) + "</p><p>NEWS the bridge is closed.</p></body></html>"
		ann := r.user("ann")
		r.followPage(ann, "/town")
		r.model.err = err
		for range maxTries + 1 {
			if run := r.run(false); !strings.Contains(run.Error, "can't be used right now") || !strings.Contains(run.Error, "out of order") || run.Failed != 0 {
				t.Fatalf("%v: %+v", err, run)
			}
		}
		if s := r.sources(ann)[0]; s.Error != "" || s.RetryAt != 0 {
			t.Errorf("%v: the page is blamed: %+v", err, s)
		}
		// It goes down in the middle of writing many stories.
		r.model.err = nil
		r.model.fail = func(system, user string) error {
			if system == writePrompt || user == testQuestion {
				return err
			}
			return nil
		}
		r.site.set("wire", numbered("Story", 12)...)
		r.follow(ann, "wire")
		for range maxTries + 1 {
			before := r.model.calls
			if run := r.run(false); !strings.Contains(run.Error, "out of order") || r.model.calls-before > 40 {
				t.Fatalf("%v, while writing: %d calls, %+v", err, r.model.calls-before, run)
			}
		}
		r.model.fail = nil
		if run := r.run(false); run.Error != "" || len(r.feed(ann)) != 13 {
			t.Errorf("%v: %d stories after it was over, %+v", err, len(r.feed(ann)), run)
		}
	}
}

// A model that only answers nonsense is reported too, and isn't asked forever.
func TestUselessModel(t *testing.T) {
	r := newRig(t)
	r.model.failWrite = "Story"
	r.site.set("wire", numbered("Story", 5)...)
	ann := r.user("ann", "wire")
	if run := r.run(false); !strings.Contains(run.Error, "couldn't deal with: 5") || !strings.Contains(run.Error, "format") {
		t.Errorf("run: %+v", run)
	}
	for range maxTries {
		r.run(false)
	}
	calls := r.model.calls
	if r.run(false); r.model.calls != calls {
		t.Errorf("still asked %d times", r.model.calls-calls)
	}
	// New stories get their chance.
	r.model.failWrite = ""
	r.site.set("wire", "Fresh", "Story 1")
	r.run(false)
	r.wantFeed(ann, "Fresh/1")
}

func TestBrokenSourceBacksOff(t *testing.T) {
	r := newRig(t)
	r.site.set("wire", "One")
	r.site.set("post", "Other")
	ann, bob := r.user("ann", "wire", "post"), r.user("bob", "post")
	r.site.answer("/feed/wire", 403)
	wire := func() *store.LiveSource { return r.sources(ann)[1] } // by title: post, wire
	if run := r.run(false); run.Failed != 1 || run.Sources != 2 {
		t.Errorf("run: %+v", run)
	}
	r.wantFeed(ann, "Other/1") // the other source still works
	r.wantFeed(bob, "Other/1")
	if s := wire(); !strings.Contains(s.Error, "subscription") || s.RetryAt != 0 {
		t.Errorf("after one failure: %+v", s)
	}
	r.run(false) // the next refresh tries again, then it waits longer
	if s := wire(); s.RetryAt < store.Now()+3*3_600_000 {
		t.Errorf("after two failures: %+v", s)
	}
	r.run(false)
	if h := r.site.hits["/feed/wire"]; h != 2 {
		t.Errorf("tried %d times", h)
	}
	// Run now ignores the wait, and a success clears the error.
	r.site.answer("/feed/wire", 0)
	r.run(true)
	r.wantFeed(ann, "One/1", "Other/1")
	if s := wire(); s.Error != "" || s.RetryAt != 0 || s.Failures != 0 {
		t.Errorf("after recovering: %+v", s)
	}
}

// Some sites start to test for human visitors, with a page instead of an error.
func TestWebPageInsteadOfFeed(t *testing.T) {
	r := newRig(t)
	r.site.set("wire", "One")
	ann := r.user("ann", "wire")
	r.run(false)
	r.site.page("/feed/wire", "<html><head><title>Verifying Device</title></head><body>Please wait</body></html>")
	if run := r.run(false); run.Failed != 1 {
		t.Errorf("run: %+v", run)
	}
	if s := r.sources(ann)[0]; !strings.Contains(s.Error, "blocking automated readers") {
		t.Errorf("source: %+v", s)
	}
	r.wantFeed(ann, "One/1")
	r.site.mu.Lock()
	delete(r.site.html, "/feed/wire")
	r.site.mu.Unlock()
	r.site.set("wire", "Two", "One")
	r.run(false)
	r.wantFeed(ann, "Two/1", "One/1")
}

// In some feeds, every item links to the same page. They're stories of their
// own all the same, told by the feed and not by everything on that page.
func TestFeedWithOneLink(t *testing.T) {
	r := newRig(t)
	alerts := func(from, to int) {
		var b strings.Builder
		for i := to; i >= from; i-- {
			fmt.Fprintf(&b, `<item><title>Line %d is late</title><link>/alerts</link><description>Line %d has a delay.</description></item>`, i, i)
		}
		r.site.page("/alerts.xml", "<rss><channel><title>Alerts</title><link>/</link>"+b.String()+"</channel></rss>")
	}
	r.site.page("/alerts", "<html><body><article><p>"+strings.Repeat(filler, 4)+"Everything about every line.</p></article></body></html>")
	ann := r.user("ann")
	r.add(ann, store.NewLiveSource{URL: r.site.URL + "/alerts.xml", Title: "Alerts"})
	alerts(1, 3)
	r.run(false)
	if got := r.feed(ann); len(got) != 3 {
		t.Fatalf("feed = %q", got)
	}
	if !strings.Contains(r.model.lastWrite, "has a delay.") || strings.Contains(r.model.lastWrite, "every line") || r.site.hits["/alerts"] != 0 {
		t.Errorf("written from:\n%s", r.model.lastWrite)
	}
	alerts(2, 6)
	r.run(false)
	if got := r.feed(ann); len(got) != 6 {
		t.Errorf("feed = %q", got)
	}
	r.run(false)
	if got := r.feed(ann); len(got) != 6 {
		t.Errorf("the same feed again: %q", got)
	}
}

// Without a text, such an item's title is all there is to go by.
func TestFeedWithOneLinkAndNoText(t *testing.T) {
	r := newRig(t)
	feed := func(items ...string) {
		body := "<rss><channel><title>Alerts</title><link>/</link>"
		for _, it := range items {
			link, title, _ := strings.Cut(it, " ")
			body += "<item><title>" + title + "</title><link>" + link + "</link></item>"
		}
		r.site.page("/alerts.xml", body+"</channel></rss>")
	}
	for _, path := range []string{"/", "/alerts", "/notes"} {
		r.site.page(path, "<html><body><article><p>"+strings.Repeat(filler, 4)+"Everything on "+path+".</p></article></body></html>")
	}
	ann := r.user("ann")
	r.add(ann, store.NewLiveSource{URL: r.site.URL + "/alerts.xml", Title: "Alerts"})
	feed("/alerts Line 2 is late", "/alerts Line 1 is late")
	r.run(false)
	if got := r.feed(ann); len(got) != 2 || strings.Contains(r.model.lastWrite, "Everything on") {
		t.Errorf("feed = %q, written from:\n%s", got, r.model.lastWrite)
	}
	// Also if the feed lists one at a time, or links to the site itself.
	for _, it := range []string{"/alerts Line 3 is late", "/ Line 4 is late"} {
		feed(it)
		r.run(false)
		if _, title, _ := strings.Cut(it, " "); !strings.Contains(r.model.lastWrite, "\n"+title+"\n") {
			t.Errorf("%s was written from:\n%s", it, r.model.lastWrite)
		}
	}
	if n := r.site.hits["/alerts"] + r.site.hits["/"]; n != 0 {
		t.Errorf("read the shared pages %d times", n)
	}
	// Links to different spots on a page aren't the same: there, the page may
	// say what the title doesn't.
	feed("/notes#dec-24 December 24", "/notes#dec-23 December 23")
	r.run(false)
	if len(r.feed(ann)) != 6 || !strings.Contains(r.model.lastWrite, "Everything on /notes.") {
		t.Errorf("feed = %q, written from:\n%s", r.feed(ann), r.model.lastWrite)
	}
}

func TestLargeFeed(t *testing.T) {
	r := newRig(t)
	r.site.texts["Big"] = strings.Repeat(filler, 8<<20/len(filler))
	r.site.set("wire", "Big", "Small")
	ann := r.user("ann", "wire")
	if run := r.run(false); run.Failed != 0 {
		t.Errorf("run: %+v, %q", run, r.sources(ann)[0].Error)
	}
	r.wantFeed(ann, "Big/1", "Small/1")
	// It's also found from the site's address.
	r.site.page("/", `<html><head><link rel="alternate" type="application/rss+xml" href="/feed/wire"></head><body><p>`+strings.Repeat(filler, 4)+`</p></body></html>`)
	if list, err := r.Probe(t.Context(), r.site.URL); err != nil || len(list) != 1 || list[0].URL != r.site.URL+"/feed/wire" || list[0].Page {
		t.Errorf("probe: %+v, %v", list, err)
	}
}

// Articles name their charset in the same places as other pages, and get it
// wrong as often.
func TestArticleEncoding(t *testing.T) {
	const quote = "It isn’t final — “not yet”, the mayor said. "
	for _, c := range []struct{ name, contentType, body, want string }{
		{"UTF-8", "text/html; charset=utf-8", quote, quote},
		{"a stray byte", "text/html; charset=utf-8", quote + "\xe9 ", quote},
		{"only in the header", "text/html; charset=windows-1251", "\xcc\xfd\xf0 \xf1\xea\xe0\xe7\xe0\xeb. ", "Мэр сказал. "},
		{"wrong in the header", "text/html; charset=utf-8", "The caf\xe9 isn\x92t open. ", "The café isn’t open. "},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", c.contentType)
			io.WriteString(w, "<html><head><title>x</title></head><body><article><p>"+strings.Repeat(c.body, 10)+"</p><p>"+strings.Repeat(filler, 4)+"</p></article></body></html>")
		}))
		a, err := readArticle(t.Context(), fetch.NewInsecureForTests(), srv.URL)
		srv.Close()
		if err != nil || !strings.HasPrefix(a.Text, strings.TrimSpace(c.want)) {
			t.Errorf("%s: %.120q, %v", c.name, a.Text, err)
		}
	}
}

// One article's date must not take the server down.
func TestUnreadableDate(t *testing.T) {
	r := newRig(t)
	r.site.set("wire", "Fine", "Odd")
	for _, date := range []string{"2026-12-24 10:05:03.0000000000", "2026-12-24T10:05:03.1234567890"} {
		r.site.page("/Odd", articlePage(date))
		a, err := readArticle(t.Context(), r.Fetcher, r.site.URL+"/Odd")
		if err != nil || len(a.Text) < minArticleChars || !a.Published.IsZero() {
			t.Errorf("%s: %+v, %v", date, a, err)
		}
	}
	if _, err := r.Probe(t.Context(), r.site.URL+"/feed/wire"); err != nil {
		t.Error(err)
	}
	ann := r.user("ann", "wire")
	r.run(false)
	r.wantFeed(ann, "Fine/1", "Odd/1")
	// Whatever else the libraries panic on is an error like any other.
	err := func() (err error) {
		defer noPanic(&err, errNoText)
		panic("no")
	}()
	if err != errNoText {
		t.Errorf("a panic became %v", err)
	}
}

// Someone removes a source while it's being read. Nobody gets its stories.
func TestSourceRemovedWhileRead(t *testing.T) {
	r := newRig(t)
	reading, removed := make(chan bool), make(chan bool)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reading <- true
		<-removed
		io.WriteString(w, `<rss><channel><title>Support group</title><item><title>Private</title><link>/a</link></item></channel></rss>`)
	}))
	defer srv.Close()
	r.site.set("sports", "Match")
	ann, bob := r.user("ann"), r.user("bob")
	r.add(ann, store.NewLiveSource{URL: srv.URL, Title: "Support group"})
	go func() {
		<-reading
		r.Store.UnfollowLiveSource(context.Background(), ann, 1)
		r.Store.AddLiveSource(context.Background(), bob, store.NewLiveSource{URL: r.site.URL + "/feed/sports", Title: "sports"})
		close(removed)
	}()
	if run := r.run(false); run.Failed != 0 || run.Items != 0 || run.Error != "" {
		t.Errorf("run: %+v", run)
	}
	r.wantFeed(bob)
	r.run(false)
	r.wantFeed(bob, "Match/1")
}

// Admins can read the server's log, but not what people follow.
func TestLogKeepsSourcesPrivate(t *testing.T) {
	r := newRig(t)
	var log bytes.Buffer
	r.Log = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	closed := httptest.NewServer(nil)
	closed.Close()
	r.site.set("wire", "One")
	r.site.answer("/One", -1)
	r.site.answer("/feed/hangs-up", -1)
	r.site.answer("/feed/forbidden", 403)
	r.site.page("/feed/web-page", "<html><body>Private</body></html>")
	ann := r.user("ann", "wire", "hangs-up", "forbidden", "web-page")
	for _, u := range []string{closed.URL + "/private", "https://private-group.invalid/feed", "https://127.0.0.1:1/private"} {
		r.add(ann, store.NewLiveSource{URL: u, Title: "Private"})
	}
	if run := r.run(false); run.Failed != 6 {
		t.Errorf("run: %+v", run)
	}
	for _, private := range []string{"127.0.0.1", "private", "Private", "hangs-up", "forbidden\"", "web-page", "One"} {
		if strings.Contains(log.String(), private) {
			t.Errorf("the log has %q:\n%s", private, log.String())
		}
	}
	if n := strings.Count(log.String(), "source failed"); n != 6 {
		t.Errorf("%d failures in the log:\n%s", n, log.String())
	}
	// Certificates name the site they're for.
	secure := httptest.NewTLSServer(http.NotFoundHandler())
	defer secure.Close()
	_, err := http.Get(secure.URL)
	timeout := &url.Error{Op: "Get", URL: "https://private.example", Err: context.DeadlineExceeded}
	odd := fmt.Errorf("https://private.example: %w", &json.SyntaxError{})
	for err, want := range map[error]string{err: "certificate", timeout: "too long", odd: "*json.SyntaxError", fmt.Errorf("x: %w", errPageEmpty): errPageEmpty.Error()} {
		if got := withoutAddress(err); !strings.Contains(got, want) || strings.Contains(got, "private") || strings.Contains(got, "127.0.0.1") {
			t.Errorf("%v is logged as %q", err, got)
		}
	}
}

func TestOnlyFollowedSourcesAreRead(t *testing.T) {
	r := newRig(t)
	r.site.set("wire", "One")
	r.site.set("quiet", "Two")
	if err := r.Store.SuggestLiveSource(t.Context(), store.NewLiveSource{URL: r.site.URL + "/feed/quiet", Title: "quiet"}); err != nil {
		t.Fatal(err)
	}
	ann := r.user("ann", "wire")
	off := true
	r.Store.UpdateUser(t.Context(), ann, store.UserPatch{Disabled: &off})
	if run := r.run(false); run.Sources != 0 || len(r.site.hits) != 0 {
		t.Errorf("run: %+v, hits %v", run, r.site.hits)
	}
}

func TestTick(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	runs := func() int {
		list, _ := r.Store.ListLiveRuns(ctx, 50)
		return len(list)
	}
	tick := func(at time.Time, want int) {
		t.Helper()
		if err := r.tick(ctx, at); err != nil {
			t.Fatal(err)
		}
		if n := runs(); n != want {
			t.Fatalf("at %v: %d runs, want %d", at, n, want)
		}
	}
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, time.Local) }
	r.settings(func(s *store.SystemSettings) { s.LiveEnabled = false })
	tick(at(20, 9, 0), 0)
	r.settings(func(s *store.SystemSettings) { s.LiveEnabled = true })
	tick(at(20, 9, 30), 0)  // turned on: waits for the next slot
	tick(at(20, 10, 0), 1)  // due
	tick(at(20, 10, 1), 1)  // done
	tick(at(20, 12, 5), 2)  // a bit late is fine
	tick(at(23, 3, 0), 2)   // days of downtime, but it's the quiet hours
	tick(at(23, 6, 0), 3)   // one catch-up
	tick(at(23, 6, 1), 3)   // not one per missed slot
	tick(at(22, 12, 30), 4) // the clock was set back: carry on from there
	if !r.begin() {
		t.Fatal("not idle")
	}
	tick(at(23, 14, 0), 4) // one is running
	if err := r.RunNow(ctx); !errors.Is(err, ErrRunning) {
		t.Errorf("RunNow while running: %v", err)
	}
	r.end()
	tick(at(23, 14, 1), 5) // due as soon as that ended
	r.settings(func(s *store.SystemSettings) { s.LiveModelID = 0 })
	tick(at(23, 16, 0), 5) // paused
	if err := r.RunNow(ctx); !errors.Is(err, ErrNoModel) {
		t.Errorf("RunNow without a model: %v", err)
	}
	if st, _ := r.Status(ctx); st.Paused == "" || st.NextRun != 0 {
		t.Errorf("status: %+v", st)
	}
}

// Stopping the server mid-refresh keeps finished work and loses nothing.
func TestShutdownKeepsWork(t *testing.T) {
	r := newRig(t)
	r.site.set("wire", "One", "Two")
	ann := r.user("ann", "wire")
	if err := r.Store.SetLiveSlot(t.Context(), store.Now()); err != nil { // or it starts one by itself
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	r.Start(ctx)
	if err := r.RunNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	cancel()
	wait, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	r.Wait(wait)
	if wait.Err() != nil {
		t.Fatal("refresh didn't stop")
	}
	r.run(false)
	r.wantFeed(ann, "One/1", "Two/1")
}

func TestProbe(t *testing.T) {
	r := newRig(t)
	s := r.site
	probe := func(path string) ([]Preview, string) {
		list, err := r.Probe(t.Context(), s.URL+path)
		var refused *RefusedError
		if err != nil && !errors.As(err, &refused) {
			t.Fatalf("%s: %v", path, err)
		}
		if refused != nil {
			return nil, refused.Reason
		}
		return list, ""
	}
	para := "<p>" + strings.Repeat(filler, 4) + "</p>"
	s.set("main", "One", "Two", "Three", "Four")
	s.set("politics", "Vote")
	s.html["/"] = `<html><head><link rel="alternate" type="application/rss+xml" title="Main" href="/feed/main">
		<link rel="alternate" type="application/rss+xml" title="Comments Feed" href="/feed/comments">
		<link rel="alternate" type="application/atom+xml" href="/feed/politics"></head><body>` + para + `</body></html>`

	// The feed itself, and a site that advertises two.
	if list, why := probe("/feed/main"); len(list) != 1 || list[0].Title != "main" || len(list[0].Items) != 3 || list[0].Mixed {
		t.Errorf("feed: %+v %s", list, why)
	}
	if list, why := probe("/"); len(list) != 2 || list[1].URL != s.URL+"/feed/politics" {
		t.Errorf("site: %+v %s", list, why)
	}
	if s.hits["/feed/comments"] != 0 {
		t.Error("tried the comments feed")
	}
	// Refused only if none of the articles can be read.
	s.answer("/One", 403)
	s.answer("/Two", 401)
	if list, why := probe("/feed/main"); len(list) != 1 || !list[0].Mixed {
		t.Errorf("mixed: %+v %s", list, why)
	}
	s.answer("/Three", 402)
	if _, why := probe("/feed/main"); why != refusedLocked {
		t.Errorf("locked: %q", why)
	}
	// One of two feeds being locked doesn't matter.
	if list, _ := probe("/"); len(list) != 1 || list[0].Title != "politics" {
		t.Errorf("one locked: %+v", list)
	}

	// No feed advertised, but there's one in a usual place. Without that, the
	// page itself is offered.
	s.feeds["main"], s.feeds["politics"] = nil, nil
	s.html["/blog"] = "<html><head><title>My blog</title></head><body>" + para + `<a href="/x">x</a></body></html>`
	if list, why := probe("/blog"); len(list) != 1 || !list[0].Page || list[0].Title != "My blog" || list[0].URL != s.URL+"/blog" || len(list[0].Items) != 1 {
		t.Errorf("no feed: %+v %s", list, why)
	}
	s.html["/feed.xml"] = `<rss><channel><title>Hidden</title><item><title>x</title><link>/x</link></item></channel></rss>`
	if list, why := probe("/blog"); len(list) != 1 || list[0].Title != "Hidden" {
		t.Errorf("common place: %+v %s", list, why)
	}
	delete(s.html, "/feed.xml")

	s.html["/app"] = `<html><body><div id="root"></div><script>` + strings.Repeat("code();", 500) + `</script></body></html>`
	if _, why := probe("/app"); why != refusedBrowser {
		t.Errorf("app: %q", why)
	}
	s.answer("/walled", 403)
	if _, why := probe("/walled"); why != refusedLocked {
		t.Errorf("walled: %q", why)
	}
	s.answer("/gone", 404)
	if _, why := probe("/gone"); !strings.Contains(why, "no page") {
		t.Errorf("gone: %q", why)
	}
	s.html["/feed/empty"] = `<rss><channel><title>Empty</title></channel></rss>`
	if _, why := probe("/feed/empty"); !strings.Contains(why, "no stories") {
		t.Errorf("empty: %q", why)
	}
	// It has a feed, but we aren't let in; nor to the articles on the page.
	links := ""
	for _, n := range []string{"one", "two", "three", "four", "five"} {
		links += `<h3><a href="/locked-` + n + `">A long headline about number ` + n + `</a></h3>`
		s.answer("/locked-"+n, 403)
	}
	s.html["/guarded"] = `<link rel="alternate" type="application/rss+xml" href="/guarded/rss">` + para + links
	s.answer("/guarded/rss", 403)
	if _, why := probe("/guarded"); why != refusedLocked {
		t.Errorf("guarded: %q", why)
	}
	// One readable article is enough, with or without the feed.
	s.answer("/locked-one", 0)
	if list, why := probe("/guarded"); len(list) != 1 || !list[0].Page || !list[0].Mixed || len(list[0].Items) != 1 || !strings.HasSuffix(list[0].Items[0].Title, "one") {
		t.Errorf("guarded page: %+v %s", list, why)
	}
	s.html["/members"] = `<script type="application/ld+json">{"isAccessibleForFree": false}</script>` + para
	if _, why := probe("/members"); why != refusedLocked {
		t.Errorf("members: %q", why)
	}
	s.html["/menu"] = strings.Repeat(`<p><a href="/a">Some section of the site</a></p>`, 30) + strings.Repeat("<p>Menu</p>", 60)
	if _, why := probe("/menu"); why != refusedNoFeed {
		t.Errorf("menu: %q", why)
	}
	// A site that doesn't answer isn't searched for feeds.
	s.answer("/broken", -1)
	if _, why := probe("/broken"); why != refusedLater {
		t.Errorf("broken: %q", why)
	}
	// The real fetcher never reaches into the home network.
	r.Fetcher = fetch.New()
	for _, u := range []string{s.URL, "192.168.1.1", "http://searxng:8080/"} {
		if _, err := r.Probe(t.Context(), u); err == nil || !strings.Contains(err.Error(), "your own network") {
			t.Errorf("%s: %v", u, err)
		}
	}
}

// What's added is what was picked, also if the preview has to be made again.
func TestConfirm(t *testing.T) {
	r := newRig(t)
	r.site.set("main", "One")
	r.site.set("politics", "Vote")
	head := func(feeds ...string) string {
		links := ""
		for _, f := range feeds {
			links += `<link rel="alternate" type="application/rss+xml" href="` + f + `">`
		}
		return "<html><head>" + links + "</head><body><p>" + strings.Repeat(filler, 4) + "</p></body></html>"
	}
	r.site.page("/", head("/feed/main", "/feed/politics"))
	list, err := r.Probe(t.Context(), r.site.URL+"/")
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v, %v", list, err)
	}
	picked := list[1].URL
	for _, restarted := range []bool{false, true} {
		if restarted {
			r.probed = nil
		}
		if p, err := r.Confirm(t.Context(), picked); err != nil || p.URL != picked || p.Title != "politics" {
			t.Errorf("restarted %v: %+v, %v", restarted, p, err)
		}
	}
	// An address that leads to another feed by now isn't what was picked.
	moved := httptest.NewServer(http.RedirectHandler(r.site.URL+"/feed/main", http.StatusFound))
	defer moved.Close()
	var refused *RefusedError
	if p, err := r.Confirm(t.Context(), moved.URL+"/politics"); !errors.As(err, &refused) || !strings.Contains(refused.Reason, "changed") {
		t.Errorf("another feed: %+v, %v", p, err)
	}
}

// Many sites don't advertise their feeds in the way feed readers expect.
func TestProbeFindsHiddenFeeds(t *testing.T) {
	r := newRig(t)
	s := r.site
	urls := func(path string) (out []string) {
		list, err := r.Probe(t.Context(), s.URL+path)
		if err != nil {
			return []string{err.Error()}
		}
		for _, p := range list {
			out = append(out, strings.TrimPrefix(p.URL, s.URL)+" "+p.Title)
		}
		return out
	}
	want := func(path string, want ...string) {
		t.Helper()
		if got := urls(path); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", path, got, want)
		}
	}
	rss := func(title string, stories ...string) string {
		for i, h := range stories {
			stories[i] = "<item><title>" + h + "</title><link>/" + h + "</link></item>"
		}
		return "<rss><channel><title>" + title + "</title>" + strings.Join(stories, "") + "</channel></rss>"
	}
	atom := func(title, story string) string {
		return `<feed xmlns="http://www.w3.org/2005/Atom"><title>` + title + `</title><entry><title>x</title><link href="/` + story + `"/></entry></feed>`
	}
	para := "<p>" + strings.Repeat(filler, 4) + "</p>"

	// A link to a page that lists the feeds, among them an Atom one, one that
	// repeats another, an empty one, comments, and a page that only sounds like
	// a feed.
	s.html["/"] = para + `<a href="/help/rss-feeds/">RSS</a> <a href="/press">Press</a> <a href="/feedback">Feedback</a>`
	s.html["/help/rss-feeds/"] = para + `<a href="/out/rss/local/?type=xml">Local</a> <a href="/out/atom/high-tech/">Tech</a> <a href="/out/rss/city/">City</a>
		<a href="/out/rss/none/">None</a> <a href="/comments/feed/">Comments</a> <a href="/about-rss">What's RSS?</a>`
	s.html["/out/rss/local/"] = rss("News", "a", "b")
	s.html["/out/rss/city/"] = rss("News", "b", "a")
	s.html["/out/atom/high-tech/"] = atom("The Paper", "c")
	s.html["/out/rss/none/"] = rss("Empty")
	s.html["/comments/feed/"] = rss("Comments on everything", "d")
	s.html["/about-rss"] = para
	listed := []string{"/out/rss/local/?type=xml 127.0.0.1 · News · Local", "/out/atom/high-tech/ The Paper · High tech"}
	want("/", listed...)
	want("/help/rss-feeds/", listed...)
	if s.hits["/press"]+s.hits["/feedback"]+s.hits["/comments/feed/"] != 0 {
		t.Error("tried links that can't be feeds")
	}
	if n := s.hits["/a"]; n != 2 { // two checks, each with two feeds that have it
		t.Errorf("opened the same article %d times", n)
	}

	// The whole site's feed, in one of the usual places, comes first. Only one
	// of those is offered.
	s.html["/arc/outboundfeeds/rss/"] = rss("The Paper", "a", "b", "c")
	s.html["/index.xml"] = rss("The Paper, again", "a")
	want("/", append([]string{"/arc/outboundfeeds/rss/?outputType=xml The Paper"}, listed...)...)

	// A page within the site gets its section's feed if there is one. Arc
	// answers with an empty feed if there isn't.
	s.html["/news/local/"], s.html["/news/odd/"] = para+`<a href="/a">a</a>`, para
	s.html["/arc/outboundfeeds/rss/category/news/local/"] = rss("The Paper", "a")
	s.html["/arc/outboundfeeds/rss/category/news/odd/"] = rss("The Paper")
	want("/news/local/", "/arc/outboundfeeds/rss/category/news/local/?outputType=xml The Paper · Local")
	// With no sign that the feed is about the page, the page is offered too.
	want("/news/odd/", "/arc/outboundfeeds/rss/?outputType=xml The Paper", "/news/odd/ 127.0.0.1")

	// An article's own feed has its comments, not news.
	s.html["/story"] = para + `<a href="/b">b</a>`
	s.html["/story/feed/"] = rss("Comments on: Story", "d")
	want("/story", "/arc/outboundfeeds/rss/?outputType=xml The Paper")

	// If the site advertises feeds, those are the ones.
	s.html["/blog"] = `<link rel="alternate" type="application/atom+xml" href="/blog/atom.xml"><link rel="alternate" type="application/rss+xml" href="/blog/rss.xml">` + para +
		`<a href="/out/rss/local/">Local</a> <a href="/e">e</a>`
	s.html["/blog/atom.xml"], s.html["/blog/rss.xml"] = atom("Blog", "e"), rss("Blog", "e")
	want("/blog", "/blog/atom.xml 127.0.0.1 · Blog")

	// Feeds with the same name are told apart, even if the section is a word
	// that's also in the name.
	s.html["/tv"] = `<link rel="alternate" type="text/xml" href="/tv/rss"><link rel="alternate" type="text/xml" href="/tv/news/rss">` + para + `<a href="/f">f</a>`
	s.html["/tv/rss"], s.html["/tv/news/rss"] = rss("TV News 6", "f"), rss("TV News 6", "g")
	want("/tv", "/tv/rss TV News 6", "/tv/news/rss TV News 6 · News")
}

func TestFeedTitle(t *testing.T) {
	for _, x := range [][3]string{
		{"WJXT News4JAX", "https://www.news4jax.com/arc/outboundfeeds/rss/?outputType=xml", "WJXT News4JAX"},
		{"WJXT News4JAX", "https://www.news4jax.com/arc/outboundfeeds/rss/category/news/?outputType=xml", "WJXT News4JAX · News"},
		{"BBC News", "https://feeds.bbci.co.uk/news/world/us-and-canada/rss.xml", "BBC News · Us and canada"},
		{"Politics | New York Post", "https://nypost.com/politics/feed/", "Politics | New York Post"},
		{"ZeroHedge News", "https://cms.zerohedge.com/fullrss2.xml", "ZeroHedge News"},
		{"Top Stories", "https://www.wesh.com/topstories-rss", "wesh.com · Top Stories"},
		{"The Go Programming Language", "https://www.reddit.com/r/golang/.rss", "The Go Programming Language · Golang"},
		{"", "https://feeds.example.com/1001/rss.xml", "feeds.example.com"},
	} {
		if got := feedTitle(x[0], x[1]); got != x[2] {
			t.Errorf("%s: %q, want %q", x[1], got, x[2])
		}
	}
}

// A feed linking to many sites is tried on articles from different ones.
func TestSampleItems(t *testing.T) {
	var many, one []FeedItem
	for i := range 10 {
		many = append(many, FeedItem{URL: fmt.Sprintf("https://site%d.com/x", i/2)})
		one = append(one, FeedItem{URL: fmt.Sprintf("https://site.com/%d", i)})
	}
	if s := sampleItems(many); len(s) != 5 || s[1].URL != "https://site1.com/x" {
		t.Errorf("many sites: %v", s)
	}
	if s := sampleItems(one); len(s) != 3 {
		t.Errorf("one site: %v", s)
	}
}

func TestShrinkImage(t *testing.T) {
	if _, err := shrinkImage(picture(1, 1)); err == nil {
		t.Error("tracking pixel accepted")
	}
	if _, err := shrinkImage([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>")); err == nil {
		t.Error("svg accepted")
	}
	b, err := shrinkImage(picture(400, 300))
	if err != nil {
		t.Fatal(err)
	}
	if cfg, _, _ := image.DecodeConfig(bytes.NewReader(b)); cfg.Width != 400 || cfg.Height != 300 {
		t.Errorf("a small picture was resized to %dx%d", cfg.Width, cfg.Height)
	}
	// Only one is unpacked at a time.
	shrinking.Lock()
	done := make(chan bool)
	go func() {
		shrinkImage(picture(400, 300))
		close(done)
	}()
	select {
	case <-done:
		t.Error("two pictures at once")
	case <-time.After(50 * time.Millisecond):
	}
	shrinking.Unlock()
	<-done
}
