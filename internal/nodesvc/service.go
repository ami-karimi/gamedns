// Package nodesvc owns the multi-location state: the node registry snapshot,
// the route table, per-client overrides, health ingest, and the policy snapshot
// served to exit agents. It is the only package that combines database records
// with the pure engines in internal/node and internal/routing.
package nodesvc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"hyperdns/internal/core/matcher"
	"hyperdns/internal/database"
	"hyperdns/internal/node"
	"hyperdns/internal/routing"
)

var (
	ErrInvalidNode       = errors.New("nodesvc: invalid node")
	ErrEnrollInvalid     = errors.New("nodesvc: enrollment token is invalid or expired")
	ErrAgentUnauthorized = errors.New("nodesvc: agent token is invalid")
	ErrNodeDisabled      = errors.New("nodesvc: node is not active")
)

// ClientSource is the subscriber view the snapshot needs.
type ClientSource interface {
	ListClients() ([]database.Client, error)
}

// RuleSource exposes the current matcher state for the agent snapshot.
type RuleSource interface {
	SnapshotRules() (enabled, proxied, blocked, direct []string)
}

// RelaySettings is the listener configuration an agent applies.
type RelaySettings struct {
	Ports           []int `json:"ports"`
	TimeoutSeconds  int   `json:"timeout_seconds"`
	Fragmentation   bool  `json:"fragmentation"`
	FragmentSize    int   `json:"fragment_size"`
	FragmentDelayMs int   `json:"fragment_delay_ms"`
	MaxConnsPerIP   int   `json:"max_conns_per_ip"`
	ConnRatePerIP   int   `json:"conn_rate_per_ip"`
}

// Heartbeat is what an agent reports every few seconds.
type Heartbeat struct {
	ActiveRelays int                         `json:"active_relays"`
	CPUPct       float64                     `json:"cpu_pct"`
	MemPct       float64                     `json:"mem_pct"`
	Groups       map[string]node.GroupHealth `json:"groups,omitempty"`
	AgentVersion string                      `json:"agent_version,omitempty"`
}

// Service is the live multi-location state.
type Service struct {
	db      *database.DB
	clients ClientSource
	rules   RuleSource
	relay   RelaySettings

	mu           sync.RWMutex
	nodes        []node.Node
	selector     *node.Selector
	table        *routing.Table
	routes       []routing.Route
	clientRoutes map[string]database.ClientRouteRecord
	version      uint64
	now          func() time.Time
}

// New builds a service and loads the persisted state. A load failure is
// returned rather than hidden: starting with an empty registry while nodes
// exist is how every proxied name silently falls back to the local resolver.
func New(db *database.DB, clients ClientSource, rules RuleSource, relay RelaySettings) (*Service, error) {
	if db == nil {
		return nil, errors.New("nodesvc: nil database")
	}
	s := &Service{
		db: db, clients: clients, rules: rules, relay: relay,
		selector:     &node.Selector{},
		table:        &routing.Table{},
		clientRoutes: make(map[string]database.ClientRouteRecord),
		now:          time.Now,
	}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload rebuilds every derived index from the database. Mutations call it; the
// DNS path reads the resulting immutable pointers under a read lock.
func (s *Service) Reload() error {
	records, err := s.db.ListNodes()
	if err != nil {
		return err
	}
	routes, err := s.db.ListRoutes()
	if err != nil {
		return err
	}
	clientRoutes, err := s.db.ListClientRoutes()
	if err != nil {
		return err
	}

	nodes := make([]node.Node, 0, len(records))
	for _, r := range records {
		nodes = append(nodes, node.Node{
			ID: r.ID, Name: r.Name, Country: r.Country, PublicIPv4: r.PublicIPv4,
			MaxRelays: r.MaxRelays, Status: node.Status(r.Status), Health: r.Health,
		})
	}
	sel, err := node.NewSelector(nodes)
	if err != nil {
		return err
	}
	cfg := routing.Config{}
	byRule := make(map[string]routing.Route)
	domainRoutes := make([]routing.Route, 0, len(routes))
	for _, rec := range routes {
		if strings.TrimSpace(rec.Rule) != "" {
			byRule[rec.Rule] = rec.Route
			continue
		}
		cfg.Routes = append(cfg.Routes, rec.Route)
		domainRoutes = append(domainRoutes, rec.Route)
	}
	cfg.ByRule = byRule
	table, err := routing.NewTable(cfg)
	if err != nil {
		return err
	}
	cmap := make(map[string]database.ClientRouteRecord, len(clientRoutes))
	for _, cr := range clientRoutes {
		cmap[cr.ClientID] = cr
	}

	s.mu.Lock()
	s.nodes = nodes
	s.selector = sel
	s.table = table
	s.routes = domainRoutes
	s.clientRoutes = cmap
	s.version++
	s.mu.Unlock()
	return nil
}

// ListNodes returns the persisted records, with health included.
func (s *Service) ListNodes() ([]database.NodeRecord, error) {
	return s.db.ListNodes()
}

// CreateNode registers a pending node and returns the one-time enrollment
// token. Only its hash is stored.
func (s *Service) CreateNode(name, country, ip string, maxRelays int) (database.NodeRecord, string, error) {
	name = strings.TrimSpace(name)
	country = strings.ToUpper(strings.TrimSpace(country))
	ip = strings.TrimSpace(ip)
	if len(country) != 2 {
		return database.NodeRecord{}, "", fmt.Errorf("%w: country must be a two-letter code", ErrInvalidNode)
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() {
		return database.NodeRecord{}, "", fmt.Errorf("%w: public_ipv4 %q is not an IPv4 address", ErrInvalidNode, ip)
	}
	if maxRelays < 0 {
		return database.NodeRecord{}, "", fmt.Errorf("%w: max_relays cannot be negative", ErrInvalidNode)
	}
	token, err := randomToken()
	if err != nil {
		return database.NodeRecord{}, "", err
	}
	id := strings.ToLower(country) + "-" + token[:8]
	rec := database.NodeRecord{
		ID: id, Name: name, Country: country, PublicIPv4: addr.String(),
		MaxRelays: maxRelays, Status: string(node.StatusActive),
		EnrollTokenHash: hashToken(token), EnrollExpiresAt: time.Now().Add(15 * time.Minute),
	}
	if err := s.db.PutNode(rec); err != nil {
		return database.NodeRecord{}, "", err
	}
	if err := s.Reload(); err != nil {
		return database.NodeRecord{}, "", err
	}
	saved, err := s.db.GetNode(id)
	if err != nil {
		return database.NodeRecord{}, "", err
	}
	return *saved, token, nil
}

// UpdateNode edits the mutable node fields. Empty strings and a negative
// maxRelays mean "leave unchanged"; the status, when given, is validated like
// SetStatus. The node ID and tokens are never editable here.
func (s *Service) UpdateNode(id, name, country, ip string, maxRelays int, status string) error {
	rec, err := s.db.GetNode(id)
	if err != nil {
		return err
	}
	if name != "" {
		rec.Name = strings.TrimSpace(name)
	}
	if country != "" {
		country = strings.ToUpper(strings.TrimSpace(country))
		if len(country) != 2 {
			return fmt.Errorf("%w: country must be a two-letter code", ErrInvalidNode)
		}
		rec.Country = country
	}
	if ip != "" {
		addr, err := netip.ParseAddr(strings.TrimSpace(ip))
		if err != nil || !addr.Is4() {
			return fmt.Errorf("%w: public_ipv4 is not an IPv4 address", ErrInvalidNode)
		}
		rec.PublicIPv4 = addr.String()
	}
	if maxRelays >= 0 {
		rec.MaxRelays = maxRelays
	}
	if status != "" {
		if status != string(node.StatusActive) && status != string(node.StatusDraining) && status != string(node.StatusDisabled) {
			return fmt.Errorf("%w: unknown status %q", ErrInvalidNode, status)
		}
		rec.Status = status
	}
	if err := s.db.PutNode(*rec); err != nil {
		return err
	}
	return s.Reload()
}

// SetStatus moves a node between active, draining and disabled.
func (s *Service) SetStatus(id, status string) error {
	if status != string(node.StatusActive) && status != string(node.StatusDraining) && status != string(node.StatusDisabled) {
		return fmt.Errorf("%w: unknown status %q", ErrInvalidNode, status)
	}
	rec, err := s.db.GetNode(id)
	if err != nil {
		return err
	}
	rec.Status = status
	if err := s.db.PutNode(*rec); err != nil {
		return err
	}
	return s.Reload()
}

// DeleteNode removes the node and its agent credentials.
func (s *Service) DeleteNode(id string) error {
	if err := s.db.DeleteNode(id); err != nil {
		return err
	}
	return s.Reload()
}

// Enroll exchanges a one-time enrollment token for a long-lived agent token and
// the first policy snapshot.
func (s *Service) Enroll(enrollToken, agentVersion string) (database.NodeRecord, string, Snapshot, error) {
	if strings.TrimSpace(enrollToken) == "" {
		return database.NodeRecord{}, "", Snapshot{}, ErrEnrollInvalid
	}
	rec, err := s.db.FindNodeByEnrollTokenHash(hashToken(enrollToken))
	if err != nil {
		return database.NodeRecord{}, "", Snapshot{}, ErrEnrollInvalid
	}
	if time.Now().After(rec.EnrollExpiresAt) {
		return database.NodeRecord{}, "", Snapshot{}, ErrEnrollInvalid
	}
	agentToken, err := randomToken()
	if err != nil {
		return database.NodeRecord{}, "", Snapshot{}, err
	}
	rec.AgentTokenHash = hashToken(agentToken)
	rec.EnrollTokenHash = ""
	rec.EnrollExpiresAt = time.Time{}
	rec.Status = string(node.StatusActive)
	rec.AgentVersion = agentVersion
	if err := s.db.PutNode(*rec); err != nil {
		return database.NodeRecord{}, "", Snapshot{}, err
	}
	if err := s.Reload(); err != nil {
		return database.NodeRecord{}, "", Snapshot{}, err
	}
	snap, err := s.Snapshot()
	if err != nil {
		return database.NodeRecord{}, "", Snapshot{}, err
	}
	return *rec, agentToken, snap, nil
}

// Heartbeat authenticates an agent by its token and folds its report into the
// selector snapshot. It persists the health so a restart does not lose it; the
// selector's staleness window is what stops an old report from winning.
func (s *Service) Heartbeat(agentToken string, hb Heartbeat) (uint64, error) {
	rec, err := s.db.FindNodeByAgentTokenHash(hashToken(agentToken))
	if err != nil {
		return 0, ErrAgentUnauthorized
	}
	now := s.now()
	health := node.Health{
		Healthy: true, ActiveRelays: hb.ActiveRelays, CPUPct: hb.CPUPct,
		Groups: hb.Groups, UpdatedAt: now,
	}
	// Persist at most once a minute. The selector is updated from memory on
	// every report, but an fsync per node every 15 seconds is avoidable write
	// amplification; a restart loses at most one minute of health and the
	// staleness window already excludes anything older than that.
	persist := rec.Health.UpdatedAt.IsZero() || now.Sub(rec.Health.UpdatedAt) > 55*time.Second
	if hb.AgentVersion != "" && hb.AgentVersion != rec.AgentVersion {
		rec.AgentVersion = hb.AgentVersion
		persist = true
	}
	rec.Health = health
	if persist {
		if err := s.db.PutNode(*rec); err != nil {
			return 0, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	nodes := make([]node.Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		if n.ID == rec.ID {
			n.Health = rec.Health
			n.Status = node.Status(rec.Status)
		}
		nodes = append(nodes, n)
	}
	s.nodes = nodes
	if s.selector != nil {
		_ = s.selector.Replace(nodes)
	}
	s.version++
	return s.version, nil
}

// SnapshotForAgent authenticates by token and returns the current policy.
func (s *Service) SnapshotForAgent(agentToken string) (Snapshot, error) {
	if _, err := s.db.FindNodeByAgentTokenHash(hashToken(agentToken)); err != nil {
		return Snapshot{}, ErrAgentUnauthorized
	}
	return s.Snapshot()
}

// ResolveExit answers the DNS handler: which public IPv4 should this PROXY name
// point at. A false return means "no multi-location answer" and the caller
// falls back to the single-node public IP.
func (s *Service) ResolveExit(domain, rule, clientID string) (string, bool) {
	s.mu.RLock()
	table, sel := s.table, s.selector
	cr, hasClientRoute := s.clientRoutes[clientID]
	s.mu.RUnlock()
	if table == nil || sel == nil {
		return "", false
	}
	dec := table.Decide(domain, rule)
	country := dec.Route.Country
	mode := dec.Route.Mode
	pin := dec.Route.NodeID
	if hasClientRoute {
		if cr.Mode == string(routing.ModeManual) || cr.Mode == string(routing.ModeAuto) {
			mode = routing.Mode(cr.Mode)
		}
		if cr.Country != "" {
			country = cr.Country
		}
		if cr.NodeID != "" {
			pin = cr.NodeID
		}
	}
	if mode == routing.ModeManual && country == "" && pin == "" {
		return "", false
	}
	d, err := sel.Select(node.Request{
		Country: country, Group: dec.Route.Group, PinnedNode: pin,
		ClientKey: clientID, RuleKey: rule, Fallback: node.FallbackNearest,
	})
	if err != nil {
		return "", false
	}
	if _, err := netip.ParseAddr(d.Node.PublicIPv4); err != nil {
		return "", false
	}
	return d.Node.PublicIPv4, true
}

// DecideAction answers the resolver's operator-route question. Only a domain
// route with an explicit action can override the matcher; rule defaults are
// exit policies and deliberately cannot change DIRECT/PROXY/BLOCK.
func (s *Service) DecideAction(domain string, _ *database.Client) (matcher.Action, string, bool) {
	s.mu.RLock()
	table := s.table
	s.mu.RUnlock()
	if table == nil {
		return matcher.ActionDirect, "", false
	}
	r, ok := table.Lookup(domain)
	if !ok || r.Action == routing.ActionInherit {
		return matcher.ActionDirect, "", false
	}
	name := r.Name
	if name == "" {
		name = r.ID
	}
	switch r.Action {
	case routing.ActionProxy:
		return matcher.ActionProxy, name, true
	case routing.ActionBlock:
		return matcher.ActionBlock, name, true
	case routing.ActionDirect:
		return matcher.ActionDirect, name, true
	}
	return matcher.ActionDirect, "", false
}

// ClientRoute returns the per-subscriber override, or a zero record.
func (s *Service) ClientRoute(clientID string) (database.ClientRouteRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cr, ok := s.clientRoutes[clientID]
	return cr, ok
}

// SetClientRoute stores an override and reloads the derived map.
func (s *Service) SetClientRoute(cr database.ClientRouteRecord) error {
	if cr.Mode != "" && cr.Mode != string(routing.ModeAuto) && cr.Mode != string(routing.ModeManual) {
		return fmt.Errorf("%w: unknown mode %q", ErrInvalidNode, cr.Mode)
	}
	if cr.Mode == string(routing.ModeManual) && cr.Country == "" && cr.NodeID == "" {
		return fmt.Errorf("%w: manual mode needs a country or a node", ErrInvalidNode)
	}
	if cr.Country != "" {
		cr.Country = strings.ToUpper(cr.Country)
		if len(cr.Country) != 2 {
			return fmt.Errorf("%w: country must be two letters", ErrInvalidNode)
		}
	}
	if err := s.db.PutClientRoute(cr); err != nil {
		return err
	}
	return s.Reload()
}

func (s *Service) DeleteClientRoute(clientID string) error {
	if err := s.db.DeleteClientRoute(clientID); err != nil {
		return err
	}
	return s.Reload()
}

// Configured reports whether any node is registered. The DNS handler uses it
// to fail closed instead of pointing at the central address when a mode-B
// deployment has no healthy exit.
func (s *Service) Configured() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.nodes) > 0
}

func (s *Service) Version() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.version
}

func randomToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SortedIPs returns a stable copy for snapshots, which keeps agent-side diffs
// meaningful and makes the snapshot hash deterministic.
func sortedIPs(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
