package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func fakeSearXNG(t *testing.T, metrics bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config":
			w.Write([]byte(`{"engines":[
				{"name":"brave","enabled":true,"categories":["general","web"]},
				{"name":"wikidata","enabled":true,"categories":["general"]},
				{"name":"yahoo","enabled":true,"categories":["general"]},
				{"name":"bing images","enabled":true,"categories":["images"]},
				{"name":"bing","enabled":false,"categories":["general"]}]}`))
		case "/metrics":
			if _, pw, ok := r.BasicAuth(); !metrics || !ok || pw != MetricsPassword {
				http.Error(w, "open metrics is disabled", http.StatusNotFound)
				return
			}
			w.Write([]byte(`# HELP searxng_engines_response_time_total_seconds The average total response time of the engine
# TYPE searxng_engines_response_time_total_seconds gauge
searxng_engines_response_time_total_seconds{engine_name="brave"} 0.5
searxng_engines_response_time_total_seconds{engine_name="wikidata"} 3.2
searxng_engines_response_time_http_seconds{engine_name="brave"} 0.4
searxng_engines_result_count_total{engine_name="brave"} 25
searxng_engines_request_count_total{engine_name="brave"} 4
searxng_engines_request_count_total{engine_name="wikidata"} 5
searxng_engines_request_count_total{engine_name="yahoo"} 0
searxng_engines_reliability_total{engine_name="brave"} 100
searxng_engines_reliability_total{engine_name="wikidata"} 60
`))
		case "/stats/errors":
			w.Write([]byte(`{"wikidata":[
				{"exception_classname":"searx.exceptions.SearxEngineAccessDeniedException","log_message":"","secondary":false,"percentage":40},
				{"exception_classname":"","log_message":"some warning","secondary":true,"percentage":5}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestStatsMergesConfigMetricsAndErrors(t *testing.T) {
	srv := fakeSearXNG(t, true)
	defer srv.Close()
	st, err := (&SearXNG{BaseURL: srv.URL}).Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.MetricsAvailable {
		t.Fatal("metrics should be available")
	}
	var names []string
	for _, e := range st.Engines {
		names = append(names, e.Name)
	}
	// Busiest first; unused general engines listed; non-general and disabled engines left out.
	if len(names) != 3 || names[0] != "wikidata" || names[1] != "brave" || names[2] != "yahoo" {
		t.Fatalf("engines %v", names)
	}
	wd, br := st.Engines[0], st.Engines[1]
	if br.Requests != 4 || br.Results != 25 || br.Seconds != 0.5 || br.Reliability != 100 || !br.Enabled || len(br.Errors) != 0 {
		t.Errorf("brave %+v", br)
	}
	if wd.Reliability != 60 || len(wd.Errors) != 1 || wd.Errors[0].Kind != "SearxEngineAccessDeniedException" || wd.Errors[0].Percent != 40 {
		t.Errorf("wikidata %+v", wd)
	}
}

func TestStatsWithoutMetrics(t *testing.T) {
	srv := fakeSearXNG(t, false)
	defer srv.Close()
	st, err := (&SearXNG{BaseURL: srv.URL}).Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.MetricsAvailable || len(st.Engines) != 3 {
		t.Fatalf("got %+v", st)
	}
}

func TestStatsUnreachable(t *testing.T) {
	if _, err := (&SearXNG{BaseURL: "http://127.0.0.1:1"}).Stats(context.Background()); err == nil {
		t.Fatal("want error")
	}
}
