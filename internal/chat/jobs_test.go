package chat

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"cugachat/internal/store"
	"cugachat/internal/tools/fetch"
)

// Fetches overlap, searches don't, and results come back in order.
func TestRunJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		job := func(name string, parallel bool, d time.Duration) toolJob {
			return toolJob{parallel: parallel, run: func() toolResult {
				time.Sleep(d)
				return toolResult{store.ToolStep{Input: name}, name}
			}}
		}
		start := time.Now()
		var got []string
		runJobs([]toolJob{
			job("f1", true, 5*time.Second),
			job("s1", false, 2*time.Second),
			job("f2", true, time.Second),
			job("s2", false, 2*time.Second),
			job("s3", false, 2*time.Second),
		}, func(i int, r toolResult) {
			got = append(got, fmt.Sprintf("%d:%s@%v", i, r.text, time.Since(start)))
		})
		want := []string{"0:f1@5s", "1:s1@5s", "2:f2@5s", "3:s2@5s", "4:s3@6s"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	runJobs(nil, func(int, toolResult) { t.Fatal("done called without jobs") })
}

func TestFetchGate(t *testing.T) {
	elapsed := func(urls []string) time.Duration {
		gate := newFetchGate()
		var jobs []toolJob
		for _, u := range urls {
			jobs = append(jobs, toolJob{parallel: true, run: func() toolResult {
				leave, err := gate.enter(context.Background(), u)
				if err != nil {
					t.Error(err)
					return toolResult{}
				}
				defer leave()
				time.Sleep(time.Second)
				return toolResult{}
			}})
		}
		start := time.Now()
		runJobs(jobs, func(int, toolResult) {})
		return time.Since(start)
	}
	synctest.Test(t, func(t *testing.T) {
		var sites, same []string
		for i := range 10 {
			sites = append(sites, fmt.Sprintf("https://site%d.example/", i))
			same = append(same, fmt.Sprintf("https://www.example.com/%d", i))
		}
		if d := elapsed(sites); d != 2*time.Second { // 5 at a time
			t.Errorf("10 sites took %v", d)
		}
		if d := elapsed(same); d != 5*time.Second { // 2 at a time
			t.Errorf("10 pages of one site took %v", d)
		}
		// A busy site doesn't hold up the others.
		if d := elapsed(append(same[:4:4], sites[:3]...)); d != 2*time.Second {
			t.Errorf("mixed sites took %v", d)
		}
	})
}

// Pressing Stop releases links that are still waiting for their turn.
func TestFetchGateCancel(t *testing.T) {
	gate := newFetchGate()
	ctx, cancel := context.WithCancel(t.Context())
	for range maxFetchesPerSite {
		if _, err := gate.enter(ctx, "https://example.com/"); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if _, err := gate.enter(ctx, "https://example.com/"); err == nil {
		t.Fatal("entered a full site after cancel")
	}
}

func TestPastedPagesShareContext(t *testing.T) {
	pages := func(n int) []*fetch.Page {
		out := []*fetch.Page{nil} // one that failed to load
		for range n {
			out = append(out, &fetch.Page{URL: "https://example.com/", Content: strings.Repeat("x", fetch.MaxOutputChars)})
		}
		return out
	}
	total := func(texts []string) int { return len(strings.Join(texts, "")) }
	if got := pastedPages(pages(3), 128_000); len(got) != 3 || total(got) < 3*fetch.MaxOutputChars {
		t.Errorf("3 pages were cut short for a large model: %d chars", total(got))
	}
	got := pastedPages(pages(10), 32_000)
	if max := contextBudget(32_000) / 2 * 4; len(got) != 10 || total(got) > max+10*100 || total(got) < max*9/10 {
		t.Errorf("10 pages for a small model: %d pages, %d chars, want about %d", len(got), total(got), max)
	}
	if pastedPages(nil, 0) != nil {
		t.Error("text without pages")
	}
}
