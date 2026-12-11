package chat

import (
	"context"
	"net/url"
	"strings"
	"sync"

	"cugachat/internal/store"
)

const (
	// maxPastedLinks is how many links in a message are read up front.
	maxPastedLinks = 10
	// Pages are read in parallel, but only a few from the same site at once
	// so it doesn't start refusing us.
	maxFetches        = 5
	maxFetchesPerSite = 2
)

// toolResult is what a search or page read produced: the step shown to the
// user and the text for the model.
type toolResult struct {
	step store.ToolStep
	text string
}

// toolJob is one search or page read.
type toolJob struct {
	// parallel jobs all start right away; the others run one after another
	// alongside them. Searches aren't parallel: each one goes to several
	// search engines, which block addresses that send bursts.
	parallel bool
	run      func() toolResult
}

// runJobs runs jobs and calls done for each from this goroutine, in the order
// given, as soon as it and everything before it has finished.
func runJobs(jobs []toolJob, done func(i int, r toolResult)) {
	results := make([]chan toolResult, len(jobs))
	var serial []int
	for i, j := range jobs {
		results[i] = make(chan toolResult, 1)
		if j.parallel {
			go func() { results[i] <- j.run() }()
		} else {
			serial = append(serial, i)
		}
	}
	go func() {
		for _, i := range serial {
			results[i] <- jobs[i].run()
		}
	}()
	for i, ch := range results {
		done(i, <-ch)
	}
}

// fetchGate limits how many pages one reply reads at the same time, overall
// and per site.
type fetchGate struct {
	all   chan struct{}
	mu    sync.Mutex
	sites map[string]chan struct{}
}

func newFetchGate() *fetchGate {
	return &fetchGate{all: make(chan struct{}, maxFetches), sites: map[string]chan struct{}{}}
}

// enter waits for a turn to read rawURL. Call leave when finished.
func (g *fetchGate) enter(ctx context.Context, rawURL string) (leave func(), err error) {
	key := siteOf(rawURL)
	g.mu.Lock()
	site := g.sites[key]
	if site == nil {
		site = make(chan struct{}, maxFetchesPerSite)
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

func siteOf(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
