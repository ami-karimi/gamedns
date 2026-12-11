package nodesvc

import (
	"strings"
	"time"

	"hyperdns/internal/routing"
)

// RuleSnapshot is the matcher state an agent rebuilds locally.
type RuleSnapshot struct {
	Enabled []string `json:"enabled"`
	Proxied []string `json:"proxied"`
	Blocked []string `json:"blocked"`
	Direct  []string `json:"direct"`
}

// Snapshot is the complete policy an exit agent applies. It contains no
// subscriber names, tokens or traffic counters: an agent needs to know which
// source addresses and destinations are allowed, not who they belong to.
type Snapshot struct {
	Version        uint64              `json:"version"`
	GeneratedAt    time.Time           `json:"generated_at"`
	ExpiresAt      time.Time           `json:"expires_at"`
	Relay          RelaySettings       `json:"relay"`
	AllowedIPs     []string            `json:"allowed_ips"`
	ClientPolicies map[string][]string `json:"client_policies,omitempty"`
	Rules          RuleSnapshot        `json:"rules"`
}

// Snapshot builds the current policy. It reads the subscriber list on every
// call, so a newly bound IP is visible at the next poll (agents poll every
// 30-60 seconds); the relay's own allowlist is therefore never older than that
// window.
func (s *Service) Snapshot() (Snapshot, error) {
	s.mu.RLock()
	relay := s.relay
	version := s.version
	routes := append([]routing.Route(nil), s.routes...)
	s.mu.RUnlock()

	now := s.now()
	snap := Snapshot{
		Version: version, GeneratedAt: now, ExpiresAt: now.Add(30 * time.Minute),
		Relay: relay, AllowedIPs: []string{}, ClientPolicies: map[string][]string{},
	}
	if s.clients != nil {
		clients, err := s.clients.ListClients()
		if err != nil {
			return Snapshot{}, err
		}
		seen := make(map[string]struct{})
		for _, c := range clients {
			if !c.Enabled {
				continue
			}
			if !c.ExpiresAt.IsZero() && !c.ExpiresAt.After(now) {
				continue
			}
			for _, raw := range c.AllowedIPs {
				ip := strings.TrimSpace(raw)
				if ip == "" {
					continue
				}
				if _, dup := seen[ip]; !dup {
					seen[ip] = struct{}{}
					snap.AllowedIPs = append(snap.AllowedIPs, ip)
				}
				if len(c.CustomPolicies) > 0 {
					snap.ClientPolicies[ip] = append([]string(nil), c.CustomPolicies...)
				}
			}
		}
	}
	snap.AllowedIPs = sortedIPs(snap.AllowedIPs)
	if s.rules != nil {
		enabled, proxied, blocked, direct := s.rules.SnapshotRules()
		snap.Rules = RuleSnapshot{Enabled: enabled, Proxied: proxied, Blocked: blocked, Direct: direct}
	}
	// Operator routes are part of the destination policy the agent enforces.
	// Without this merge an agent would relay a name the central resolver sends
	// to a node but would not know about a route that blocks or forces direct.
	for _, r := range routes {
		if r.Pattern == "" {
			continue
		}
		switch r.Action {
		case routing.ActionProxy:
			snap.Rules.Proxied = append(snap.Rules.Proxied, r.Pattern)
		case routing.ActionBlock:
			snap.Rules.Blocked = append(snap.Rules.Blocked, r.Pattern)
		case routing.ActionDirect:
			snap.Rules.Direct = append(snap.Rules.Direct, r.Pattern)
		}
	}
	return snap, nil
}
