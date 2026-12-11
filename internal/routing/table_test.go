package routing

import "testing"

func mustTable(t *testing.T, cfg Config) *Table {
	t.Helper()
	tbl, err := NewTable(cfg)
	if err != nil {
		t.Fatalf("NewTable: %v", err)
	}
	return tbl
}

func TestLookupPriorityBeatsSpecificity(t *testing.T) {
	tbl := mustTable(t, Config{Routes: []Route{
		{ID: "child", Pattern: "a.example.com", Priority: 5, Enabled: true, Mode: ModeAuto},
		{ID: "parent", Pattern: "example.com", Priority: 0, Enabled: true, Country: "DE", Mode: ModeManual},
	}})
	r, ok := tbl.Lookup("x.a.example.com")
	if !ok || r.ID != "parent" {
		t.Fatalf("got %+v ok=%v, want the priority-0 parent", r, ok)
	}
}

func TestLookupLongestPatternAtSamePriority(t *testing.T) {
	tbl := mustTable(t, Config{Routes: []Route{
		{ID: "wide", Pattern: "*.example.com", Priority: 1, Enabled: true, Country: "DE", Mode: ModeManual},
		{ID: "narrow", Pattern: "*.a.example.com", Priority: 1, Enabled: true, Country: "TR", Mode: ModeManual},
	}})
	r, _ := tbl.Lookup("x.a.example.com")
	if r.ID != "narrow" {
		t.Fatalf("got %q, want the longer pattern", r.ID)
	}
}

func TestLookupExactBeatsWildcardOnTie(t *testing.T) {
	tbl := mustTable(t, Config{Routes: []Route{
		{ID: "wild", Pattern: "*.example.com", Priority: 1, Enabled: true, Country: "DE", Mode: ModeManual},
		{ID: "exact", Pattern: "a.example.com", Priority: 1, Enabled: true, Country: "TR", Mode: ModeManual},
	}})
	r, _ := tbl.Lookup("a.example.com")
	if r.ID != "exact" {
		t.Fatalf("got %q, want exact over wildcard", r.ID)
	}
	r, _ = tbl.Lookup("b.example.com")
	if r.ID != "wild" {
		t.Fatalf("got %q, want the wildcard for a different subdomain", r.ID)
	}
}

func TestLookupWildcardIsStrictButPlainCoversSubdomains(t *testing.T) {
	tbl := mustTable(t, Config{Routes: []Route{
		{ID: "wild", Pattern: "*.example.com", Priority: 1, Enabled: true, Country: "DE", Mode: ModeManual},
	}})
	if _, ok := tbl.Lookup("example.com"); ok {
		t.Fatal("*.example.com must not match the apex")
	}
	tbl = mustTable(t, Config{Routes: []Route{
		{ID: "plain", Pattern: "example.com", Priority: 1, Enabled: true, Country: "NL", Mode: ModeManual},
	}})
	for _, name := range []string{"example.com", "api.example.com", "a.b.example.com"} {
		if r, ok := tbl.Lookup(name); !ok || r.ID != "plain" {
			t.Errorf("%s: got %+v ok=%v, want plain", name, r, ok)
		}
	}
}

func TestLookupIgnoresDisabledAndCanonicalizes(t *testing.T) {
	tbl := mustTable(t, Config{Routes: []Route{
		{ID: "off", Pattern: "off.example.com", Priority: 1, Enabled: false},
		{ID: "on", Pattern: "On.Example.COM.", Priority: 2, Enabled: true, Country: "de", Mode: ModeManual},
	}})
	if _, ok := tbl.Lookup("off.example.com"); ok {
		t.Fatal("disabled route matched")
	}
	r, ok := tbl.Lookup("on.example.com")
	if !ok || r.Country != "DE" || r.Pattern != "on.example.com" {
		t.Fatalf("got %+v, want canonicalized country/pattern", r)
	}
}

func TestDecidePrefersDomainThenRuleThenDefault(t *testing.T) {
	tbl := mustTable(t, Config{
		Routes: []Route{{ID: "domain", Pattern: "game.example.com", Priority: 1, Enabled: true, Country: "DE", Mode: ModeManual}},
		ByRule: map[string]Route{"Riot Games & Valorant": {ID: "rule", Country: "TR", Mode: ModeManual, Enabled: true}},
	})
	if d := tbl.Decide("game.example.com", "Riot Games & Valorant"); d.Source != SourceDomain || d.Route.ID != "domain" {
		t.Fatalf("domain route lost: %+v", d)
	}
	if d := tbl.Decide("other.example.com", "Riot Games & Valorant"); d.Source != SourceRule || d.Route.Country != "TR" {
		t.Fatalf("rule route not used: %+v", d)
	}
	if d := tbl.Decide("nothing.test", "Unknown"); d.Source != SourceDefault || d.Route.Mode != ModeAuto {
		t.Fatalf("default not used: %+v", d)
	}
}

func TestDomainRouteDefaultsToProxyAction(t *testing.T) {
	tbl := mustTable(t, Config{Routes: []Route{
		{ID: "game", Pattern: "game.test", Priority: 1, Enabled: true, Country: "DE", Mode: ModeManual},
		{ID: "blocked", Pattern: "blocked.test", Priority: 1, Enabled: true, Action: ActionBlock},
	}})
	r, ok := tbl.Lookup("game.test")
	if !ok || r.Action != ActionProxy {
		t.Fatalf("game route action = %q ok=%v, want proxy", r.Action, ok)
	}
	r, _ = tbl.Lookup("blocked.test")
	if r.Action != ActionBlock {
		t.Fatalf("explicit block action lost: %q", r.Action)
	}
}

func TestNewTableValidation(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"duplicate id", Config{Routes: []Route{{ID: "a", Pattern: "a.test", Enabled: true}, {ID: "a", Pattern: "b.test", Enabled: true}}}},
		{"bad wildcard", Config{Routes: []Route{{ID: "a", Pattern: "foo.*.test", Enabled: true}}}},
		{"manual without target", Config{Routes: []Route{{ID: "a", Pattern: "a.test", Enabled: true, Mode: ModeManual}}}},
		{"unknown mode", Config{Routes: []Route{{ID: "a", Pattern: "a.test", Enabled: true, Mode: "sometimes"}}}},
		{"bad country", Config{Routes: []Route{{ID: "a", Pattern: "a.test", Enabled: true, Mode: ModeManual, Country: "DEU"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewTable(tc.cfg); err == nil {
				t.Fatal("NewTable accepted an invalid config")
			}
		})
	}
}
