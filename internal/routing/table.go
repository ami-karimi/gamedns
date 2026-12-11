// Package routing maps a domain (or a matched rule) to an exit policy: which
// country, which node, manual vs automatic, and which data path. It does not
// decide DIRECT/PROXY/BLOCK — the matcher owns that — so the two layers stay
// independent and the existing rule engine keeps its behaviour.
package routing

import (
	"fmt"
	"sort"
	"strings"
)

// Mode is how the exit is chosen for a route.
type Mode string

const (
	ModeAuto   Mode = "auto"
	ModeManual Mode = "manual"
)

// DataPath is where the user's TCP connection is carried.
type DataPath string

const (
	// DirectToExit answers the user's DNS with the exit node's own address;
	// the client connects to the node directly.
	DirectToExit DataPath = "direct_to_exit"
	// Hairpin sends the client to the Iranian edge, which forwards the stream
	// to the exit over the private tunnel.
	Hairpin DataPath = "hairpin"
)

// Action is the verdict an operator route may force. Empty means "inherit the
// matcher", which is the only sane value for rule defaults.
type Action string

const (
	ActionInherit Action = ""
	ActionDirect  Action = "direct"
	ActionProxy   Action = "proxy"
	ActionBlock   Action = "block"
)

// Route is one operator-owned exit policy.
type Route struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Pattern  string   `json:"pattern"`
	Action   Action   `json:"action,omitempty"`
	Group    string   `json:"group,omitempty"`
	Country  string   `json:"country,omitempty"` // ISO 3166-1 alpha-2, uppercase
	NodeID   string   `json:"node_id,omitempty"`
	Mode     Mode     `json:"mode"`
	DataPath DataPath `json:"data_path"`
	Priority int      `json:"priority"`
	Enabled  bool     `json:"enabled"`
}

// Decision is the resolved exit policy for one lookup. Source says which layer
// supplied it, so a query log can explain why a name went where it did.
type Decision struct {
	Route  Route
	Source string // "domain", "rule", "default"
}

const (
	SourceDomain  = "domain"
	SourceRule    = "rule"
	SourceDefault = "default"
)

// Default is used when neither a domain route nor a rule route matches.
var Default = Route{ID: "default", Name: "Default", Mode: ModeAuto, DataPath: DirectToExit, Enabled: true}

// Table is an immutable snapshot of operator routes plus rule-name defaults.
// Build one with NewTable and swap it atomically; lookups are read-only.
type Table struct {
	exact        map[string][]Route
	suffix       map[string][]Route
	byRule       map[string]Route
	defaultRoute Route
}

// Config is the input to NewTable.
type Config struct {
	Routes  []Route
	ByRule  map[string]Route
	Default *Route
}

// NewTable validates and indexes the routes. Validation is deliberately strict:
// a route that cannot be looked up (bad wildcard, empty pattern) is a rule the
// operator believes is active and is not.
func NewTable(cfg Config) (*Table, error) {
	t := &Table{
		exact:        make(map[string][]Route, len(cfg.Routes)),
		suffix:       make(map[string][]Route, len(cfg.Routes)),
		byRule:       make(map[string]Route, len(cfg.ByRule)),
		defaultRoute: Default,
	}
	if cfg.Default != nil {
		d := *cfg.Default
		if err := d.Normalize(); err != nil {
			return nil, fmt.Errorf("default route: %w", err)
		}
		t.defaultRoute = d
	}
	seen := make(map[string]struct{}, len(cfg.Routes))
	for _, raw := range cfg.Routes {
		r := raw
		if _, dup := seen[r.ID]; dup {
			return nil, fmt.Errorf("duplicate route id %q", r.ID)
		}
		seen[r.ID] = struct{}{}
		if err := r.Normalize(); err != nil {
			return nil, fmt.Errorf("route %q: %w", r.ID, err)
		}
		if !r.Enabled {
			continue
		}
		domain, wildcard, err := splitPattern(r.Pattern)
		if err != nil {
			return nil, fmt.Errorf("route %q: %w", r.ID, err)
		}
		// Store the canonical form so a later dump or panel row shows exactly
		// what the index holds, not the operator's spelling.
		if wildcard {
			r.Pattern = "*." + domain
			t.suffix[domain] = append(t.suffix[domain], r)
		} else {
			r.Pattern = domain
			t.exact[domain] = append(t.exact[domain], r)
			t.suffix[domain] = append(t.suffix[domain], r)
		}
	}
	for _, bucket := range t.exact {
		sortRoutes(bucket)
	}
	for _, bucket := range t.suffix {
		sortRoutes(bucket)
	}
	for rule, r := range cfg.ByRule {
		if rule == "" {
			return nil, fmt.Errorf("rule route has an empty rule name")
		}
		if err := r.Normalize(); err != nil {
			return nil, fmt.Errorf("rule route %q: %w", rule, err)
		}
		t.byRule[rule] = r
	}
	return t, nil
}

// Normalize canonicalizes the route and applies its defaults. Exported so the
// storage layer can persist exactly what the lookup table will index (notably
// the PROXY default for a domain route with no explicit action).
func (r *Route) Normalize() error {
	r.ID = strings.TrimSpace(r.ID)
	r.Name = strings.TrimSpace(r.Name)
	r.Group = strings.TrimSpace(r.Group)
	r.Country = strings.ToUpper(strings.TrimSpace(r.Country))
	r.NodeID = strings.TrimSpace(r.NodeID)
	if r.ID == "" {
		return fmt.Errorf("id is required")
	}
	if r.Mode == "" {
		r.Mode = ModeAuto
	}
	if r.Mode != ModeAuto && r.Mode != ModeManual {
		return fmt.Errorf("unknown mode %q", r.Mode)
	}
	if r.DataPath == "" {
		r.DataPath = DirectToExit
	}
	if r.DataPath != DirectToExit && r.DataPath != Hairpin {
		return fmt.Errorf("unknown data path %q", r.DataPath)
	}
	switch r.Action {
	case ActionInherit, ActionDirect, ActionProxy, ActionBlock:
	default:
		return fmt.Errorf("unknown action %q", r.Action)
	}
	// A domain route that names an exit country is, by construction, asking for
	// the proxy path; defaulting it to inherit would make the route do nothing
	// unless the domain also happened to be a preset.
	if r.Pattern != "" && r.Action == ActionInherit {
		r.Action = ActionProxy
	}
	if r.Country != "" && (len(r.Country) != 2 || !isAlpha(r.Country)) {
		return fmt.Errorf("country %q is not a two-letter code", r.Country)
	}
	if r.Mode == ModeManual && r.Country == "" && r.NodeID == "" {
		return fmt.Errorf("manual mode needs a country or a node id")
	}
	if r.Pattern != "" {
		if _, _, err := splitPattern(r.Pattern); err != nil {
			return err
		}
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

// splitPattern normalizes a domain pattern and reports whether it is a strict
// wildcard ("*.example.com"). A plain pattern matches the name and its
// subdomains, mirroring the matcher's existing semantics.
func splitPattern(pattern string) (string, bool, error) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(pattern), "."))
	wildcard := strings.HasPrefix(d, "*.")
	if wildcard {
		d = d[2:]
	}
	if d == "" || strings.Contains(d, "*") {
		return "", false, fmt.Errorf("pattern %q is not a valid exact or *.domain wildcard", pattern)
	}
	if strings.Contains(d, ":") || strings.Contains(d, "/") {
		return "", false, fmt.Errorf("pattern %q is not a domain", pattern)
	}
	return d, wildcard, nil
}

// sortRoutes orders a bucket best-first: lower priority first, then longer
// pattern, then exact before wildcard, then id for determinism.
func sortRoutes(bucket []Route) {
	sort.SliceStable(bucket, func(i, j int) bool {
		a, b := bucket[i], bucket[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		aw, bw := strings.HasPrefix(a.Pattern, "*."), strings.HasPrefix(b.Pattern, "*.")
		if aw != bw {
			return !aw
		}
		if len(a.Pattern) != len(b.Pattern) {
			return len(a.Pattern) > len(b.Pattern)
		}
		return a.ID < b.ID
	})
}

// Lookup returns the best operator route for domain. It allocates nothing: the
// buckets are slices built at construction, and names are compared in place.
//
// Every candidate level is considered, not just the deepest one: priority is the
// operator's first word, so a priority-0 route on example.com must beat a
// priority-5 route on a.example.com for x.a.example.com. Specificity only
// breaks a priority tie.
func (t *Table) Lookup(domain string) (Route, bool) {
	if t == nil {
		return Route{}, false
	}
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if d == "" {
		return Route{}, false
	}
	var best Route
	found := false
	consider := func(r Route) {
		if !found || better(r, best) {
			best, found = r, true
		}
	}
	if bucket, ok := t.exact[d]; ok && len(bucket) > 0 {
		consider(bucket[0])
	}
	for i := 0; i < len(d); {
		dot := strings.IndexByte(d[i:], '.')
		if dot < 0 {
			break
		}
		i += dot + 1
		if i >= len(d) {
			break
		}
		if bucket, ok := t.suffix[d[i:]]; ok && len(bucket) > 0 {
			consider(bucket[0])
		}
	}
	return best, found
}

// better orders two candidates: lower priority, then the more specific pattern,
// then exact over wildcard, then id for determinism.
func better(a, b Route) bool {
	if a.Priority != b.Priority {
		return a.Priority < b.Priority
	}
	aw, bw := strings.HasPrefix(a.Pattern, "*."), strings.HasPrefix(b.Pattern, "*.")
	if aw != bw {
		return !aw
	}
	if len(a.Pattern) != len(b.Pattern) {
		return len(a.Pattern) > len(b.Pattern)
	}
	return a.ID < b.ID
}

// ForRule returns the route configured for a matcher rule name (a preset or a
// group), if any. Domain routes always win over rule defaults.
func (t *Table) ForRule(rule string) (Route, bool) {
	if t == nil {
		return Route{}, false
	}
	r, ok := t.byRule[rule]
	return r, ok
}

// Decide resolves the exit policy for a query: an operator domain route first,
// then a rule default, then the table default.
func (t *Table) Decide(domain, rule string) Decision {
	if r, ok := t.Lookup(domain); ok {
		return Decision{Route: r, Source: SourceDomain}
	}
	if r, ok := t.ForRule(rule); ok {
		return Decision{Route: r, Source: SourceRule}
	}
	if t == nil {
		return Decision{Route: Default, Source: SourceDefault}
	}
	return Decision{Route: t.defaultRoute, Source: SourceDefault}
}
