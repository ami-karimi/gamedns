// Package node holds the exit-node registry types and the selection policy.
// It is deliberately storage-free: the database layer feeds it a snapshot and
// it answers "which node should this query use". That keeps the scoring and
// stickiness rules testable without a live fleet.
package node

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

// Status is a node's lifecycle state. Only active nodes receive new work.
type Status string

const (
	StatusActive   Status = "active"
	StatusDraining Status = "draining"
	StatusDisabled Status = "disabled"
)

// Health is the last report the agent sent. UpdatedAt is what makes an old
// report expire: a node that stopped reporting must not keep winning.
type Health struct {
	Healthy      bool                   `json:"healthy"`
	IRTT         time.Duration          `json:"irtt_ns"`
	ActiveRelays int                    `json:"active_relays"`
	CPUPct       float64                `json:"cpu_pct"`
	Groups       map[string]GroupHealth `json:"groups,omitempty"`
	UpdatedAt    time.Time              `json:"updated_at"`
}

// GroupHealth is one group's measured path to its targets.
type GroupHealth struct {
	P95Connect  time.Duration `json:"p95_connect_ns"`
	Jitter      time.Duration `json:"jitter_ns"`
	LossPct     float64       `json:"loss_pct"`
	DialFailPct float64       `json:"dial_fail_pct"`
}

// Node is one exit server.
type Node struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Country    string `json:"country"` // ISO 3166-1 alpha-2, uppercase
	PublicIPv4 string `json:"public_ipv4"`
	MaxRelays  int    `json:"max_relays"`
	Status     Status `json:"status"`
	Health     Health `json:"health"`
}

// Fallback is what to do when the requested country has no healthy node.
type Fallback string

const (
	// FallbackNearest picks the best healthy node anywhere and marks the
	// decision as a fallback so the query log can show it.
	FallbackNearest Fallback = "nearest"
	// FallbackFailClosed returns ErrNoHealthyNode instead of silently ignoring
	// the subscriber's country.
	FallbackFailClosed Fallback = "fail_closed"
	// FallbackAuto is nearest without the promise of proximity; it exists so a
	// plan that only wants "some exit" can say so.
	FallbackAuto Fallback = "auto"
)

// Request is one selection question.
type Request struct {
	Country    string
	Group      string
	PinnedNode string
	ClientKey  string
	RuleKey    string
	Fallback   Fallback
}

// Decision is the chosen node plus why, for logs and the panel.
type Decision struct {
	Node     Node
	Score    float64
	Fallback bool
	Reason   string
}

var (
	ErrNoHealthyNode = errors.New("node: no healthy node available")
	ErrUnknownNode   = errors.New("node: unknown node")
)

const (
	defaultStickyTTL    = 10 * time.Minute
	defaultMaxHealthAge = 60 * time.Second
	defaultMaxSticky    = 100000
	stickyKeySeparator  = "\x00"
)

type stickyEntry struct {
	nodeID  string
	expires time.Time
}

// Selector is a snapshot of nodes plus the sticky assignment table. Reads take
// a mutex because Select mutates the sticky table; the registry itself is
// replaced atomically through Replace, so a DNS worker never blocks on a
// database write.
type Selector struct {
	mu           sync.Mutex
	nodes        map[string]Node
	sticky       map[string]stickyEntry
	stickyTTL    time.Duration
	maxSticky    int
	maxHealthAge time.Duration
	now          func() time.Time
}

// NewSelector validates the nodes and builds an empty selector.
func NewSelector(nodes []Node) (*Selector, error) {
	s := &Selector{
		sticky:       make(map[string]stickyEntry),
		stickyTTL:    defaultStickyTTL,
		maxSticky:    defaultMaxSticky,
		maxHealthAge: defaultMaxHealthAge,
		now:          time.Now,
	}
	if err := s.replaceLocked(nodes); err != nil {
		return nil, err
	}
	return s, nil
}

// Replace atomically swaps the node snapshot. The sticky table survives a
// replace: a config push must not send every active subscriber to a new node.
func (s *Selector) Replace(nodes []Node) error {
	if s == nil {
		return errors.New("node: nil selector")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replaceLocked(nodes)
}

func (s *Selector) replaceLocked(nodes []Node) error {
	next := make(map[string]Node, len(nodes))
	for _, raw := range nodes {
		n := raw
		if err := normalizeNode(&n); err != nil {
			return err
		}
		if _, dup := next[n.ID]; dup {
			return fmt.Errorf("node: duplicate id %q", n.ID)
		}
		next[n.ID] = n
	}
	s.nodes = next
	return nil
}

func normalizeNode(n *Node) error {
	n.ID = strings.TrimSpace(n.ID)
	n.Name = strings.TrimSpace(n.Name)
	n.Country = strings.ToUpper(strings.TrimSpace(n.Country))
	n.PublicIPv4 = strings.TrimSpace(n.PublicIPv4)
	if n.ID == "" {
		return errors.New("node: id is required")
	}
	if len(n.Country) != 2 || !isAlpha(n.Country) {
		return fmt.Errorf("node %q: country %q is not a two-letter code", n.ID, n.Country)
	}
	if _, err := netip.ParseAddr(n.PublicIPv4); err != nil {
		return fmt.Errorf("node %q: public_ipv4 %q: %w", n.ID, n.PublicIPv4, err)
	}
	if n.MaxRelays < 0 {
		return fmt.Errorf("node %q: max_relays cannot be negative", n.ID)
	}
	if n.Status == "" {
		n.Status = StatusActive
	}
	switch n.Status {
	case StatusActive, StatusDraining, StatusDisabled:
	default:
		return fmt.Errorf("node %q: unknown status %q", n.ID, n.Status)
	}
	return nil
}

func isAlpha(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

// Select answers the request. Candidate order: the pinned node when it is
// eligible; otherwise the country filter; otherwise the fallback policy.
func (s *Selector) Select(req Request) (Decision, error) {
	if s == nil {
		return Decision{}, ErrNoHealthyNode
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	eligible := make([]Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		if s.eligible(n, now) {
			eligible = append(eligible, n)
		}
	}
	if len(eligible) == 0 {
		return Decision{}, ErrNoHealthyNode
	}

	if req.PinnedNode != "" {
		for _, n := range eligible {
			if n.ID == req.PinnedNode {
				s.remember(req, n.ID, now)
				return Decision{Node: n, Score: score(n, req.Group), Reason: "pinned"}, nil
			}
		}
		if _, ok := s.nodes[req.PinnedNode]; !ok {
			return Decision{}, fmt.Errorf("%w: %s", ErrUnknownNode, req.PinnedNode)
		}
		// The pinned node exists but is not eligible: fall through to the
		// fallback policy rather than silently ignoring the pin in favor of a
		// same-country node the operator did not choose.
		return s.fallback(req, eligible, now, "pinned_unhealthy")
	}

	country := strings.ToUpper(strings.TrimSpace(req.Country))
	if country != "" {
		filtered := eligible[:0]
		for _, n := range eligible {
			if n.Country == country {
				filtered = append(filtered, n)
			}
		}
		if len(filtered) > 0 {
			return s.choose(req, filtered, now, "country")
		}
		return s.fallback(req, eligible, now, "country_unavailable")
	}

	return s.choose(req, eligible, now, "auto")
}

func (s *Selector) eligible(n Node, now time.Time) bool {
	if n.Status != StatusActive || !n.Health.Healthy {
		return false
	}
	if n.MaxRelays > 0 && n.Health.ActiveRelays >= n.MaxRelays {
		return false
	}
	if s.maxHealthAge > 0 && !n.Health.UpdatedAt.IsZero() && now.Sub(n.Health.UpdatedAt) > s.maxHealthAge {
		return false
	}
	return true
}

func (s *Selector) choose(req Request, candidates []Node, now time.Time, reason string) (Decision, error) {
	// Sticky first: an existing assignment wins while it is still a candidate.
	if key := stickyKey(req); key != "" {
		if e, ok := s.sticky[key]; ok && e.expires.After(now) {
			for _, n := range candidates {
				if n.ID == e.nodeID {
					s.remember(req, n.ID, now)
					return Decision{Node: n, Score: score(n, req.Group), Reason: "sticky"}, nil
				}
			}
		}
		delete(s.sticky, key)
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if sa, sb := score(a, req.Group), score(b, req.Group); sa != sb {
			return sa > sb
		}
		return a.ID < b.ID
	})
	best := candidates[0]
	s.remember(req, best.ID, now)
	return Decision{Node: best, Score: score(best, req.Group), Reason: reason}, nil
}

func (s *Selector) fallback(req Request, eligible []Node, now time.Time, reason string) (Decision, error) {
	switch req.Fallback {
	case FallbackFailClosed:
		return Decision{}, ErrNoHealthyNode
	default:
		d, err := s.choose(req, eligible, now, reason)
		if err != nil {
			return Decision{}, err
		}
		d.Fallback = true
		return d, nil
	}
}

func stickyKey(req Request) string {
	if req.ClientKey == "" && req.RuleKey == "" {
		return ""
	}
	return req.ClientKey + stickyKeySeparator + req.RuleKey
}

func (s *Selector) remember(req Request, nodeID string, now time.Time) {
	key := stickyKey(req)
	if key == "" || s.stickyTTL <= 0 {
		return
	}
	if _, exists := s.sticky[key]; !exists && len(s.sticky) >= s.maxSticky {
		// Bounded: drop expired entries, then the whole table if it is still
		// full. A clear costs one re-selection per subscriber, never memory.
		for k, e := range s.sticky {
			if !e.expires.After(now) {
				delete(s.sticky, k)
			}
		}
		if len(s.sticky) >= s.maxSticky {
			s.sticky = make(map[string]stickyEntry, s.maxSticky)
		}
	}
	s.sticky[key] = stickyEntry{nodeID: nodeID, expires: now.Add(s.stickyTTL)}
}

func score(n Node, group string) float64 {
	h := n.Health
	connect := float64(h.IRTT.Milliseconds()) + 25
	jitter, loss, dial := 0.0, 0.0, 0.0
	if group != "" {
		if g, ok := h.Groups[group]; ok {
			if g.P95Connect > 0 {
				connect = float64(g.P95Connect.Milliseconds())
			}
			jitter = float64(g.Jitter.Milliseconds())
			loss = g.LossPct
			dial = g.DialFailPct
		}
	}
	util := 0.0
	if n.MaxRelays > 0 {
		util = float64(h.ActiveRelays) / float64(n.MaxRelays)
	}
	if cpu := h.CPUPct / 100; cpu > util {
		util = cpu
	}
	if util > 1 {
		util = 1
	}
	return 1000 - connect - 0.8*jitter - 8*loss - 2*dial - 120*util - 0.3*float64(h.IRTT.Milliseconds())
}
