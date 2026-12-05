// Package search queries a web search backend. SearXNG is the first; the
// Provider interface leaves room for Brave, Tavily, etc.
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

type Provider interface {
	Search(ctx context.Context, query string, limit int) ([]Result, error)
}

// SearXNG talks to a SearXNG instance's JSON API. The instance must have
// `json` in search.formats (see deploy/searxng/settings.yml).
type SearXNG struct {
	BaseURL    string
	SafeSearch int
	Client     *http.Client
}

var client = &http.Client{Timeout: 20 * time.Second}

func (s *SearXNG) Search(ctx context.Context, query string, limit int) ([]Result, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("empty search query")
	}
	if limit <= 0 {
		limit = 6
	}
	u, err := url.Parse(strings.TrimRight(s.BaseURL, "/") + "/search")
	if err != nil {
		return nil, fmt.Errorf("bad SearXNG URL: %w", err)
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("format", "json")
	q.Set("safesearch", strconv.Itoa(s.SafeSearch))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	c := s.Client
	if c == nil {
		c = client
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("search backend unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("SearXNG refused the JSON API: enable `json` under search.formats in settings.yml")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search backend returned HTTP %d", resp.StatusCode)
	}
	var body struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("bad search response: %w", err)
	}
	out := make([]Result, 0, limit)
	seen := map[string]bool{}
	for _, r := range body.Results {
		if r.URL == "" || seen[r.URL] {
			continue
		}
		seen[r.URL] = true
		out = append(out, Result{Title: strings.TrimSpace(r.Title), URL: r.URL, Snippet: strings.TrimSpace(r.Content)})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// Format renders results for the model with numbered citations.
func Format(results []Result) string {
	if len(results) == 0 {
		return "No results."
	}
	var b strings.Builder
	for i, r := range results {
		fmt.Fprintf(&b, "[%d] %s\nURL: %s\n%s\n\n", i+1, r.Title, r.URL, r.Snippet)
	}
	return strings.TrimSpace(b.String())
}
