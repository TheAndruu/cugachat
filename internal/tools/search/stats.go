package search

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// MetricsPassword is SearXNG's general.open_metrics value, set in
// deploy/searxng/settings.yml. It isn't a secret: SearXNG is only reachable
// on the compose network, and /metrics only exposes per-engine timings.
const MetricsPassword = "cougarchat-internal"

// EngineStats describes one SearXNG engine since SearXNG last started.
type EngineStats struct {
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Requests int    `json:"requests"`
	// Results and Seconds are SearXNG's typical (median) values per search.
	Results     float64       `json:"results"`
	Seconds     float64       `json:"seconds"`
	Reliability float64       `json:"reliability"` // percent; 0 until the engine is used
	Errors      []EngineError `json:"errors"`
}

type EngineError struct {
	Kind    string `json:"kind"` // e.g. "SearxEngineAccessDeniedException" or "timeout"
	Message string `json:"message"`
	Percent int    `json:"percent"` // share of this engine's requests
}

type Stats struct {
	Engines []EngineStats `json:"engines"`
	// MetricsAvailable is false when SearXNG doesn't serve /metrics (e.g. a
	// SearXNG other than the bundled one); Engines then only lists what's on.
	MetricsAvailable bool `json:"metrics_available"`
}

// Stats collects engine status from /config, /metrics and /stats/errors.
// Only /config is required; the others fill in what they can.
func (s *SearXNG) Stats(ctx context.Context) (*Stats, error) {
	base := strings.TrimRight(s.BaseURL, "/")
	var cfg struct {
		Engines []struct {
			Name       string   `json:"name"`
			Enabled    bool     `json:"enabled"`
			Categories []string `json:"categories"`
		} `json:"engines"`
	}
	if err := s.getJSON(ctx, base+"/config", &cfg); err != nil {
		return nil, err
	}

	byName := map[string]*EngineStats{}
	get := func(name string) *EngineStats {
		e := byName[name]
		if e == nil {
			e = &EngineStats{Name: name, Errors: []EngineError{}}
			byName[name] = e
		}
		return e
	}
	for _, e := range cfg.Engines {
		// CougarChat searches the default ("general") category; other enabled
		// engines only show up below if they've actually been used.
		if e.Enabled && slices.Contains(e.Categories, "general") {
			get(e.Name).Enabled = true
		}
	}
	enabled := map[string]bool{}
	for _, e := range cfg.Engines {
		enabled[e.Name] = e.Enabled
	}

	out := &Stats{}
	if metrics, err := s.metrics(ctx, base); err == nil {
		out.MetricsAvailable = true
		for name, m := range metrics {
			if m["request_count"] == 0 && byName[name] == nil {
				continue
			}
			e := get(name)
			e.Enabled = enabled[name]
			e.Requests = int(m["request_count"])
			e.Results = m["result_count"]
			e.Seconds = m["response_time_total_seconds"]
			e.Reliability = m["reliability"]
		}
	}

	var errs map[string][]struct {
		ExceptionClassname string `json:"exception_classname"`
		LogMessage         string `json:"log_message"`
		Secondary          bool   `json:"secondary"`
		Percentage         int    `json:"percentage"`
	}
	if s.getJSON(ctx, base+"/stats/errors", &errs) == nil {
		for name, list := range errs {
			for _, er := range list {
				if er.Secondary {
					continue // warnings, not failures
				}
				kind := strings.TrimPrefix(er.ExceptionClassname, "searx.exceptions.")
				get(name).Errors = append(get(name).Errors, EngineError{Kind: kind, Message: er.LogMessage, Percent: er.Percentage})
			}
		}
	}

	for _, e := range byName {
		out.Engines = append(out.Engines, *e)
	}
	slices.SortFunc(out.Engines, func(a, b EngineStats) int {
		if a.Requests != b.Requests {
			return b.Requests - a.Requests
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

func (s *SearXNG) do(ctx context.Context, url string, auth bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("bad SearXNG URL: %w", err)
	}
	if auth {
		req.SetBasicAuth("cougarchat", MetricsPassword)
	}
	c := s.Client
	if c == nil {
		c = client
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("search backend unreachable: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("SearXNG %s returned HTTP %d", strings.TrimPrefix(url, s.BaseURL), resp.StatusCode)
	}
	return resp, nil
}

func (s *SearXNG) getJSON(ctx context.Context, url string, v any) error {
	resp, err := s.do(ctx, url, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v); err != nil {
		return fmt.Errorf("bad SearXNG response: %w", err)
	}
	return nil
}

func (s *SearXNG) metrics(ctx context.Context, base string) (map[string]map[string]float64, error) {
	resp, err := s.do(ctx, base+"/metrics", true)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return parseMetrics(io.LimitReader(resp.Body, 4<<20))
}

// metricLine matches e.g. searxng_engines_reliability_total{engine_name="brave"} 100
var metricLine = regexp.MustCompile(`^searxng_engines_(\w+?)(?:_total)?\{engine_name="([^"]+)"\}\s+(\S+)`)

// parseMetrics turns SearXNG's OpenMetrics text into engine → metric → value,
// with metric names stripped of the searxng_engines_ prefix and _total suffix
// (request_count, result_count, reliability, response_time_total_seconds, …).
func parseMetrics(r io.Reader) (map[string]map[string]float64, error) {
	out := map[string]map[string]float64{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		m := metricLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		v, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			continue
		}
		if out[m[2]] == nil {
			out[m[2]] = map[string]float64{}
		}
		out[m[2]][m[1]] = v
	}
	return out, sc.Err()
}
