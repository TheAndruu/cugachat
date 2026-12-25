package livewire

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"codeberg.org/readeck/go-readability/v2"

	"cugachat/internal/textextract"
	"cugachat/internal/tools/fetch"
)

const (
	// maxArticleChars is as much of an article as is kept.
	maxArticleChars = 12_000
	// minArticleChars is the least text worth summarizing.
	minArticleChars = 250
)

var (
	// errLocked means the site won't let us read the article: it needs a
	// subscription, or the site turns automated readers away. Sites rarely
	// say which.
	errLocked = problem("needs a subscription or blocks automated readers")
	// errNoText means there is no article to read, e.g. a video page.
	errNoText = problem("has no readable text")
	// errGone means the page doesn't exist.
	errGone = problem("page not found")
	// errOld means that it isn't news.
	errOld = problem("is more than a week old")
)

// permanent reports whether trying again later won't help.
func permanent(err error) bool {
	return errors.Is(err, errLocked) || errors.Is(err, errNoText) || errors.Is(err, errGone) || errors.Is(err, errOld) || errors.Is(err, fetch.ErrBlocked)
}

type article struct {
	Text      string
	ImageURL  string
	Published time.Time // zero if the page doesn't say, like Modified
	Modified  time.Time
}

// lockedRe matches what publishers put in a page to tell search engines that
// the article is for subscribers.
var lockedRe = regexp.MustCompile(`(?i)"isAccessibleForFree"\s*:\s*"?false|<meta[^>]+content_tier["'][^>]+content=["']locked|<meta[^>]+content=["']locked["'][^>]+content_tier`)

// locked reports whether a page says that it needs a subscription. Looking for
// the words first is a lot faster: the expression alone takes longer than
// finding the article.
func locked(body []byte) bool {
	low := bytes.ToLower(body)
	return (bytes.Contains(low, []byte("isaccessibleforfree")) || bytes.Contains(low, []byte("content_tier"))) && lockedRe.Match(body)
}

// statusErr sorts HTTP errors into the kinds above; others are temporary.
func statusErr(err error) error {
	var se *fetch.StatusError
	if errors.As(err, &se) {
		switch se.Code {
		case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusUnavailableForLegalReasons:
			return errLocked
		case http.StatusNotFound, http.StatusGone:
			return errGone
		}
	}
	return err
}

// noPanic turns a panic into an error. Anything can be on the web, and the
// libraries that take it apart aren't ready for all of it. This runs in the
// background, where a panic would bring down the whole server.
func noPanic(err *error, instead error) {
	if recover() != nil {
		*err = instead
	}
}

// articleDates says when an article was published and last changed. The parser
// panics on some dates; the article is fine without them.
func articleDates(doc *readability.Article) (published, modified time.Time) {
	defer func() { _ = recover() }()
	published, _ = doc.PublishedTime()
	modified, _ = doc.ModifiedTime()
	return published, modified
}

// articles reads each article once, however many feeds link to it.
type articles struct {
	fetcher *fetch.Fetcher
	gate    *fetch.Gate

	mu    sync.Mutex
	byKey map[string]func() (*article, error)
}

func newArticles(f *fetch.Fetcher, g *fetch.Gate) *articles {
	return &articles{fetcher: f, gate: g, byKey: map[string]func() (*article, error){}}
}

func (a *articles) read(ctx context.Context, url string) (*article, error) {
	key := itemKey(url)
	a.mu.Lock()
	read := a.byKey[key]
	if read == nil {
		read = sync.OnceValues(func() (*article, error) {
			leave, err := a.gate.Enter(ctx, url)
			if err != nil {
				return nil, err
			}
			defer leave()
			return readArticle(ctx, a.fetcher, url)
		})
		a.byKey[key] = read
	}
	a.mu.Unlock()
	return read()
}

// readArticle downloads an article and finds its text and main picture.
func readArticle(ctx context.Context, f *fetch.Fetcher, rawURL string) (a *article, err error) {
	defer noPanic(&err, errNoText)
	resp, err := f.Get(ctx, rawURL, nil, maxPageBytes)
	if err != nil {
		return nil, statusErr(err)
	}
	a = &article{}
	switch resp.Type {
	case "text/html", "application/xhtml+xml":
		if locked(resp.Body) {
			return nil, errLocked
		}
		// The library can parse it too, but it guesses the charset.
		root, _, err := parseHTML(resp)
		if err != nil {
			return nil, errNoText
		}
		parser := readability.NewParser()
		doc, err := parser.ParseAndMutate(root, resp.URL)
		if err != nil {
			return nil, errNoText
		}
		a.ImageURL = resolve(resp.URL, doc.ImageURL())
		a.Published, a.Modified = articleDates(&doc)
		var b strings.Builder
		if doc.Node != nil && doc.RenderText(&b) == nil {
			a.Text = cleanSpace(b.String())
		}
	case "application/pdf":
		if a.Text, err = textextract.PDF(resp.Body); err != nil {
			return nil, errNoText
		}
	case "text/plain", "text/markdown":
		if a.Text, err = textextract.PlainText(resp.Body); err != nil {
			return nil, errNoText
		}
	default:
		return nil, errNoText
	}
	a.Text = shorten(a.Text, maxArticleChars)
	if len(a.Text) < minArticleChars {
		return a, errNoText
	}
	return a, nil
}
