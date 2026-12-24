package livewire

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"cugachat/internal/provider"
	"cugachat/internal/store"
)

func pageOf(body string) *page {
	u, _ := url.Parse("https://example.com/news/")
	return readPage([]byte(body), u)
}

func show(p *page) (out []string) {
	for _, x := range p.passages {
		s := x.Text
		if x.Link != "" {
			s += " → " + strings.TrimPrefix(x.Link, "https://example.com")
		}
		if x.under != "" {
			s += " (" + x.under + ")"
		}
		out = append(out, s)
	}
	return out
}

func TestReadPage(t *testing.T) {
	p := pageOf(`<html><head><title>The  Page</title><meta property="og:site_name" content="Example"></head><body>
<nav><a href="/">Home of everything</a></nav>
<h2>Latest</h2>
<div><h3><a href="a">The first <b>head</b>line of all</a></h3><p>An introduction with <a href="/background">some background</a> in it.</p><a href="/a2">Read more</a></div>
<a href="/b"><div><h3>Second headline</h3><p>Its introduction</p><span>5 min ago</span></div></a>
<h3><a href="a">The first headline of all</a></h3>
<h2>Roads</h2>
<table><tr><th>Road</th><th>Status</th></tr><tr><td>Tioga Road</td><td><p>Closed</p> for the season</td></tr></table>
<div><div>Glacier Point Road</div><div>Open</div></div><div><div>Big Oak Flat Road</div><div>Open</div></div>
<div>One line<br>and the same.<br><br>Another passage &amp;amp; its text.</div>
<pre>Wrapped
text here.

Second part of the text.</pre>
<p hidden>Not shown to anyone</p><footer>Contact us any time</footer><script>var x = "code"</script>
</body></html>`)
	want := []string{
		"Latest",
		"The first headline of all → /news/a", "An introduction with some background in it. → /a2 (The first headline of all)",
		"Second headline → /b", "Its introduction → /b (Second headline)",
		"Roads",
		"Road | Status (Roads)", "Tioga Road | Closed for the season (Roads)",
		"Glacier Point Road | Open (Roads)", "Big Oak Flat Road | Open (Roads)",
		"One line and the same. (Roads)", "Another passage & its text. (Roads)",
		"Wrapped text here. (Roads)", "Second part of the text. (Roads)",
	}
	if got := show(p); !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if p.title != "The Page" || p.siteName != "Example" {
		t.Errorf("title %q, site %q", p.title, p.siteName)
	}
	// Tables used for layout aren't rows of data.
	if got := show(pageOf(`<table><tr><td><table><tr><td>Left cell</td><td>Right</td></tr></table></td><td><p>The first paragraph.</p><p>The second paragraph.</p></td></tr></table>`)); len(got) != 3 {
		t.Errorf("layout table: %q", got)
	}
}

func TestNameInTitle(t *testing.T) {
	for _, c := range [][3]string{
		{"JEA - Northeast Florida's municipally owned electric utility", "jea.com", "JEA"},
		{"ESPN - Serving Sports Fans. Anytime. Anywhere.", "espn.com", "ESPN"},
		{"Welcome | First Coast News", "firstcoastnews.com", "First Coast News"},
		{"Utah Breaking News, Top Stories & Sports | World, US, Local", "ksl.com", "Utah Breaking News, Top Stories & Sports | World, US, Local"},
		{"Example", "example.com", "Example"},
	} {
		if got := nameInTitle(c[0], c[1]); got != c[2] {
			t.Errorf("%q on %s: got %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestCompare(t *testing.T) {
	at := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	const a, b, c = `<h3><a href="/a">Mayor opens the new bridge</a></h3>`, `<h3><a href="/b">Storm nears the east coast</a></h3>`, `<p>The library is closed on Friday, 3:15 PM update.</p>`
	old := remembered(nil, pageOf(a+b+c), at)
	fresh := func(old []passage, readAt time.Time, body string) (*news, []string) {
		n := compare(old, readAt.UnixMilli(), pageOf(body), "https://example.com/news/")
		var out []string
		for _, x := range n.fresh {
			out = append(out, x.Text)
		}
		return n, out
	}
	// Moving things around and new clock times aren't news.
	if _, got := fresh(old, at, strings.Replace(c, "3:15", "4:20", 1)+`<h2>New</h2>`+b+a); len(got) != 0 {
		t.Errorf("rearranged: %q", got)
	}
	// Changes on the page itself are, and so are new words for the same link.
	n, got := fresh(old, at, a+`<h3><a href="/b">Storm floods three towns</a></h3>`+strings.Replace(c, "Friday", "Monday", 1))
	if !slices.Equal(got, []string{"Storm floods three towns", "The library is closed on Monday, 3:15 PM update."}) {
		t.Errorf("changed: %q", got)
	}
	if n.before[0] != "Storm nears the east coast" || !slices.Equal(n.gone, []string{"The library is closed on Friday, 3:15 PM update."}) {
		t.Errorf("before %v, gone %q", n.before, n.gone)
	}
	req := n.request(7, maxFreshChars, at)
	for _, want := range []string{"at most 7 stories", "Last read: Thursday, December 24", "[1→] Storm floods three towns\n    Before: Storm nears the east coast\n", "[2] The library is closed on Monday", "- The library is closed on Friday"} {
		if !strings.Contains(req, want) {
			t.Errorf("request lacks %q:\n%s", want, req)
		}
	}
	// What was off the page for a moment isn't new when it's back, but is after
	// a day.
	later := at.Add(2 * time.Hour)
	without := remembered(old, pageOf(b+c), later)
	if _, got := fresh(without, later, a+b+c); len(got) != 0 {
		t.Errorf("back after 2 hours: %q", got)
	}
	if n, _ := fresh(without, later, b+c); len(n.gone) != 0 {
		t.Errorf("gone twice: %q", n.gone)
	}
	muchLater := at.Add(25 * time.Hour)
	if _, got := fresh(remembered(without, pageOf(b+c), muchLater), muchLater, a+b+c); !slices.Equal(got, []string{"Mayor opens the new bridge"}) {
		t.Errorf("back after a day: %q", got)
	}
	// A first look has no "before", and stays within its budget.
	first := compare(nil, 0, pageOf(a+"<p>"+strings.Repeat("word ", 100)+"</p><p>"+strings.Repeat("more ", 100)+"</p>"), "https://example.com/news/")
	if req := first.request(5, 400, at); !strings.Contains(req, "first time") || strings.Contains(req, "Removed") || strings.Contains(req, "more more") {
		t.Errorf("first look:\n%s", req)
	}
}

func TestParseNews(t *testing.T) {
	now := time.Now()
	p := pageOf(`<h3><a href="/a?utm_source=x">Mayor opens the new bridge</a></h3><p>It took nine years to build.</p>
<h2>Notices for residents</h2><p>The library is closed on Friday.</p><p>It reopens on Monday morning.</p>
<h3><a href="/b">Storm floods three towns</a></h3><p><a href="/news/#top">Everything on this page again</a></p>`)
	n := compare(nil, 0, p, "https://example.com/news/")
	n.before[5] = "Storm nears the east coast"
	parse := func(s string) []store.LiveItem {
		t.Helper()
		items, err := n.parseNews(s, 10, now)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	got := parse("```json\n" + `{"stories": [
		{"headline": "**Bridge** opens", "passages": [1, "2", 99], "link": 1},
		{"headline": "Library closed Friday", "passages": [5, 4, 2], "link": 0},
		{"headline": "Storm floods towns", "passages": [6], "link": 6},
		{"headline": "Self", "passages": [7], "link": 7},
		{"headline": "Used up", "passages": [1], "link": 1}]}` + "\n```")
	if len(got) != 4 {
		t.Fatalf("items: %+v", got)
	}
	bridge, library, storm, self := got[0], got[1], got[2], got[3]
	if bridge.Title != "Bridge opens" || bridge.Key != "example.com/a" || bridge.Body != "" || !bridge.Undated || !strings.Contains(bridge.Excerpt, "nine years") {
		t.Errorf("bridge: %+v", bridge)
	}
	if library.URL != "https://example.com/news/" || !strings.HasPrefix(library.Key, "example.com/news#") ||
		library.Body != "Notices for residents\nThe library is closed on Friday.\nIt reopens on Monday morning." {
		t.Errorf("library: %+v", library)
	}
	// The same link as before needs a key of its own, or it'd count as known.
	if storm.URL != "https://example.com/b" || !strings.HasPrefix(storm.Key, "example.com/b#") {
		t.Errorf("storm: %+v", storm)
	}
	if self.Body == "" {
		t.Errorf("a link to the page itself has no article: %+v", self)
	}
	if again := parse(`{"stories": [{"headline": "Other words", "passages": [4, 5], "link": 0}]}`); again[0].Key != library.Key {
		t.Errorf("same passages, different keys: %q, %q", again[0].Key, library.Key)
	}
	if got := parse(`Nothing new. {"stories": []}`); len(got) != 0 {
		t.Errorf("nothing: %+v", got)
	}
	for _, s := range []string{"", "Nothing new.", `{"news": []}`} {
		if _, err := n.parseNews(s, 10, now); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestPageSource(t *testing.T) {
	r := newRig(t)
	set := func(path, body string) {
		r.site.mu.Lock()
		r.site.html[path] = "<html><head><title>Town</title></head><body><p>" + strings.Repeat(filler, 2) + "</p>" + body + "</body></html>"
		r.site.mu.Unlock()
	}
	follow := func(user int64) {
		if err := r.Store.AddLiveSource(t.Context(), user, store.NewLiveSource{URL: r.site.URL + "/town", Title: "town", Page: true}); err != nil {
			t.Fatal(err)
		}
	}
	source := func(user int64) *store.LiveSource {
		list, err := r.Store.LiveSourcesFor(t.Context(), user)
		if err != nil {
			t.Fatal(err)
		}
		return list[0]
	}
	links := func(user int64) (out []string) {
		list, err := r.Store.ListLiveEntries(t.Context(), user, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			out = append(out, strings.TrimPrefix(e.Links[0].URL, r.site.URL))
		}
		return out
	}
	article := func(published string) string {
		return `<html><head><meta property="article:published_time" content="` + published + `"></head><body><article><p>` + strings.Repeat(filler, 4) + `</p></article></body></html>`
	}
	yesterday := time.Now().Add(-24 * time.Hour)
	r.site.html["/bridge"] = article(yesterday.Format(time.RFC3339))
	r.site.html["/old"] = article("2020-01-01T00:00:00Z")

	const bridge, old, notice = `<h3><a href="/bridge">NEWS bridge opens downtown</a></h3>`, `<h3><a href="/old">NEWS history of the town</a></h3>`, `<p>NEWS the library is closed on Friday.</p>`
	set("/town", bridge+old+notice)
	ann := r.user("ann")
	follow(ann)
	if run := r.run(false); run.Items != 3 || run.Entries != 2 || run.Failed != 0 {
		t.Fatalf("first run: %+v", run)
	}
	// The notice links to the page, the story to its article, which also says
	// how old it is. The old story isn't news.
	if got := links(ann); !slices.Equal(got, []string{"/town", "/bridge"}) {
		t.Errorf("entries link to %q", got)
	}
	list, _ := r.Store.ListLiveEntries(t.Context(), ann, 0, 50)
	if d := time.UnixMilli(list[1].PublishedAt).Sub(yesterday).Abs(); d > time.Minute {
		t.Errorf("the story's date is off by %v", d)
	}

	// No change, or only a new order: the model isn't asked.
	r.run(false)
	set("/town", notice+old+bridge)
	r.run(false)
	if r.model.pages != 1 {
		t.Errorf("asked %d times about an unchanged page", r.model.pages)
	}
	// The notice changes in place.
	set("/town", bridge+strings.Replace(notice, "Friday", "Monday", 1))
	if run := r.run(false); run.Items != 1 || run.Entries != 1 {
		t.Errorf("changed notice: %+v", run)
	}
	if !strings.Contains(r.model.lastPage, "- NEWS the library is closed on Friday.") {
		t.Errorf("the model didn't see what was there before:\n%s", r.model.lastPage)
	}

	// A useless answer loses nothing: the next refresh finds the same news.
	set("/town", bridge+notice+`<p>NEWS water main breaks on Oak Street.</p>`)
	r.model.failPage = true
	if run := r.run(false); run.Failed != 1 || run.Entries != 0 {
		t.Errorf("useless answer: %+v", run)
	}
	if s := source(ann); !strings.Contains(s.Error, "what's new") {
		t.Errorf("error: %q", s.Error)
	}
	r.model.failPage = false
	// Nor does a page that comes back empty.
	r.site.mu.Lock()
	saved := r.site.html["/town"]
	r.site.html["/town"] = "<html><body>Please wait</body></html>"
	r.site.mu.Unlock()
	r.run(true)
	if s := source(ann); !strings.Contains(s.Error, "without any text") {
		t.Errorf("error: %q", s.Error)
	}
	r.site.mu.Lock()
	r.site.html["/town"] = saved
	r.site.mu.Unlock()
	if run := r.run(true); run.Entries != 1 || source(ann).Error != "" {
		t.Errorf("after recovering: %+v, %q", run, source(ann).Error)
	}

	// Someone new gets this week's news without the page being read again.
	asked := r.model.pages
	bob := r.user("bob")
	follow(bob)
	r.run(false)
	if got := links(bob); len(got) != 4 || r.model.pages != asked {
		t.Errorf("bob's entries link to %q; asked %d more times", got, r.model.pages-asked)
	}

	// If the model is down, the page is compared again later.
	set("/town", saved+`<p>NEWS council votes on the budget.</p>`)
	r.model.err = &provider.APIError{Status: 402, Message: "out of credit"}
	if run := r.run(false); run.Error == "" || run.Failed != 0 || source(ann).Error != "" {
		t.Errorf("model down: %+v, %q", run, source(ann).Error)
	}
	r.model.err = nil
	if run := r.run(false); run.Entries != 2 {
		t.Errorf("model back: %+v", run)
	}
}
