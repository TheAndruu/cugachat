package fetch

import (
	"context"
	"net/url"
	"strings"
	"sync"
)

// Gate limits how many pages are read at the same time, overall and per site,
// so sites don't start refusing us.
type Gate struct {
	perSite int
	all     chan struct{}
	mu      sync.Mutex
	sites   map[string]chan struct{}
}

func NewGate(overall, perSite int) *Gate {
	return &Gate{perSite: perSite, all: make(chan struct{}, overall), sites: map[string]chan struct{}{}}
}

// Enter waits for a turn to read rawURL. Call leave when finished.
func (g *Gate) Enter(ctx context.Context, rawURL string) (leave func(), err error) {
	key := SiteOf(rawURL)
	g.mu.Lock()
	site := g.sites[key]
	if site == nil {
		site = make(chan struct{}, g.perSite)
		g.sites[key] = site
	}
	g.mu.Unlock()
	// Site first, so links queued behind a busy site don't use up the
	// overall slots.
	select {
	case site <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case g.all <- struct{}{}:
	case <-ctx.Done():
		<-site
		return nil, ctx.Err()
	}
	return func() { <-g.all; <-site }, nil
}

// SiteOf is a link's host name, without "www.".
func SiteOf(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
