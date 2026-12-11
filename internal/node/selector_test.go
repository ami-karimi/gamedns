package node

import (
	"errors"
	"testing"
	"time"
)

func testNode(id, country string, irtt time.Duration) Node {
	return Node{
		ID: id, Name: id, Country: country, PublicIPv4: "203.0.113.10",
		MaxRelays: 100, Status: StatusActive,
		Health: Health{
			Healthy: true, IRTT: irtt, ActiveRelays: 5, CPUPct: 10,
			UpdatedAt: time.Now(),
		},
	}
}

func newTestSelector(t *testing.T, nodes ...Node) *Selector {
	t.Helper()
	s, err := NewSelector(nodes)
	if err != nil {
		t.Fatalf("NewSelector: %v", err)
	}
	return s
}

func TestManualCountryPicksBestInCountry(t *testing.T) {
	s := newTestSelector(t,
		testNode("de-1", "DE", 90*time.Millisecond),
		testNode("de-2", "DE", 40*time.Millisecond),
		testNode("tr-1", "TR", 30*time.Millisecond),
	)
	d, err := s.Select(Request{Country: "de"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Node.ID != "de-2" {
		t.Fatalf("picked %q, want the lowest-RTT DE node", d.Node.ID)
	}
}

func TestUnhealthyAndCapacityAreExcluded(t *testing.T) {
	bad := testNode("de-bad", "DE", 10*time.Millisecond)
	bad.Health.Healthy = false
	drain := testNode("de-drain", "DE", 10*time.Millisecond)
	drain.Status = StatusDraining
	full := testNode("de-full", "DE", 10*time.Millisecond)
	full.MaxRelays = 5 // ActiveRelays is 5
	s := newTestSelector(t, bad, drain, full)
	if _, err := s.Select(Request{Country: "DE", Fallback: FallbackFailClosed}); !errors.Is(err, ErrNoHealthyNode) {
		t.Fatalf("err = %v, want ErrNoHealthyNode", err)
	}
}

func TestCountryFallback(t *testing.T) {
	s := newTestSelector(t, testNode("tr-1", "TR", 30*time.Millisecond))
	d, err := s.Select(Request{Country: "DE", Fallback: FallbackNearest})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Fallback || d.Node.Country != "TR" || d.Reason != "country_unavailable" {
		t.Fatalf("got %+v, want a marked TR fallback", d)
	}
}

func TestFailClosed(t *testing.T) {
	s := newTestSelector(t, testNode("tr-1", "TR", 30*time.Millisecond))
	if _, err := s.Select(Request{Country: "DE", Fallback: FallbackFailClosed}); !errors.Is(err, ErrNoHealthyNode) {
		t.Fatalf("err = %v", err)
	}
}

func TestPinnedNodeWinsAndUnknownFails(t *testing.T) {
	s := newTestSelector(t,
		testNode("de-1", "DE", 10*time.Millisecond),
		testNode("tr-1", "TR", 90*time.Millisecond),
	)
	d, err := s.Select(Request{Country: "DE", PinnedNode: "tr-1"})
	if err != nil || d.Node.ID != "tr-1" || d.Reason != "pinned" {
		t.Fatalf("got %+v err=%v, want the pin", d, err)
	}
	if _, err := s.Select(Request{PinnedNode: "nope"}); !errors.Is(err, ErrUnknownNode) {
		t.Fatalf("err = %v, want ErrUnknownNode", err)
	}
}

func TestStickyKeepsNodeUntilTTL(t *testing.T) {
	now := time.Unix(1000, 0)
	a := testNode("a", "TR", 40*time.Millisecond)
	b := testNode("b", "TR", 40*time.Millisecond)
	s := newTestSelector(t, a, b)
	s.now = func() time.Time { return now }

	first, err := s.Select(Request{ClientKey: "5.6.7.8", RuleKey: "riot"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Node.ID != "a" {
		t.Fatalf("tie should choose lexicographically first, got %q", first.Node.ID)
	}

	// Make b clearly better; sticky must still hold a.
	b2 := b
	b2.Health.IRTT = 5 * time.Millisecond
	if err := s.Replace([]Node{a, b2}); err != nil {
		t.Fatal(err)
	}
	again, err := s.Select(Request{ClientKey: "5.6.7.8", RuleKey: "riot"})
	if err != nil {
		t.Fatal(err)
	}
	if again.Node.ID != "a" || again.Reason != "sticky" {
		t.Fatalf("got %+v, want sticky a", again)
	}

	now = now.Add(11 * time.Minute)
	after, err := s.Select(Request{ClientKey: "5.6.7.8", RuleKey: "riot"})
	if err != nil {
		t.Fatal(err)
	}
	if after.Node.ID != "b" {
		t.Fatalf("after TTL got %q, want b", after.Node.ID)
	}
}

func TestStaleHealthIsExcluded(t *testing.T) {
	now := time.Unix(2000, 0)
	n := testNode("de-1", "DE", 10*time.Millisecond)
	n.Health.UpdatedAt = now.Add(-5 * time.Minute)
	s := newTestSelector(t, n)
	s.now = func() time.Time { return now }
	if _, err := s.Select(Request{Country: "DE", Fallback: FallbackFailClosed}); !errors.Is(err, ErrNoHealthyNode) {
		t.Fatalf("err = %v, want stale node excluded", err)
	}
}

func TestSelectorValidation(t *testing.T) {
	cases := []struct {
		name  string
		nodes []Node
	}{
		{"duplicate id", []Node{testNode("a", "DE", time.Millisecond), testNode("a", "TR", time.Millisecond)}},
		{"bad country", []Node{{ID: "a", Country: "DEU", PublicIPv4: "203.0.113.1", Status: StatusActive}}},
		{"bad ip", []Node{{ID: "a", Country: "DE", PublicIPv4: "not-an-ip", Status: StatusActive}}},
		{"bad status", []Node{{ID: "a", Country: "DE", PublicIPv4: "203.0.113.1", Status: "sleeping"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewSelector(tc.nodes); err == nil {
				t.Fatal("NewSelector accepted an invalid node")
			}
		})
	}
}
