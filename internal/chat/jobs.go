package chat

import (
	"cugachat/internal/store"
	"cugachat/internal/tools/fetch"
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

// newFetchGate limits how many pages one reply reads at the same time.
func newFetchGate() *fetch.Gate { return fetch.NewGate(maxFetches, maxFetchesPerSite) }
