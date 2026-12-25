package livewire

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"cugachat/internal/provider"
	"cugachat/internal/store"
	"cugachat/internal/tools/fetch"
)

func pageOf(body string) *page {
	u, _ := url.Parse("https://example.com/news/")
	return readPage(&fetch.Response{URL: u, Header: http.Header{"Content-Type": {"text/html"}}, Body: []byte(body)})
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

// A status is news however short it is, and in whatever way it's shown.
func TestShortStatuses(t *testing.T) {
	at := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for name, layout := range map[string]string{
		"divs":                    `<div><div>{N}</div><div>{S}</div></div>`,
		"divs in a grid":          `<div><div>Glacier Point Road</div><div>Open</div><div>{N}</div><div>{S}</div></div>`,
		"the only row":            `<table><tr><td>{N}</td><td>{S}</td></tr></table>`,
		"the first row":           `<table><thead><tr><th>Road</th><th>Status</th></tr></thead><tbody><tr><td>{N}</td><td>{S}</td></tr><tr><td>Big Oak</td><td>Open</td></tr></tbody></table>`,
		"the second row":          `<table><tr><td>Big Oak</td><td>Open</td></tr><tr><td>{N}</td><td>{S}</td></tr></table>`,
		"a row with more":         `<table><tr><td><a href="/r">{N}</a></td><td>{S}</td><td>3:15 PM</td><td>-</td></tr></table>`,
		"list, colon":             `<ul><li>Big Oak: Open</li><li>{N}: {S}</li></ul>`,
		"list, bold":              `<ul><li><strong>{N}</strong> {S}</li></ul>`,
		"list, bold and colon":    `<ul><li><strong>{N}:</strong> {S}</li></ul>`,
		"list, linked":            `<ul><li><a href="/r">{N}</a> {S}</li></ul>`,
		"list, divs":              `<ul><li><div>{N}</div><div>{S}</div></li></ul>`,
		"definitions":             `<dl><dt>Big Oak</dt><dd>Open</dd><dt>{N}</dt><dd>{S}</dd></dl>`,
		"paragraph, colon":        `<p>{N}: {S}</p>`,
		"paragraph, dash":         `<p>{N} – {S}</p>`,
		"heading":                 `<h3>{N}</h3><p>{S}</p>`,
		"heading, its own box":    `<h3>{N}</h3><div><div><p>{S}</p></div></div>`,
		"heading, subheading":     `<h3>{N}</h3><h4>{S}</h4>`,
		"heading, after text":     `<h3>{N}</h3><p>` + filler + `</p><p>{S}</p>`,
		"heading, status in list": `<h3>{N}</h3><ul><li>Elevation: 9,943 ft</li><li>Status: {S}</li></ul>`,
		"linked name":             `<div><div><a href="/r">{N}</a></div><div>{S}</div></div>`,
		"linked status":           `<div><div>{N}</div><div><a href="/r">{S}</a></div></div>`,
		"linked card":             `<a href="/r"><div>{N}</div><div>{S}</div></a>`,
	} {
		for _, c := range [][3]string{
			{"Tioga Road", "Closed", "Open"}, {"US 50", "Open", "Closed"}, {"Glacier Point Road and Badger Pass", "Open", "Closed"}, {"Burn ban", "No", "Yes"}, {"Drought", "Level 2", "Level 3"},
		} {
			road := func(status string) *page {
				return pageOf(`<p>` + filler + `</p><h2>Current conditions</h2>` + strings.NewReplacer("{N}", c[0], "{S}", status).Replace(layout) + `<p>` + filler + ` Really.</p>`)
			}
			pages := map[string]*page{c[1]: road(c[1]), c[2]: road(c[2])}
			// It changes, and it changes back within the day.
			mem, readAt := remembered(nil, pages[c[1]], at), at
			for i, status := range []string{c[1], c[2], c[1], c[1]} {
				now := at.Add(time.Duration(i+1) * 2 * time.Hour)
				n := compare(mem, readAt.UnixMilli(), pages[status], "https://example.com/news/")
				if want := i == 1 || i == 2; !want && len(n.fresh)+len(n.gone) > 0 {
					t.Errorf("%s, %s still %s: %q", name, c[0], status, show(&page{passages: n.fresh}))
				} else if want && (len(n.fresh) != 1 || !strings.Contains(n.fresh[0].full(), c[0]) || !strings.Contains(n.fresh[0].full(), status) || !strings.Contains(n.before[0], c[0]) || len(n.gone) > 0) {
					t.Errorf("%s, %s now %s: %q, before %v, gone %q", name, c[0], status, show(&page{passages: n.fresh}), n.before, n.gone)
				}
				mem, readAt = remembered(mem, pages[status], now), now
			}
		}
	}
	// Two roads can have the same status, and a date can be one.
	for _, c := range [][3]string{
		{`<h3>Tioga Road</h3><p>Status: Open</p><h3>US 50</h3><p>Status: Closed</p>`, `<h3>Tioga Road</h3><p>Status: Closed</p><h3>US 50</h3><p>Status: Closed</p>`, "Tioga Road | Status: Closed"},
		{`<h2>Closed roads</h2><ul><li>US 50</li></ul>`, `<h2>Closed roads</h2><ul><li>US 50</li><li>CA 89</li></ul>`, "Closed roads | CA 89"},
		{`<dl><dt>Next council meeting</dt><dd>01/15/2027</dd></dl>`, `<dl><dt>Next council meeting</dt><dd>02/20/2027</dd></dl>`, "Next council meeting | 02/20/2027"},
	} {
		if n := compare(remembered(nil, pageOf(c[0]), at), at.UnixMilli(), pageOf(c[1]), "https://example.com/news/"); len(n.fresh) != 1 || n.fresh[0].full() != c[2] {
			t.Errorf("%s: %q", c[1], show(&page{passages: n.fresh}))
		}
	}
	// The same words elsewhere can mean nothing, or that there's trouble in
	// another place. The model gets to see where they were.
	const delays = `<p>Delays due to signal problems</p>`
	line5, line7 := pageOf(`<h3>Line 5</h3>`+delays), pageOf(`<h3>Line 7</h3>`+delays)
	if n := compare(remembered(nil, line5, at), at.UnixMilli(), line7, "https://example.com/news/"); len(n.fresh) != 1 || n.before[0] != "Line 5 | Delays due to signal problems" || len(n.gone) > 0 {
		t.Errorf("another line: %q, before %v, gone %q", show(&page{passages: n.fresh}), n.before, n.gone)
	}
	// It's also news if the same happens again another day, in the same words.
	quiet, keys := pageOf(`<p>`+filler+`</p>`), map[string]bool{}
	for day := range 3 {
		now := at.AddDate(0, 0, 2*day)
		n := compare(remembered(remembered(nil, line7, now.Add(-25*time.Hour)), quiet, now), now.UnixMilli(), line7, "https://example.com/news/")
		items, err := n.parseNews(`{"stories": [{"headline": "Delays on line 7", "passages": [1]}]}`, 10, now)
		if err != nil || len(items) != 1 {
			t.Fatalf("day %d: %+v, %v", day, items, err)
		}
		keys[items[0].Key] = true
	}
	if len(keys) != 3 {
		t.Errorf("delays on 3 days are %d stories", len(keys))
	}
	// Not everything short is one. Many things change all the time.
	for _, c := range [][2]string{
		{`<div><div>Downloads</div><div>10,234</div></div>`, `<div><div>Downloads</div><div>10,240</div></div>`},
		{`<div><div>Forum</div><div>1.2k users online</div></div>`, `<div><div>Forum</div><div>1.3k users online</div></div>`},
		{`<p>Views: 1,204</p><p>203 reactions</p>`, `<p>Views: 1,377</p><p>211 reactions</p>`},
		{`<button>Subscribe</button>`, `<button>Sign up now</button>`},
		{`<ul><li><a href="/a">News</a></li></ul>`, `<ul><li><a href="/a">News</a></li><li><a href="/c">Weather</a></li></ul>`},
		{`<div><div>DJIA</div><div>42,010.5</div><div>+0.4%</div></div>`, `<div><div>DJIA</div><div>42,022.1</div><div>+0.5%</div></div>`},
		{`<p>Updated: 3:15 PM</p><p>Last updated on December 23, 2026</p>`, `<p>Updated: 4:20 PM</p><p>Last updated on December 24, 2026</p>`},
		{`<table><tr><td>US 50</td><td>Open</td><td>Updated 12/23/2026</td></tr></table>`, `<table><tr><td>US 50</td><td>Open</td><td>Updated 12/24/2026</td></tr></table>`},
		{`<div><div>Wed</div><div>Dec 23</div></div>`, `<div><div>Thu</div><div>Dec 24</div></div>`},
	} {
		if n := compare(remembered(nil, pageOf(c[0]), at), at.UnixMilli(), pageOf(c[1]), "https://example.com/news/"); len(n.fresh) > 0 {
			t.Errorf("%s: %q", c[1], show(&page{passages: n.fresh}))
		}
	}
	// Headlines that take turns aren't news, even with a colon.
	const live, opinion = `<h3><a href="/a">Live: Storm nears the coast</a></h3>`, `<h3><a href="/b">Live: Mayor speaks to voters</a></h3>`
	mem := remembered(remembered(nil, pageOf(live), at), pageOf(opinion), at.Add(time.Hour))
	if n := compare(mem, at.Add(time.Hour).UnixMilli(), pageOf(live), "https://example.com/news/"); len(n.fresh) > 0 {
		t.Errorf("a headline is back: %q", show(&page{passages: n.fresh}))
	}
}

func TestHeadlinesAreKept(t *testing.T) {
	for text, link := range map[string]bool{
		"More snow on the way tonight": false, "More than 40 dead in quake": false, "Full moon festival is Friday": false, "Details emerge in bank fire": false,
		"See who won the mayor's race": false, "Learn to ski for free": false, "Continue to boil water, city says": false, "View from the top": false, "More details emerge in fire": false,
		"Read more": true, "Read more about the budget": true, "READ MORE »": true, "Learn more": true, "See all": true, "View all news": true, "View details": true, "View post": true,
		"Full story": true, "More": true, "More info": true, "More news...": true, "(more…)": true, "Continue reading": true, "Continue reading “Mayor opens the new bridge downtown”": true,
		"Details": true, "Find out more": true, "Read the full story": true, "Read article →": true, "Show more": true,
	} {
		p := pageOf(`<h3>The introduction above</h3><p><a href="/story">` + text + `</a></p>`)
		if got := len(p.passages) == 1 && p.passages[0].Link != ""; got != link {
			t.Errorf("%q: only a link is %v, want %v: %q", text, got, link, show(p))
		}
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
	// Small models have many ways to say that there's no link.
	for _, none := range []string{`null`, `"none"`, `""`, `"n/a"`, `false`, `true`, `"0"`, `[]`, `99`, `-1`, `"https://example.com/a"`, `{"passage": 1}`, `99999999999999999999`} {
		if got := parse(`{"stories": [{"headline": "Library closed", "passages": [4, 5], "link": ` + none + `}, {"headline": "Bridge", "passages": [1], "link": "1"}]}`); len(got) != 2 ||
			got[0].Key != library.Key || got[1].Key != bridge.Key {
			t.Errorf("link %s: %+v", none, got)
		}
	}
	if got := parse(`Nothing new. {"stories": []}`); len(got) != 0 {
		t.Errorf("nothing: %+v", got)
	}
	for _, s := range []string{"", "Nothing new.", `{"news": []}`, `{"stories": [{"headline": "Bridge", "passages": [99], "link": 1}, {"headline": "Library", "passages": "all"}]}`} {
		if _, err := n.parseNews(s, 10, now); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

// Some pages name a charset wrongly, or not at all, and some have links that
// aren't relative to their own address.
func TestPageEncodingAndBase(t *testing.T) {
	u, _ := url.Parse("https://example.com/town/news")
	for _, c := range []struct{ contentType, head, city string }{
		{"text/html; charset=ISO-8859-1", "", "Municipalit\xe9"},
		{"text/html", `<meta charset="windows-1252">`, "Municipalit\xe9"},
		{"text/html", "", "Municipalit\xe9"},
		{"text/html; charset=utf-8", "", "Municipalit\xe9"},
		{"text/html; charset=ISO-8859-1", `<meta charset="iso-8859-1">`, "Municipalité"},
		{"text/html; charset=utf-8", "", "Municipalité"},
	} {
		resp := &fetch.Response{URL: u, Header: http.Header{"Content-Type": {c.contentType}}, Body: []byte(`<html><head><title>` + c.city + `</title>` + c.head +
			`</head><body><p>` + strings.Repeat(filler, 8) + `</p><h3><a href="story-1">The ` + c.city + ` opens a new bridge</a></h3></body></html>`)}
		p := readPage(resp)
		if h := p.passages[1]; p.title != "Municipalité" || h.Text != "The Municipalité opens a new bridge" || h.Link != "https://example.com/town/story-1" {
			t.Errorf("%s %s: %q, %q", c.contentType, c.head, p.title, show(p))
		}
	}
	for base, want := range map[string]string{`<base href="/">`: "https://example.com/news/1", `<base target="_blank"><base href="https://cdn.example.org/a/">`: "https://cdn.example.org/a/news/1",
		`<base href="mailto:x">`: "https://example.com/town/news/1", "": "https://example.com/town/news/1"} {
		resp := &fetch.Response{URL: u, Header: http.Header{}, Body: []byte("<html><head>" + base + `</head><body><h3><a href="news/1">A headline that is long enough</a></h3></body></html>`)}
		if got := readPage(resp).passages[0].Link; got != want {
			t.Errorf("%s: %s, want %s", base, got, want)
		}
		if links := findLinks(resp); !links.keys[itemKey(want)] {
			t.Errorf("%s: %v lacks %s", base, links.keys, want)
		}
	}
}

// Following a page with the state of the roads.
func TestPageStatuses(t *testing.T) {
	r := newRig(t)
	set := func(status string) {
		r.site.page("/roads", `<html><head><title>Roads</title></head><body><p>`+strings.Repeat(filler, 2)+`</p><h2>Roads</h2>
<ul><li><a href="/us50">NEWS US 50</a> `+status+`</li><li>CA 89: Open</li></ul></body></html>`)
	}
	ann := r.user("ann")
	r.followPage(ann, "/roads")
	set("Open")
	r.run(false)
	first := len(r.feed(ann))
	// Each change is news, also back to what it was.
	for i, status := range []string{"Closed", "Open", "Closed"} {
		set(status)
		r.run(false)
		r.run(false)
		entries, err := r.Store.ListLiveEntries(t.Context(), ann, 0, 50)
		if err != nil || len(entries) != first+i+1 || !strings.HasSuffix(entries[0].Title, status) || entries[0].Links[0].URL != r.site.URL+"/roads" {
			t.Fatalf("change %d, %s: %q, %v", i+1, status, r.feed(ann), err)
		}
	}
	if !strings.Contains(r.model.lastPage, "NEWS US 50 | Closed\n    Before: ") {
		t.Errorf("the model wasn't told what it said before:\n%s", r.model.lastPage)
	}
	// Someone new gets them all, too.
	bob := r.user("bob")
	r.followPage(bob, "/roads")
	r.run(false)
	if got := r.feed(bob); len(got) != first+3 {
		t.Errorf("bob gets %q", got)
	}
}

// A page that says it hasn't changed was read all the same. If it does that for
// a week, it isn't new after that.
func TestUnchangedPage(t *testing.T) {
	r := newRig(t)
	r.site.etags = true
	const notice, more = `<p>NEWS the library is closed until spring.</p>`, `<p>NEWS a second notice, which is new.</p>`
	body := "<html><head><title>Town</title></head><body><p>" + strings.Repeat(filler, 2) + "</p>" + notice
	r.site.page("/town", body)
	ann := r.user("ann")
	r.followPage(ann, "/town")
	r.run(false)
	id := r.sources(ann)[0].ID
	for range 3 {
		// Four days go by.
		saved, readAt, err := r.Store.LivePage(t.Context(), id)
		if err != nil || readAt == 0 {
			t.Fatal(readAt, err)
		}
		const days = 4 * 24 * 3_600_000
		saved = strings.ReplaceAll(saved, fmt.Sprintf(`"s":%d`, readAt), fmt.Sprintf(`"s":%d`, readAt-days))
		if _, err := r.Store.SaveLivePage(t.Context(), id, saved, readAt-days, nil); err != nil {
			t.Fatal(err)
		}
		if run := r.run(false); run.Failed != 0 {
			t.Fatalf("run: %+v", run)
		}
		if _, now, _ := r.Store.LivePage(t.Context(), id); now < readAt {
			t.Errorf("a page that hasn't changed doesn't count as read")
		}
	}
	if r.model.pages != 1 {
		t.Errorf("asked %d times about a page that never changed", r.model.pages)
	}
	r.site.page("/town", body+more)
	r.run(false)
	if strings.Contains(r.model.lastPage, "first time") || strings.Contains(r.model.lastPage, "library") || len(r.feed(ann)) != 2 {
		t.Errorf("%q, asked:\n%s", r.feed(ann), r.model.lastPage)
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
	changed := strings.Replace(notice, "Friday", "Monday", 1)
	set("/town", bridge+changed)
	if run := r.run(false); run.Items != 1 || run.Entries != 1 {
		t.Errorf("changed notice: %+v", run)
	}
	if !strings.Contains(r.model.lastPage, "- NEWS the library is closed on Friday.") {
		t.Errorf("the model didn't see what was there before:\n%s", r.model.lastPage)
	}

	// A useless answer loses nothing: the next refresh finds the same news.
	set("/town", bridge+changed+`<p>NEWS water main breaks on Oak Street.</p>`)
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
