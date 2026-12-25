package livewire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"cugachat/internal/store"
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
	at          int // where it starts in its parent's text
}

func (e *element) attr(name string) string {
	for _, a := range e.attrs {
		if a.Name.Local == name {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

// base returns what the links in the element are relative to, given the same
// for what's around it.
func (e *element) base(outer *url.URL) *url.URL {
	for _, a := range e.attrs {
		if a.Name.Local == "base" && a.Name.Space == "http://www.w3.org/XML/1998/namespace" {
			if u, err := url.Parse(resolve(outer, a.Value)); err == nil && u.Host != "" {
				return u
			}
		}
	}
	return outer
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
	text := e.text.String()
	if len(e.kids) == 0 {
		return text
	}
	var b strings.Builder
	done := 0
	for _, k := range e.kids {
		gap := "\n"
		if inlineTags[strings.ToLower(k.name)] {
			gap = ""
		}
		b.WriteString(text[done:k.at] + gap + k.deepText() + gap)
		done = k.at
	}
	b.WriteString(text[done:])
	return b.String()
}

const (
	maxFeedDepth = 60
	maxFeedFlaws = 50 // each can mean going through the whole feed once more
	maxItemTitle = 300
)

var (
	xmlCharsetRe = regexp.MustCompile(`^\s*<\?xml\s[^>]*?\bencoding\s*=\s*["']([\w.:-]+)["']`)
	charRefRe    = regexp.MustCompile(`&#(x[0-9a-fA-F]+|[0-9]+);`)
	strayTagRe   = regexp.MustCompile(`<([^A-Za-z_:/!?])`)
	feedTagRe    = regexp.MustCompile(`(?i)<([\w.-]+:)?(rss|feed|rdf)\b`)
	nextItemRe   = regexp.MustCompile(`<(\w+:)?(item|entry)[\s>]`)
)

// cleanXML removes what the XML parser would stop at, but feeds have all the
// same: characters that XML doesn't allow, and a "<" that isn't part of a tag.
func cleanXML(body []byte) []byte {
	allowed := func(r rune) bool {
		return r == '\t' || r == '\n' || r == '\r' || r >= ' ' && r < 0xfffe && !utf16.IsSurrogate(r) || r > 0xffff && r <= unicode.MaxRune
	}
	body = bytes.Map(func(r rune) rune {
		if allowed(r) {
			return r
		}
		return -1
	}, body)
	body = charRefRe.ReplaceAllFunc(body, func(ref []byte) []byte {
		digits, base := string(ref[2:len(ref)-1]), 10
		if digits[0] == 'x' {
			digits, base = digits[1:], 16
		}
		if n, err := strconv.ParseInt(digits, base, 32); err != nil || !allowed(rune(n)) {
			return nil
		}
		return ref
	})
	return strayTagRe.ReplaceAll(body, []byte("&lt;$1"))
}

func newXMLDecoder(body []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(body))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // it's UTF-8 by now
	return d
}

func parseXML(body []byte) (*element, error) {
	body = bytes.TrimLeft(cleanXML(body), " \t\r\n")
	root := &element{}
	stack := []*element{root}
	d := newXMLDecoder(body)
	for flaws := 0; ; {
		at := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// A story that's broken shouldn't hide the ones after it. If there
			// are none, the feed was cut off, and those before it are fine.
			next := nextItemRe.FindIndex(body[min(at+1, len(body)):])
			if flaws++; next == nil || flaws > maxFeedFlaws {
				break
			}
			for len(stack) > 1 && !slices.Contains([]string{"channel", "feed", "RDF"}, stack[len(stack)-1].name) {
				stack = stack[:len(stack)-1]
			}
			body = body[at+1+next[0]:]
			d = newXMLDecoder(body)
			continue
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			e := &element{space: t.Name.Space, name: t.Name.Local, attrs: slices.Clone(t.Attr), at: top.text.Len()}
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
	if len(root.kids) == 0 {
		return nil, errNotFeed
	}
	return root.kids[0], nil
}

// ParseFeed reads RSS (0.9x, 1.0 and 2.0) and Atom. base is the feed's
// address, for resolving relative links.
func ParseFeed(body []byte, base *url.URL) (*Feed, error) {
	contentType := ""
	if m := xmlCharsetRe.FindSubmatch(body); m != nil {
		contentType = "text/xml; charset=" + string(m[1])
	}
	body = toUTF8(body, contentType)
	// Don't build a tree of a whole web page just to reject it.
	if !feedTagRe.Match(body[:min(len(body), 2048)]) {
		return nil, errNotFeed
	}
	root, err := parseXML(body)
	if err != nil {
		return nil, errNotFeed
	}
	f := &Feed{}
	base = root.base(base)
	var items []*element
	switch root.name {
	case "rss", "RDF":
		channels := root.all("channel")
		if len(channels) == 0 {
			return nil, errNotFeed
		}
		c := channels[0]
		base = c.base(base)
		f.Title, f.SiteURL = plainText(c.value("title")), resolve(base, c.value("link"))
		// RSS 1.0 puts the items beside the channel.
		items = append(c.all("item"), root.all("item")...)
	case "feed":
		f.Title, f.SiteURL = plainText(root.value("title")), atomLink(root, base)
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
	base = e.base(base)
	link := e.value("link")
	if link == "" {
		link = atomLink(e, base)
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
	it.Title = shorten(it.Title, maxItemTitle)
	it.Published = parseDate(e.value("pubDate", "published", "date", "updated", "issued"))
	it.ImageURL = resolve(itemURL, itemImage(e, htmls))
	return it, true
}

// atomLink finds the page an Atom feed or entry is about.
func atomLink(e *element, base *url.URL) string {
	for _, l := range e.all("link") {
		if rel := l.attr("rel"); (rel == "" || rel == "alternate") && l.attr("href") != "" {
			return resolve(l.base(base), l.attr("href"))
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

// zones are the abbreviations that feeds use. Go only understands the server's
// own and GMT. Where one means several zones, it's the most likely one.
var zones = map[string]string{"GMT": "+0000", "UTC": "+0000", "UT": "+0000", "Z": "+0000", "WET": "+0000",
	"EST": "-0500", "EDT": "-0400", "ET": "-0500", "CST": "-0600", "CDT": "-0500", "CT": "-0600", "MST": "-0700", "MDT": "-0600", "MT": "-0700",
	"PST": "-0800", "PDT": "-0700", "PT": "-0800", "AKST": "-0900", "AKDT": "-0800", "HST": "-1000", "AST": "-0400", "ADT": "-0300",
	"BST": "+0100", "WEST": "+0100", "CET": "+0100", "CEST": "+0200", "EET": "+0200", "EEST": "+0300", "SAST": "+0200", "MSK": "+0300",
	"IST": "+0530", "SGT": "+0800", "HKT": "+0800", "AWST": "+0800", "JST": "+0900", "KST": "+0900", "ACST": "+0930", "ACDT": "+1030",
	"AEST": "+1000", "AEDT": "+1100", "NZST": "+1200", "NZDT": "+1300"}

// These bring a date in capitals into the form of dateLayouts.
var (
	dateMarks = strings.NewReplacer(",", " ", ". ", " ")
	// The weekday adds nothing, and is sometimes wrong, misspelled or in
	// another language: before "24 Dec", any word is one.
	weekdayRe  = regexp.MustCompile(`^(?:(?:MON|TUE|WED|THU|FRI|SAT|SUN)[A-Z]*\s+|[A-Z]+\s+(\d+[\s-]+[A-Z]|\d{4}-))`)
	septRe     = regexp.MustCompile(`\bSEPT\b`)
	isoTimeRe  = regexp.MustCompile(`^(\d{4}-\d\d-\d\d)T`)
	dateNoteRe = regexp.MustCompile(`\s*\([^)]*\)$`)
	halfDayRe  = regexp.MustCompile(`(:\d\d)\s*([AP])\.?M\b\.?`)
	offsetRe   = regexp.MustCompile(`(:\d\d(?:\.\d+)?(?: [AP]M)?)\s*(?:GMT|UTC)?\s*([+-]\d\d):?(\d\d)$`)
	zoneRe     = regexp.MustCompile(`(:\d\d(?:\.\d+)?(?: [AP]M)?)\s*([A-Z]{1,5})$`)
)

var dateLayouts = func() (out []string) {
	for _, day := range []string{"2 Jan 2006", "2 January 2006", "2 Jan 06", "2-Jan-2006", "2-Jan-06", "Jan 2 2006", "January 2 2006", "2006-01-02"} {
		for _, clock := range []string{" 15:04:05", " 15:04", " 3:04:05 PM", " 3:04 PM"} {
			out = append(out, day+clock+" -0700", day+clock)
		}
		out = append(out, day)
	}
	return out
}()

// parseDate returns the zero time for what it can't read. That includes dates
// like 12/11/2026, which could be either of two days.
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
	s = oneLine(dateMarks.Replace(strings.ToUpper(s)))
	s = septRe.ReplaceAllString(weekdayRe.ReplaceAllString(s, "$1"), "SEP")
	s = dateNoteRe.ReplaceAllString(isoTimeRe.ReplaceAllString(s, "$1 "), "")
	s = halfDayRe.ReplaceAllString(s, "$1 ${2}M")
	s = offsetRe.ReplaceAllString(s, "$1 $2$3")
	if m := zoneRe.FindStringSubmatch(s); m != nil && m[2] != "AM" && m[2] != "PM" {
		// With a zone nobody knows, the time is still right to within a day.
		s = strings.TrimSpace(strings.TrimSuffix(s, m[2]) + " " + zones[m[2]])
	}
	s = oneLine(s)
	for _, layout := range dateLayouts {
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

// linkRest is what itemKey leaves out of a link, but may matter if the page
// has several items: the part after "#", and the parameters with names that
// aren't only used for tracking.
func linkRest(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q := u.Query()
	return strings.Join([]string{u.Fragment, q.Get("ref"), q.Get("source")}, " ")
}

// hashKey makes the end of a key for something that a link alone doesn't
// identify.
func hashKey(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "#" + hex.EncodeToString(sum[:6])
}

// sharedPage takes a key that ends with a hashKey apart. shared is false for
// one that's only a link.
func sharedPage(key string) (page string, shared bool) {
	page, _, shared = strings.Cut(key, "#")
	return page, shared
}

// itemKeys returns the key of each of a feed's items. That's their link, so the
// same story in two feeds is recognized. But in some feeds, such as those of a
// changelog or a list of alerts, many items link to the same page. Those are
// told apart by the rest of the link and their titles.
//
// stored is what's known from the same feed, by key: feeds that list just the
// latest item only show over time that they're of this kind.
func (f *Feed) itemKeys(feedURL string, stored map[string]store.LiveItem) []string {
	shared := map[string]bool{itemKey(feedURL): true, itemKey(f.SiteURL): true}
	for k := range stored {
		if page, ok := sharedPage(k); ok {
			shared[page] = true
		}
	}
	id := func(it FeedItem) string { return linkRest(it.URL) + "\n" + it.Title }
	first := map[string]string{}
	for _, it := range f.Items {
		k := itemKey(it.URL)
		if other, found := first[k]; !found {
			first[k] = id(it)
		} else if other != id(it) {
			shared[k] = true
		}
		// With the same rest, it's most likely an edited headline.
		if old, found := stored[k]; found && old.Title != it.Title && linkRest(old.URL) != linkRest(it.URL) {
			shared[k] = true
		}
	}
	keys := make([]string, len(f.Items))
	for i, it := range f.Items {
		keys[i] = itemKey(it.URL)
		// One that was there before the page got others keeps its key.
		if old, found := stored[keys[i]]; shared[keys[i]] && (!found || old.Title != it.Title) {
			keys[i] += hashKey(id(it))
		}
	}
	return keys
}

// sharedLinks returns a function that reports whether several items have the
// very same link, or it's the site or the feed itself. What's there isn't about
// any one of them. The arguments are those of itemKeys.
func (f *Feed) sharedLinks(feedURL string, stored map[string]store.LiveItem) func(link string) bool {
	spot := func(link string) string { return itemKey(link) + " " + linkRest(link) }
	titles, shared := map[string]string{}, map[string]bool{spot(feedURL): true, spot(f.SiteURL): true}
	add := func(link, title string) {
		k := spot(link)
		if other, found := titles[k]; found && other != title {
			shared[k] = true
		}
		titles[k] = title
	}
	for _, it := range stored {
		add(it.URL, it.Title)
	}
	for _, it := range f.Items {
		add(it.URL, it.Title)
	}
	return func(link string) bool { return shared[spot(link)] }
}
