package nodesvc

import (
	"path/filepath"
	"testing"
	"time"

	"hyperdns/internal/core/matcher"
	"hyperdns/internal/crypto"
	"hyperdns/internal/database"
	"hyperdns/internal/routing"
)

type fakeClients struct{ clients []database.Client }

func (f fakeClients) ListClients() ([]database.Client, error) { return f.clients, nil }

type fakeRules struct{}

func (fakeRules) SnapshotRules() (enabled, proxied, blocked, direct []string) {
	return []string{"Riot Games & Valorant"}, []string{"custom.test"}, nil, nil
}

func testService(t *testing.T) (*Service, *database.DB) {
	t.Helper()
	cipher, err := crypto.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Create(filepath.Join(t.TempDir(), "data.db"), cipher)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clients := fakeClients{clients: []database.Client{{
		ID: "c1", Name: "one", Enabled: true, AllowedIPs: []string{"5.6.7.8"},
		CustomPolicies: []string{"enable_riot"},
	}}}
	s, err := New(db, clients, fakeRules{}, RelaySettings{Ports: []int{80, 443}, MaxConnsPerIP: 8})
	if err != nil {
		t.Fatal(err)
	}
	return s, db
}

func TestNodeLifecycleAndSnapshot(t *testing.T) {
	s, _ := testService(t)
	deNode, token, err := s.CreateNode("frankfurt", "de", "203.0.113.10", 100)
	if err != nil {
		t.Fatal(err)
	}
	if deNode.Status != "active" || token == "" {
		t.Fatalf("bad create result: %+v token=%q", deNode, token)
	}
	if _, _, _, err := s.Enroll(token, "3.0.0"); err != nil {
		t.Fatalf("enroll: %v", err)
	}
	if _, _, _, err := s.Enroll(token, "3.0.0"); err == nil {
		t.Fatal("the enrollment token was accepted twice")
	}

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.AllowedIPs) != 1 || snap.AllowedIPs[0] != "5.6.7.8" {
		t.Fatalf("allowed IPs = %v", snap.AllowedIPs)
	}
	if len(snap.ClientPolicies["5.6.7.8"]) != 1 {
		t.Fatalf("client policies = %v", snap.ClientPolicies)
	}
	if len(snap.Rules.Enabled) != 1 || len(snap.Rules.Proxied) != 1 {
		t.Fatalf("rules = %+v", snap.Rules)
	}
}

func TestResolveExitByCountryAndClientOverride(t *testing.T) {
	s, db := testService(t)
	_, deToken, _ := s.CreateNode("frankfurt", "DE", "203.0.113.10", 100)
	_, deAgent, _, err := s.Enroll(deToken, "3.0.0")
	if err != nil {
		t.Fatal(err)
	}
	_, trToken, _ := s.CreateNode("istanbul", "TR", "198.51.100.20", 100)
	_, trAgent, _, err := s.Enroll(trToken, "3.0.0")
	if err != nil {
		t.Fatal(err)
	}
	// Without a route the default is auto; make DE the only healthy node.
	if _, err := s.Heartbeat(deAgent, Heartbeat{ActiveRelays: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Heartbeat(trAgent, Heartbeat{ActiveRelays: 1}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutRoute(database.RouteRecord{Route: routing.Route{
		ID: "game-de", Pattern: "game.test", Country: "DE", Mode: routing.ModeManual, Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}
	ip, ok := s.ResolveExit("game.test", "", "")
	if !ok || ip != "203.0.113.10" {
		t.Fatalf("ResolveExit = %q,%v want DE", ip, ok)
	}
	if err := s.SetClientRoute(database.ClientRouteRecord{
		ClientID: "c1", Mode: string(routing.ModeManual), Country: "TR",
	}); err != nil {
		t.Fatal(err)
	}
	ip, ok = s.ResolveExit("game.test", "", "c1")
	if !ok || ip != "198.51.100.20" {
		t.Fatalf("client override = %q,%v want TR", ip, ok)
	}
}

func TestDecideActionFromOperatorRoutes(t *testing.T) {
	s, db := testService(t)
	if err := db.PutRoute(database.RouteRecord{Route: routing.Route{
		ID: "game", Name: "Game", Pattern: "game.test", Country: "DE", Mode: routing.ModeManual, Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutRoute(database.RouteRecord{Route: routing.Route{
		ID: "blocked", Name: "Block", Pattern: "blocked.test", Action: routing.ActionBlock, Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}
	a, name, ok := s.DecideAction("game.test", nil)
	if !ok || a != matcher.ActionProxy || name != "Game" {
		t.Fatalf("game decision = %v %q %v", a, name, ok)
	}
	a, _, ok = s.DecideAction("blocked.test", nil)
	if !ok || a != matcher.ActionBlock {
		t.Fatalf("block decision = %v %v", a, ok)
	}
	if _, _, ok := s.DecideAction("untouched.test", nil); ok {
		t.Fatal("unknown domain produced an operator decision")
	}
}

func TestNodeStatusStopsSelection(t *testing.T) {
	s, _ := testService(t)
	n, token, _ := s.CreateNode("x", "DE", "203.0.113.30", 10)
	_, agent, _, err := s.Enroll(token, "3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Heartbeat(agent, Heartbeat{ActiveRelays: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus(n.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	if ip, ok := s.ResolveExit("anything.test", "", ""); ok {
		t.Fatalf("disabled node still answered %q", ip)
	}
}

func TestHeartbeatPersistsHealthAndVersion(t *testing.T) {
	s, _ := testService(t)
	_, token, _ := s.CreateNode("x", "DE", "203.0.113.40", 10)
	_, agent, _, err := s.Enroll(token, "3")
	if err != nil {
		t.Fatal(err)
	}
	v1 := s.Version()
	if _, err := s.Heartbeat(agent, Heartbeat{ActiveRelays: 7, CPUPct: 12.5, AgentVersion: "3.0.1"}); err != nil {
		t.Fatal(err)
	}
	if s.Version() <= v1 {
		t.Fatal("heartbeat did not bump the config version")
	}
	recs, _ := s.ListNodes()
	if !recs[0].Health.Healthy || recs[0].Health.UpdatedAt.IsZero() || recs[0].AgentVersion != "3.0.1" {
		t.Fatalf("health not persisted: %+v", recs[0])
	}
}

func TestHeartbeatRejectsUnknownToken(t *testing.T) {
	s, _ := testService(t)
	if _, err := s.Heartbeat("nope", Heartbeat{}); err == nil {
		t.Fatal("unknown agent token accepted")
	}
}

func TestSnapshotExpiryWindow(t *testing.T) {
	s, _ := testService(t)
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.ExpiresAt.Before(time.Now().Add(29 * time.Minute)) {
		t.Fatalf("snapshot expiry too short: %v", snap.ExpiresAt)
	}
}
