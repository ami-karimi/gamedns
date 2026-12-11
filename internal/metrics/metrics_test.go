package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHandlerRendersCounters(t *testing.T) {
	src := Sources{
		Version:            "v9.9.9-test",
		Started:            time.Now().Add(-2 * time.Second),
		DNSQueries:         func() uint64 { return 42 },
		DNSRateLimited:     func() uint64 { return 3 },
		DNSRateLimitQPS:    func() int { return 200 },
		Cache:              func() (int, uint64, uint64) { return 7, 11, 5 },
		Relay:              func() (int64, uint64, uint64, uint64) { return 2, 9, 100, 200 },
		RelayGuards:        func() (uint64, uint64) { return 4, 6 },
		RelayPolicyRefused: func() uint64 { return 8 },
		RelayDialFails:     func() uint64 { return 1 },
	}
	rec := httptest.NewRecorder()
	Handler(src).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("content type = %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"hyperdns_build_info{version=\"v9.9.9-test\"} 1",
		"hyperdns_dns_queries_total 42",
		"hyperdns_dns_rate_limited_total 3",
		"hyperdns_dns_rate_limit_qps 200",
		"hyperdns_cache_entries 7",
		"hyperdns_cache_hits_total 11",
		"hyperdns_relay_active 2",
		"hyperdns_relay_bytes_sent_total 100",
		"hyperdns_relay_policy_refused_total 8",
		"hyperdns_relay_dial_failures_total 1",
		"# TYPE hyperdns_dns_queries_total counter",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q\n%s", want, body)
		}
	}
}

func TestHandlerRejectsWrites(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(Sources{}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/metrics", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("Allow = %q", got)
	}
}
