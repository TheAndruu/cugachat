package fetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestAllowed(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "100.101.102.103",
		"0.0.0.0", "255.255.255.255", "::1", "fe80::1", "fc00::1", "fd7a:115c:a1e0::1", "::ffff:192.168.1.1",
		"64:ff9b::c0a8:0101", "224.0.0.1", "2002:c0a8:0101::1",
	}
	for _, s := range blocked {
		if Allowed(netip.MustParseAddr(s)) {
			t.Errorf("%s should be blocked", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "93.184.216.34", "2606:4700:4700::1111"} {
		if !Allowed(netip.MustParseAddr(s)) {
			t.Errorf("%s should be allowed", s)
		}
	}
}

func TestCheckURL(t *testing.T) {
	bad := []string{
		"file:///etc/passwd", "ftp://example.com", "http://localhost/", "http://router.local/", "http://searxng:8080/",
		"http://192.168.1.1/", "http://[::1]/", "http://user:pw@example.com/", "http://box.tailnet.ts.net/",
		"http://metadata.google.internal/",
	}
	for _, s := range bad {
		u, _ := url.Parse(s)
		if checkURL(u) == nil {
			t.Errorf("%s should be rejected", s)
		}
	}
	u, _ := url.Parse("https://example.com/page")
	if err := checkURL(u); err != nil {
		t.Errorf("public URL rejected: %v", err)
	}
}

// The dial-time guard blocks hostnames that resolve to private addresses
// (e.g. DNS rebinding); here a loopback test server stands in.
func TestDialGuardBlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("secret")) }))
	defer srv.Close()
	f := New()
	// Bypass checkURL (which would reject the literal IP) to exercise the dialer.
	req, _ := http.NewRequest("GET", srv.URL, nil)
	_, err := f.client.Do(req)
	if err == nil || !errors.Is(err, ErrBlocked) && !strings.Contains(err.Error(), ErrBlocked.Error()) {
		t.Fatalf("want blocked dial, got %v", err)
	}
}

func TestFetchHTMLToMarkdown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<html><head><title>Birds</title></head><body><nav>menu</nav><article><h1>Pelicans</h1>
			<p>Pelicans are a genus of large water birds that make up the family Pelecanidae. They are characterized by a long beak
			and a large throat pouch used for catching prey and draining water from the scooped-up contents before swallowing.</p>
			<p>They have predominantly pale plumage, the exceptions being the brown and Peruvian pelicans.</p></article></body></html>`))
	}))
	defer srv.Close()
	p, err := NewInsecureForTests().Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Content, "throat pouch") {
		t.Fatalf("content missing: %q", p.Content)
	}
}
