package livewire

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html/charset"
)

// Feed is a parsed RSS or Atom feed.
type Feed struct {
	Title   string
	SiteURL string
	Items   []FeedItem // newest first; undated ones keep their order, on top
}

type FeedItem struct {
	Title     string
	URL       string
	Text      string // plain text of whatever the feed includes, from a blurb to the full article
	ImageURL  string
	Published time.Time // zero if the feed doesn't say
}

var (
	errNotFeed = errors.New("not an RSS or Atom feed")
	// errWebPage is what a site's test for human visitors looks like, as well
	// as a feed that was replaced by a page.
	errWebPage = errors.New("got a web page instead of a feed")
)

// element is a feed's XML as a tree. Feeds mix several vocabularies and often
// break the rules of each, so they're read leniently, mostly by local name.
type element struct {
	space, name string
	attrs       []xml.Attr
	text        strings.Builder
	kids        []*element
}

func (e *element) attr(name string) string {
	for _, a := range e.attrs {
		if a.Name.Local == name {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

// media reports whether the element is from Media RSS, whose names (title,
// description, content) clash with RSS's and Atom's own.
func (e *element) media() bool {
	return e.space == "media" || strings.Contains(e.space, "search.yahoo.com/mrss")
}

// itunes elements clash the same way.
func (e *element) itunes() bool {
	return e.space == "itunes" || strings.Contains(e.space, "itunes.com")
}

func (e *element) all(names ...string) []*element {
	var out []*element
	for _, k := range e.kids {
		if slices.Contains(names, k.name) && !k.media() && !k.itunes() {
			out = append(out, k)
		}
	}
	return out
}

// value is the text of the first non-empty child with one of the names,
// trying the names in order.
func (e *element) value(names ...string) string {
	for _, n := range names {
		for _, k := range e.all(n) {
			if t := strings.TrimSpace(k.deepText()); t != "" {
				return t
			}
		}
	}
	return ""
}

// deepText includes the text of child elements: Atom allows inline XHTML.
func (e *element) deepText() string {
	if len(e.kids) == 0 {
		return e.text.String()
	}
	parts := []string{e.text.String()}
	for _, k := range e.kids {
		parts = append(parts, k.deepText())
	}
	return strings.Join(parts, " ")
}

const maxFeedDepth = 60

func parseXML(body []byte) (*element, error) {
	body = bytes.TrimLeft(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")), " \t\r\n")
	d := xml.NewDecoder(bytes.NewReader(body))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charset.NewReaderLabel
	root := &element{}
	stack := []*element{root}
	for {
		tok, err := d.Token()
		if err != nil {
			// Feeds cut off or broken near the end still have good items.
			if err != io.EOF && len(root.kids) == 0 {
				return nil, err
			}
			break
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			e := &element{space: t.Name.Space, name: t.Name.Local, attrs: slices.Clone(t.Attr)}
			top.kids = append(top.kids, e)
			if stack = append(stack, e); len(stack) > maxFeedDepth {
				return nil, errNotFeed
			}
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			top.text.Write(t)
		}
	}
	for _, k := range root.kids {
		return k, nil
	}
	return nil, errNotFeed
}

// ParseFeed reads RSS (0.9x, 1.0 and 2.0) and Atom. base is the feed's
// address, for resolving relative links.
func ParseFeed(body []byte, base *url.URL) (*Feed, error) {
	// Don't build a tree of a whole web page just to reject it.
	head := bytes.ToLower(body[:min(len(body), 2048)])
	if !bytes.Contains(head, []byte("<rss")) && !bytes.Contains(head, []byte("<feed")) && !bytes.Contains(head, []byte("rdf")) {
		return nil, errNotFeed
	}
	root, err := parseXML(body)
	if err != nil {
		return nil, errNotFeed
	}
	f := &Feed{}
	var items []*element
	switch root.name {
	case "rss", "RDF":
		channels := root.all("channel")
		if len(channels) == 0 {
			return nil, errNotFeed
		}
		c := channels[0]
		f.Title, f.SiteURL = plainText(c.value("title")), resolve(base, c.value("link"))
		// RSS 1.0 puts the items beside the channel.
		items = append(c.all("item"), root.all("item")...)
	case "feed":
		f.Title, f.SiteURL = plainText(root.value("title")), resolve(base, atomLink(root))
		items = root.all("entry")
	default:
		return nil, errNotFeed
	}
	for _, e := range items {
		if it, ok := parseItem(e, base); ok {
			f.Items = append(f.Items, it)
		}
	}
	slices.SortStableFunc(f.Items, func(a, b FeedItem) int {
		if a.Published.IsZero() || b.Published.IsZero() {
			return boolCmp(b.Published.IsZero(), a.Published.IsZero())
		}
		return b.Published.Compare(a.Published)
	})
	return f, nil
}

func boolCmp(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func parseItem(e *element, base *url.URL) (FeedItem, bool) {
	link := e.value("link")
	if link == "" {
		link = atomLink(e)
	}
	if link == "" {
		// An RSS guid is a link unless it says it isn't.
		for _, g := range e.all("guid") {
			if t := strings.TrimSpace(g.text.String()); g.attr("isPermaLink") != "false" && strings.HasPrefix(t, "http") {
				link = t
			}
		}
	}
	it := FeedItem{Title: oneLine(plainText(e.value("title"))), URL: resolve(base, link)}
	if it.URL == "" {
		return it, false
	}
	itemURL, _ := url.Parse(it.URL)
	var htmls []string
	for _, n := range []string{"encoded", "content", "description", "summary"} {
		if v := e.value(n); v != "" {
			htmls = append(htmls, v)
			if t := plainText(v); len(t) > len(it.Text) {
				it.Text = t
			}
		}
	}
	if it.Title == "" {
		// Microblogs have no titles.
		if it.Title = shorten(oneLine(it.Text), 100); it.Title == "" {
			return it, false
		}
	}
	it.Published = parseDate(e.value("pubDate", "published", "date", "updated", "issued"))
	it.ImageURL = resolve(itemURL, itemImage(e, htmls))
	return it, true
}

// atomLink finds the page an Atom feed or entry is about.
func atomLink(e *element) string {
	for _, l := range e.all("link") {
		if rel := l.attr("rel"); (rel == "" || rel == "alternate") && l.attr("href") != "" {
			return l.attr("href")
		}
	}
	return ""
}

var imgSrcRe = regexp.MustCompile(`(?i)<img\b[^>]*?\ssrc\s*=\s*["']([^"']+)["']`)

func itemImage(e *element, htmls []string) string {
	best, bestWidth := "", -1
	var visit func(*element)
	visit = func(m *element) {
		for _, k := range m.kids {
			if !k.media() {
				continue
			}
			u := k.attr("url")
			image := k.name == "thumbnail" || k.name == "content" &&
				(k.attr("medium") == "image" || strings.HasPrefix(k.attr("type"), "image/") || k.attr("medium") == "" && k.attr("type") == "" && imageExt(u))
			if u != "" && image {
				if w := atoi(k.attr("width")); w > bestWidth {
					best, bestWidth = u, w
				}
			}
			visit(k) // media:group, and thumbnails inside media:content
		}
	}
	visit(e)
	if best != "" {
		return best
	}
	for _, k := range e.all("enclosure", "link") {
		if strings.HasPrefix(k.attr("type"), "image/") && (k.name == "enclosure" || k.attr("rel") == "enclosure") {
			if u := k.attr("url"); u != "" {
				return u
			}
			return k.attr("href")
		}
	}
	for _, h := range htmls {
		if m := imgSrcRe.FindStringSubmatch(h); m != nil && !strings.HasPrefix(m[1], "data:") {
			return unescape(m[1])
		}
	}
	return ""
}

func imageExt(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return true
	}
	return false
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' || n > 1e6 {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// resolve makes ref absolute; "" unless it's then a web address.
func resolve(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

// Go only understands the server's own zone abbreviations and GMT.
var zones = strings.NewReplacer(" EST", " -0500", " EDT", " -0400", " CST", " -0600", " CDT", " -0500",
	" MST", " -0700", " MDT", " -0600", " PST", " -0800", " PDT", " -0700", " GMT", " +0000", " UTC", " +0000", " UT", " +0000", " Z", " +0000",
	" BST", " +0100", " CEST", " +0200", " CET", " +0100")

var weekdayRe = regexp.MustCompile(`^[A-Za-z]+,?\s+(\d)`)

func parseDate(s string) time.Time {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	// The weekday adds nothing, and is sometimes wrong or misspelled.
	s = zones.Replace(weekdayRe.ReplaceAllString(s, "$1"))
	for _, layout := range []string{"2 Jan 2006 15:04:05 -0700", "2 Jan 2006 15:04 -0700", "2 January 2006 15:04:05 -0700", "2 Jan 06 15:04:05 -0700", "2 Jan 06 15:04 -0700",
		"2006-01-02 15:04:05 -0700", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2 Jan 2006 15:04:05", "2 Jan 2006", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// itemKey reduces a link to what identifies the story, so the same story in
// two feeds, or with different tracking codes, is recognized.
func itemKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	for k := range q {
		l := strings.ToLower(k)
		if strings.HasPrefix(l, "utm_") || strings.HasPrefix(l, "at_") || slices.Contains(
			[]string{"fbclid", "gclid", "mc_cid", "mc_eid", "ref", "source", "cmpid", "ito", "ns_mchannel", "ns_source", "ns_campaign", "smid", "partner", "traffic_source"}, l) {
			q.Del(k)
		}
	}
	key := strings.TrimPrefix(strings.ToLower(u.Host), "www.") + strings.TrimRight(u.EscapedPath(), "/")
	if enc := q.Encode(); enc != "" {
		key += "?" + enc
	}
	return key
}
