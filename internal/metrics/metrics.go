// Package metrics exposes the daemon's counters in the Prometheus text
// exposition format. It deliberately depends on nothing but the standard
// library: the daemon is a single static binary and a metrics client library
// would be the largest dependency in it.
package metrics

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Sources is the set of counters the exporter reads. Each function is called
// once per scrape; nil functions are omitted rather than panicking, so a
// test or a cut-down build can expose a subset.
type Sources struct {
	Version string
	Commit  string
	Started time.Time

	DNSQueries         func() uint64
	DNSRateLimited     func() uint64
	DNSRateLimitQPS    func() int
	Cache              func() (entries int, hits, misses uint64)
	Relay              func() (active int64, total, sent, recv uint64)
	RelayGuards        func() (refused, unreadable uint64)
	RelayPolicyRefused func() uint64
	RelayDialFails     func() uint64
}

// Handler returns the /metrics handler.
func Handler(s Sources) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write([]byte(s.render()))
	})
}

func (s Sources) render() string {
	var b strings.Builder
	metric := func(name, help, typ string, value any) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n%s %v\n", name, help, name, typ, name, value)
	}
	labels := func(name, help, typ string, value any, labelName, labelValue string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n%s{%s=%q} %v\n",
			name, help, name, typ, name, labelName, labelValue, value)
	}

	if s.Version != "" {
		labels("hyperdns_build_info", "Build version of the running daemon.", "gauge", 1, "version", s.Version)
	}
	if !s.Started.IsZero() {
		metric("hyperdns_uptime_seconds", "Seconds since the daemon started.", "gauge", int64(time.Since(s.Started).Seconds()))
	}
	if s.DNSQueries != nil {
		metric("hyperdns_dns_queries_total", "DNS questions processed on every transport.", "counter", s.DNSQueries())
	}
	if s.DNSRateLimited != nil {
		metric("hyperdns_dns_rate_limited_total", "DNS questions dropped or refused by the per-source limiter.", "counter", s.DNSRateLimited())
	}
	if s.DNSRateLimitQPS != nil {
		metric("hyperdns_dns_rate_limit_qps", "Configured per-source DNS limit (0 = off).", "gauge", s.DNSRateLimitQPS())
	}
	if s.Cache != nil {
		entries, hits, misses := s.Cache()
		metric("hyperdns_cache_entries", "Answers currently held in the DNS cache.", "gauge", entries)
		metric("hyperdns_cache_hits_total", "DNS cache hits since start.", "counter", hits)
		metric("hyperdns_cache_misses_total", "DNS cache misses since start.", "counter", misses)
	}
	if s.Relay != nil {
		active, total, sent, recv := s.Relay()
		metric("hyperdns_relay_active", "SNI relays currently open.", "gauge", active)
		metric("hyperdns_relay_total", "SNI relays opened since start.", "counter", total)
		metric("hyperdns_relay_bytes_sent_total", "Bytes written towards origins.", "counter", sent)
		metric("hyperdns_relay_bytes_received_total", "Bytes received from origins.", "counter", recv)
	}
	if s.RelayGuards != nil {
		refused, unreadable := s.RelayGuards()
		metric("hyperdns_relay_refused_total", "Connections the relay declined after reading a destination.", "counter", refused)
		metric("hyperdns_relay_unreadable_total", "Connections whose opening bytes named no destination.", "counter", unreadable)
	}
	if s.RelayPolicyRefused != nil {
		metric("hyperdns_relay_policy_refused_total", "Relays refused because the destination is not proxied for the client.", "counter", s.RelayPolicyRefused())
	}
	if s.RelayDialFails != nil {
		metric("hyperdns_relay_dial_failures_total", "Accepted relays that could not reach their origin.", "counter", s.RelayDialFails())
	}
	return b.String()
}
