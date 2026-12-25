package livewire

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/html"

	"cugachat/internal/store"
	"cugachat/internal/tools/fetch"
)

// Preview is a source someone can add, checked and ready to show them.
type Preview struct {
	URL     string `json:"url"`
	SiteURL string `json:"-"`
	Title   string `json:"title"`
	// Page is true if there's no feed, so the page itself would be read.
	Page  bool          `json:"page"`
	Items []PreviewItem `json:"items"` // the newest few
	// Mixed is true if some of the articles tried couldn't be read, so some
	// stories will be skipped.
	Mixed bool `json:"mixed"`

	keys []string // of all its items, to recognize the same feed elsewhere
}

// Source is what to store for it.
func (p *Preview) Source() store.NewLiveSource {
	return store.NewLiveSource{URL: p.URL, SiteURL: p.SiteURL, Title: p.Title, Page: p.Page}
}

type PreviewItem struct {
	Title       string `json:"title"`
	PublishedAt int64  `json:"published_at"` // 0 = the feed doesn't say
}

// RefusedError explains to the user why a source can't be used.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

const (
	refusedLocked  = "This site can't be used: it needs a subscription or blocks automated readers."
	refusedBrowser = "This page can't be used: it has no feed and hardly any text to read. It may only work in a browser, or be blocking automated readers."
	refusedNoFeed  = "No RSS or Atom feed was found here, and the page itself can't be used: its stories can't be read. If you know the site has a feed, enter the feed's own address."
	refusedLater   = "This site couldn't be reached. Check the address, or try again later."
)

const (
	probeTimeout = 60 * time.Second
	probeKept    = time.Hour // how long a preview can be used to add the source
	maxFeeds     = 12        // offered for one address
	maxFeedLinks = 24        // tried per round
	maxPageBytes = 15 << 20  // some homepages and live reports are enormous

	maxFetches        = 8
	maxFetchesPerSite = 2
	// Checking an address is mostly many small requests to one site, with
	// someone waiting. Browsers open six at a time.
	maxProbesPerSite = 4
)

var errEmptyFeed = &RefusedError{"This feed has no stories in it."}

var feedHeader = http.Header{"Accept": {"application/rss+xml, application/atom+xml, application/xml;q=0.9, text/xml;q=0.9, text/html;q=0.8, */*;q=0.5"}}

// Probe finds the feeds for an address, which may be a feed or a website, and
// checks that their articles can be read. If there are none, it may offer the
// page itself. The error is a *RefusedError when there's a reason to show.
func (s *Service) Probe(ctx context.Context, raw string) ([]Preview, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "feed:")
	if raw = strings.TrimPrefix(raw, "//"); !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || len(raw) > 2000 {
		return nil, &RefusedError{"Enter the address of a website or feed, such as example.com."}
	}

	p := &probe{Service: s, gate: fetch.NewGate(maxFetches, maxProbesPerSite), tried: map[string]bool{raw: true}, articles: map[string]func() error{}}
	resp, err := s.Fetcher.Get(ctx, raw, feedHeader, maxPageBytes)
	if errors.Is(err, fetch.ErrBlocked) {
		return nil, &RefusedError{"Addresses on your own network can't be used."}
	}
	var page pageLinks
	reason := refusedNoFeed
	if err == nil {
		if f, err := ParseFeed(resp.Body, resp.URL); err == nil {
			found, err := p.checkFeed(ctx, resp.URL.String(), f)
			if err != nil {
				return nil, err
			}
			return s.remember([]Preview{*found}), nil
		}
		u = resp.URL
		p.tried[u.String()] = true
		if page = findLinks(resp); page.text < minArticleChars {
			reason = refusedBrowser
		}
	} else {
		reason = refusal(err)
		// Some sites turn us away from their pages but not from their feed.
		// One that doesn't answer at all isn't worth more waiting.
		var status *fetch.StatusError
		if !errors.As(err, &status) {
			return nil, &RefusedError{reason}
		}
	}

	// What the site advertises is what it wants people to follow.
	found, _, refused := p.checkFeeds(ctx, page.advertised, true)
	if len(found) == 0 {
		// Otherwise there may be a feed in one of the usual places, links to
		// some, or a page that lists them all, itself in a usual place.
		usual, more1, err1 := p.checkFeeds(ctx, commonFeeds(u), false)
		linked, more2, err2 := p.checkFeeds(ctx, page.linked, false)
		listed, _, err3 := p.checkFeeds(ctx, append(more2, more1...), false)
		// The usual places tend to have the same feed, so one is enough. It
		// covers the whole site, unlike most of the others, so it's first.
		found = distinct(slices.Concat(usual[:min(1, len(usual))], linked, listed))
		refused = cmp.Or(refused, err1, err2, err3)
	}
	// Without a feed, the page itself may do. That includes a feed that's
	// empty or closed, and ones that are about something else, as when a
	// site's changelog only mentions the feed of its blog.
	if resp != nil && page.text >= minArticleChars && !page.about(found) {
		preview, err := p.checkPage(ctx, resp)
		if err == nil {
			found = append(found, *preview)
		} else {
			refused = cmp.Or(refused, err)
		}
	}
	if len(found) > 0 {
		return s.remember(found), nil
	}
	if ctx.Err() != nil {
		return nil, &RefusedError{refusedLater}
	}
	return nil, cmp.Or[error](refused, &RefusedError{reason})
}

func refusal(err error) string {
	switch err := statusErr(err); {
	case errors.Is(err, errLocked):
		return refusedLocked
	case errors.Is(err, errGone):
		return "There's no page at this address."
	}
	return refusedLater
}

// probe is one check of an address.
type probe struct {
	*Service
	gate  *fetch.Gate
	tried map[string]bool // addresses, so none is read twice

	articlesMu sync.Mutex
	articles   map[string]func() error // by address: reads it once
}

// checkFeeds returns those of the addresses that are usable feeds, in order,
// and the feed links on those that turned out to be ordinary pages. If no feed
// is usable, the error says why the first one was refused; it's nil if there
// was no feed at all. known is false if the addresses are guesses, where a
// closed door or an empty feed is no surprise.
func (p *probe) checkFeeds(ctx context.Context, urls []string, known bool) (found []Preview, links []string, refused error) {
	type result struct {
		preview *Preview
		links   []string
		err     error
	}
	var results []*result
	var wg sync.WaitGroup
	for _, u := range urls {
		if p.tried[u] || len(results) == maxFeedLinks {
			continue
		}
		p.tried[u] = true
		r := &result{}
		results = append(results, r)
		wg.Go(func() {
			leave, err := p.gate.Enter(ctx, u)
			if err != nil {
				return
			}
			resp, err := p.Fetcher.Get(ctx, u, feedHeader, fetch.MaxBodyBytes)
			leave()
			if err != nil {
				if known && errors.Is(statusErr(err), errLocked) {
					r.err = &RefusedError{refusedLocked}
				}
				return
			}
			f, err := ParseFeed(resp.Body, resp.URL)
			switch {
			case err != nil:
				page := findLinks(resp)
				r.links = append(page.advertised, page.linked...)
			case !strings.HasPrefix(f.Title, "Comments "): // on an article, or for a whole blog
				if r.preview, err = p.checkFeed(ctx, resp.URL.String(), f); known || err != errEmptyFeed {
					r.err = err
				}
			}
		})
	}
	wg.Wait()
	for _, r := range results {
		if r.preview != nil {
			found = append(found, *r.preview)
		}
		links = append(links, r.links...)
		refused = cmp.Or(refused, r.err)
	}
	if found = distinct(found); len(found) > 0 {
		refused = nil
	}
	return found, links, refused
}

// distinct leaves out feeds that repeat an earlier one: many sites have the
// same feed at several addresses, or as both RSS and Atom.
func distinct(list []Preview) []Preview {
	var out []Preview
	for _, p := range list {
		if len(out) == maxFeeds || slices.ContainsFunc(out, func(o Preview) bool { return o.URL == p.URL || slices.Equal(o.keys, p.keys) }) {
			continue
		}
		out = append(out, p)
		// Tell apart feeds with the same name, if one has a section.
		if i := slices.IndexFunc(out, func(o Preview) bool { return o.Title == p.Title }); i < len(out)-1 {
			for _, same := range []*Preview{&out[len(out)-1], &out[i]} {
				if s := feedSection(same.URL); s != "" {
					same.Title += " · " + s
					break
				}
			}
		}
	}
	return out
}

// checkFeed opens a few of a feed's articles. It's refused only if none can
// be read: a feed that links to many sites, such as Hacker News, always has
// some that can't.
func (p *probe) checkFeed(ctx context.Context, feedURL string, f *Feed) (*Preview, error) {
	if len(f.Items) == 0 {
		return nil, errEmptyFeed
	}
	readable, locked, temporary := tally(p.tryArticles(ctx, sampleItems(f.Items)))
	if readable == 0 {
		switch {
		case locked > 0:
			return nil, &RefusedError{refusedLocked}
		case temporary > 0:
			return nil, &RefusedError{"This site's articles couldn't be opened. Try again later."}
		}
		return nil, &RefusedError{"This feed can't be used: its stories have no text to summarize."}
	}
	out := &Preview{URL: feedURL, SiteURL: f.SiteURL, Title: feedTitle(f.Title, feedURL), Mixed: locked > 0}
	for i, it := range f.Items {
		out.keys = append(out.keys, itemKey(it.URL))
		if i < 3 {
			pi := PreviewItem{Title: shorten(it.Title, 150)}
			if !it.Published.IsZero() {
				pi.PublishedAt = it.Published.UnixMilli()
			}
			out.Items = append(out.Items, pi)
		}
	}
	slices.Sort(out.keys)
	return out, nil
}

// tryArticles opens articles to see which can be read.
func (p *probe) tryArticles(ctx context.Context, sample []FeedItem) []error {
	errs := make([]error, len(sample))
	var wg sync.WaitGroup
	for i, it := range sample {
		wg.Go(func() {
			err := p.tryArticle(ctx, it.URL)
			if errors.Is(err, errNoText) && len(it.Text) >= minArticleChars {
				err = nil // the feed itself has enough
			}
			errs[i] = err
		})
	}
	wg.Wait()
	return errs
}

// tryArticle opens an article, but only once: many sites have the same feed at
// several addresses.
func (p *probe) tryArticle(ctx context.Context, url string) error {
	p.articlesMu.Lock()
	try := p.articles[url]
	if try == nil {
		try = sync.OnceValue(func() error {
			leave, err := p.gate.Enter(ctx, url)
			if err != nil {
				return err
			}
			defer leave()
			_, err = readArticle(ctx, p.Fetcher, url)
			return err
		})
		p.articles[url] = try
	}
	p.articlesMu.Unlock()
	return try()
}

// tally counts how many articles could be read, were locked, and might work
// another time.
func tally(errs []error) (readable, locked, temporary int) {
	for _, err := range errs {
		switch {
		case err == nil:
			readable++
		case errors.Is(err, errLocked):
			locked++
		case !permanent(err):
			temporary++
		}
	}
	return readable, locked, temporary
}

// checkPage sees if a page can be followed by itself. Its stories may be
// behind links, as on a news site, or on the page, such as a list of notices.
func (p *probe) checkPage(ctx context.Context, resp *fetch.Response) (*Preview, error) {
	if locked(resp.Body) {
		return nil, &RefusedError{refusedLocked}
	}
	pg := readPage(resp)
	u := *resp.URL
	u.Fragment = ""
	out := &Preview{URL: u.String(), SiteURL: u.String(), Title: pg.title, Page: true}
	named := pg.siteName != "" && fetch.SiteOf("https://"+pg.siteName) != fetch.SiteOf(out.URL)
	if home := strings.Trim(u.Path, "/") == ""; out.Title == "" || home && named {
		out.Title = cmp.Or(pg.siteName, fetch.SiteOf(out.URL))
	} else if home {
		out.Title = nameInTitle(out.Title, fetch.SiteOf(out.URL))
	}
	out.Title = shorten(out.Title, 80)

	headlines, texts := pg.headlines(out.URL)
	if len(headlines) >= minHeadlines {
		sample := spread(headlines, 4)
		errs := p.tryArticles(ctx, sample)
		readable, locked, _ := tally(errs)
		if readable == 0 && locked > 0 {
			return nil, &RefusedError{refusedLocked}
		}
		if readable > 0 {
			out.Mixed = locked > 0
			for i, h := range sample {
				if errs[i] == nil && len(out.Items) < 3 {
					out.Items = append(out.Items, PreviewItem{Title: shorten(h.Title, 150)})
				}
			}
			return out, nil
		}
	}
	chars := 0
	for _, t := range texts {
		if chars += len(t); len(out.Items) < 3 {
			out.Items = append(out.Items, PreviewItem{Title: shorten(t, 150)})
		}
	}
	if chars < minArticleChars {
		return nil, &RefusedError{refusedNoFeed}
	}
	return out, nil
}

// nameInTitle finds a site's name in the title of its homepage, which often
// has a slogan too: "ESPN - Serving Sports Fans" is just "ESPN".
func nameInTitle(title, site string) string {
	domain, _, _ := strings.Cut(site, ".")
	for _, part := range titlePartRe.Split(title, -1) {
		name := strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, part)
		if name != "" && name == strings.ReplaceAll(domain, "-", "") {
			return strings.TrimSpace(part)
		}
	}
	return title
}

// spread picks n items from all over a list. The first links on a page are
// often promotions.
func spread(items []FeedItem, n int) []FeedItem {
	items = items[:min(len(items), 20)]
	var out []FeedItem
	for i := range min(n, len(items)) {
		out = append(out, items[i*len(items)/n])
	}
	return out
}

var (
	titlePartRe = regexp.MustCompile(`\s+[-–—|·:]\s+|:\s+|\s*\|\s*`)
	// feedPartRe matches the parts of a feed's address that only say that it's
	// a feed.
	feedPartRe = regexp.MustCompile(`^(rss[0-9]?|atom|rdf|xml|(rss|outbound)?feeds?|index(-.*)?|)$`)
	sectionRe  = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)
	// notSections don't say what a feed is about.
	notSections = []string{"all", "api", "arc", "article", "articles", "blog", "content", "default", "everything", "full", "headlines", "home", "homepage", "latest", "main",
		"posts", "public", "releases", "search", "stories", "tags", "top", "topstories", "videos"}
	// vagueRe matches titles that don't say whose feed it is.
	vagueRe = regexp.MustCompile(`(?i)^(home ?page|home|blog|((top|latest|breaking|local|all) )?(news|stories|headlines|articles|posts)|(rss )?feed|rss)$`)
)

// feedTitle names a feed. Many sites give the feeds of all their sections the
// same title, so the section is added from an address like /news/local/rss.
func feedTitle(title, feedURL string) string {
	switch title = oneLine(title); {
	case title == "":
		title = fetch.SiteOf(feedURL)
	case vagueRe.MatchString(title):
		title = fetch.SiteOf(feedURL) + " · " + title
	}
	if s := feedSection(feedURL); s != "" && !regexp.MustCompile(`(?i)\b`+s+`\b`).MatchString(title) {
		return shorten(title, 60) + " · " + s
	}
	return shorten(title, 80)
}

// feedSection is the section named in a feed's address, if there is one.
func feedSection(feedURL string) string {
	u, err := url.Parse(feedURL)
	if err != nil {
		return ""
	}
	section := ""
	for _, s := range slices.Backward(strings.Split(u.Path, "/")) {
		if section = strings.TrimSuffix(s, path.Ext(s)); !feedPartRe.MatchString(section) {
			break
		}
	}
	if len(section) < 3 || len(section) > 30 || !sectionRe.MatchString(section) || feedWord(section) || slices.Contains(notSections, section) {
		return ""
	}
	section = strings.ReplaceAll(section, "-", " ")
	return strings.ToUpper(section[:1]) + section[1:]
}

// sampleItems picks the newest articles to try: three, or five from different
// sites if the feed links to several.
func sampleItems(items []FeedItem) []FeedItem {
	var out []FeedItem
	sites := map[string]bool{}
	for _, it := range items {
		if site := fetch.SiteOf(it.URL); !sites[site] && len(out) < 5 {
			sites[site] = true
			out = append(out, it)
		}
	}
	if len(sites) >= 3 {
		return out
	}
	return items[:min(3, len(items))]
}

// pageLinks is what a web page says about feeds.
type pageLinks struct {
	advertised []string        // in its header, for feed readers
	linked     []string        // links that look like a feed, or like a list of them
	text       int             // characters of readable text on the page
	home       bool            // it's the site's homepage
	keys       map[string]bool // everything it links to, as item keys
}

// about reports whether feeds are what someone who enters the page's address
// is after: the site's main feeds for its homepage, and otherwise ones with
// something that's also on the page, or that the page links to.
func (l *pageLinks) about(feeds []Preview) bool {
	return len(feeds) > 0 && (l.home || slices.ContainsFunc(feeds, func(f Preview) bool {
		return slices.Contains(l.linked, f.URL) || slices.ContainsFunc(f.keys, func(k string) bool { return l.keys[k] })
	}))
}

func findLinks(resp *fetch.Response) (out pageLinks) {
	out.home, out.keys = strings.Trim(resp.URL.Path, "/") == "", map[string]bool{}
	doc, base, err := parseHTML(resp)
	if err != nil {
		return out
	}
	add := func(list *[]string, ref string) {
		if u := resolve(base, ref); u != "" && !slices.Contains(*list, u) {
			*list = append(*list, u)
		}
	}
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.TextNode {
			out.text += len(oneLine(n.Data))
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "noscript", "template":
				return
			case "link":
				t := strings.ToLower(attr(n, "type"))
				if slices.Contains(strings.Fields(strings.ToLower(attr(n, "rel"))), "alternate") &&
					(strings.Contains(t, "rss") || strings.Contains(t, "atom") || strings.Contains(t, "rdf") || t == "application/xml" || t == "text/xml") &&
					!strings.Contains(strings.ToLower(attr(n, "title")+attr(n, "href")), "comments") {
					add(&out.advertised, attr(n, "href"))
				}
			case "a":
				out.keys[itemKey(resolve(base, attr(n, "href")))] = true
				if u, err := url.Parse(strings.TrimSpace(attr(n, "href"))); err == nil && looksLikeFeed(u) {
					add(&out.linked, attr(n, "href"))
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(doc)
	return out
}

var feedWordRe = regexp.MustCompile(`(?i)(^|[^a-z])(rss|atom|rdf|(rss|news|outbound)?feeds?)([^a-z]|$)|rss[0-9]?(\.xml)?$`)

func feedWord(s string) bool { return feedWordRe.MatchString(s) }

// looksLikeFeed goes by the words in an address. It's only a hint: whatever
// it finds is read to see if it's a feed.
func looksLikeFeed(u *url.URL) bool {
	first, _, _ := strings.Cut(u.Hostname(), ".")
	return (feedWord(first) || feedWord(u.Path) || feedWord(u.RawQuery)) && !strings.Contains(strings.ToLower(u.Path), "comments")
}

// commonFeeds lists where sites usually keep a feed, or a page that lists
// their feeds. For an address within a site, its section's feed is first.
func commonFeeds(u *url.URL) []string {
	// Arc is the publishing system of many newspapers and TV stations, few of
	// which mention that they have a feed.
	const arc, arcXML = "/arc/outboundfeeds/rss/", "?outputType=xml"
	var out []string
	root := u.Scheme + "://" + u.Host
	if p := strings.Trim(u.EscapedPath(), "/"); p != "" {
		out = append(out, root+"/"+p+"/feed/", root+arc+"category/"+p+"/"+arcXML)
	}
	for _, p := range []string{"/feed/", "/rss", arc + arcXML, "/rss.xml", "/feed.xml", "/atom.xml", "/index.xml", "/index.rss", "/feeds"} {
		out = append(out, root+p)
	}
	return out
}

type probed struct {
	Preview
	at time.Time
}

// remember keeps previews, so adding one of them doesn't check it all again.
func (s *Service) remember(list []Preview) []Preview {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.probed == nil {
		s.probed = map[string]probed{}
	}
	for k, p := range s.probed {
		if time.Since(p.at) > probeKept {
			delete(s.probed, k)
		}
	}
	for _, p := range list {
		s.probed[p.URL] = probed{p, time.Now()}
	}
	return list
}

// Confirm returns the preview of a source's address that Probe returned, checking
// it again if that was a while ago.
func (s *Service) Confirm(ctx context.Context, feedURL string) (*Preview, error) {
	s.mu.Lock()
	p, ok := s.probed[feedURL]
	s.mu.Unlock()
	if ok && time.Since(p.at) < probeKept {
		return &p.Preview, nil
	}
	list, err := s.Probe(ctx, feedURL)
	if err != nil {
		return nil, err
	}
	// Anything else that's there now isn't what the person picked.
	if i := slices.IndexFunc(list, func(p Preview) bool { return p.URL == feedURL }); i >= 0 {
		return &list[i], nil
	}
	return nil, &RefusedError{"What's at this address has changed. Check it again."}
}
