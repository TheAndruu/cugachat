// Package fetch retrieves web pages for the model, guarding against SSRF.
//
// CugaChat runs inside a home network and a tailnet, so a model (or a
// pasted link) must never be able to make the server reach a router admin
// page, another container, or a Tailscale peer. Every TCP connection is
// checked against the IP actually being dialed, which also defeats DNS
// rebinding, and redirects go through the same dialer.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"codeberg.org/readeck/go-readability/v2"
	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"

	"cugachat/internal/textextract"
)

const (
	MaxBodyBytes = 5 << 20
	Timeout      = 15 * time.Second
	// MaxOutputChars bounds what is handed to the model (~5k tokens).
	MaxOutputChars = 20_000
)

var (
	ErrBlocked  = errors.New("destination is not allowed (private or local network address)")
	ErrTooLarge = errors.New("page is too large")
)

var blockedPrefixes = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8",           // "this" network
		"100.64.0.0/10",       // CGNAT, includes Tailscale addresses
		"192.0.0.0/24",        // IETF protocol assignments
		"192.0.2.0/24",        // TEST-NET-1
		"198.18.0.0/15",       // benchmarking
		"198.51.100.0/24",     // TEST-NET-2
		"203.0.113.0/24",      // TEST-NET-3
		"240.0.0.0/4",         // reserved, includes broadcast
		"64:ff9b::/96",        // NAT64 can map to private IPv4
		"64:ff9b:1::/48",      // local-use NAT64
		"100::/64",            // discard-only
		"2001:db8::/32",       // documentation
		"2002::/16",           // 6to4 can embed private IPv4
		"fd7a:115c:a1e0::/48", // Tailscale IPv6 (also covered by fc00::/7)
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Allowed reports whether ip is a public unicast address.
func Allowed(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func dialControl(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !Allowed(ip) {
		return ErrBlocked
	}
	return nil
}

type Fetcher struct {
	client *http.Client
	// AllowPrivate disables the guard (tests only).
	AllowPrivate bool
}

func New() *Fetcher {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: dialControl}
	tr := &http.Transport{
		Proxy:                 nil, // never route through an env proxy; the guard must see the real destination
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: Timeout,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
	}
	return &Fetcher{client: &http.Client{
		Transport: tr,
		Timeout:   Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return checkURL(req.URL)
		},
	}}
}

// NewInsecureForTests returns a fetcher without the private-address guard.
func NewInsecureForTests() *Fetcher {
	return &Fetcher{client: &http.Client{Timeout: Timeout}, AllowPrivate: true}
}

func checkURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("only http and https links can be fetched")
	}
	if u.User != nil {
		return errors.New("links with credentials are not fetched")
	}
	if u.Hostname() == "" {
		return errors.New("missing host")
	}
	// Literal IPs are rejected early for a clearer error; hostnames are
	// checked at dial time against the resolved address.
	if ip, err := netip.ParseAddr(strings.Trim(u.Hostname(), "[]")); err == nil && !Allowed(ip) {
		return ErrBlocked
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".ts.net") || !strings.Contains(h, ".") {
		return ErrBlocked
	}
	return nil
}

type Page struct {
	URL     string
	Title   string
	Content string // markdown or plain text
}

// StatusError is an HTTP error from the site.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("fetch failed: HTTP %d", e.Code) }

// Response is a downloaded page, feed or image.
type Response struct {
	URL    *url.URL // after redirects
	Status int      // 2xx, or 304 for a conditional request
	Header http.Header
	Type   string // media type, without parameters
	Body   []byte
}

// Get downloads rawURL as is, up to maxBytes. header is added to the request
// and may replace the default Accept. An HTTP error is a *StatusError.
func (f *Fetcher) Get(ctx context.Context, rawURL string, header http.Header, maxBytes int) (*Response, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if !f.AllowPrivate {
		if err := checkURL(u); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	// A generic UA: no identifying details about the deployment or its users.
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; CugaChat/1.0)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,application/pdf;q=0.9,*/*;q=0.5")
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrBlocked) {
			return nil, ErrBlocked
		}
		return nil, fmt.Errorf("fetch failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, &StatusError{resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("fetch failed: %w", err)
	}
	if len(body) > maxBytes {
		return nil, fmt.Errorf("%w: more than %d MB", ErrTooLarge, maxBytes>>20)
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if ct == "" {
		ct = http.DetectContentType(body)
		ct, _, _ = mime.ParseMediaType(ct)
	}
	return &Response{URL: resp.Request.URL, Status: resp.StatusCode, Header: resp.Header, Type: ct, Body: body}, nil
}

// Fetch downloads rawURL and returns readable text.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (*Page, error) {
	resp, err := f.Get(ctx, rawURL, nil, MaxBodyBytes)
	if err != nil {
		return nil, err
	}
	final, ct, body := resp.URL, resp.Type, resp.Body
	page := &Page{URL: final.String()}
	switch {
	case ct == "text/html" || ct == "application/xhtml+xml":
		page.Title, page.Content, err = htmlToMarkdown(body, final)
	case ct == "application/pdf":
		page.Content, err = textextract.PDF(body)
	case strings.HasPrefix(ct, "text/") || ct == "application/json" || ct == "application/xml":
		page.Content, err = textextract.PlainText(body)
	default:
		return nil, fmt.Errorf("unsupported content type %q", ct)
	}
	if err != nil {
		return nil, err
	}
	page.Content = textextract.Truncate(page.Content, MaxOutputChars)
	return page, nil
}

func htmlToMarkdown(body []byte, pageURL *url.URL) (title, md string, err error) {
	article, err := readability.FromReader(strings.NewReader(string(body)), pageURL)
	var htmlSrc string
	if err == nil {
		title = article.Title()
		var sb strings.Builder
		if err := article.RenderHTML(&sb); err == nil {
			htmlSrc = sb.String()
		}
	}
	if strings.TrimSpace(htmlSrc) == "" {
		htmlSrc = string(body) // readability found nothing; convert the whole page
	}
	md, err = htmltomarkdown.ConvertString(htmlSrc, converter.WithDomain(pageURL.Scheme+"://"+pageURL.Host))
	if err != nil {
		return title, "", fmt.Errorf("could not convert page: %w", err)
	}
	md = textextract.Clean(md)
	if md == "" {
		return title, "", errors.New("page has no readable text")
	}
	return title, md, nil
}
