package proxy

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"testing"
	"time"

	"hyperdns/internal/database"
)

type allowAllAccess struct{}

func (allowAllAccess) IsIPAllowed(string) (*database.Client, bool) {
	return &database.Client{ID: "c1", Name: "test"}, true
}
func (allowAllAccess) IsAllowAll() bool { return true }

// recordingPolicy records what the relay asked and answers with allow.
type recordingPolicy struct {
	mu    sync.Mutex
	host  string
	allow bool
}

func (p *recordingPolicy) AllowRelay(_ *database.Client, host string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.host = host
	return p.allow
}

// TestRelayPolicyRefusesUnproxiedDestination proves the accept path consults
// the destination policy with a normalized name before any DNS lookup or dial.
func TestRelayPolicyRefusesUnproxiedDestination(t *testing.T) {
	s := NewServer(database.SNIProxySettings{}, "", "", allowAllAccess{})
	p := &recordingPolicy{allow: false}
	s.SetRelayPolicy(p)

	serverConn, clientConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		s.handleConnection(context.Background(), serverConn, true, 443)
		close(done)
	}()

	hello := clientHello(t, &tls.Config{ServerName: "Not-Proxied.Test", MinVersion: tls.VersionTLS12})
	if _, err := clientConn.Write(hello); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleConnection did not return after the policy refused")
	}
	_ = clientConn.Close()

	p.mu.Lock()
	got := p.host
	p.mu.Unlock()
	if got != "not-proxied.test" {
		t.Fatalf("policy saw %q, want lowercased host", got)
	}
	if s.PolicyRefused() != 1 {
		t.Fatalf("PolicyRefused = %d, want 1", s.PolicyRefused())
	}
}

func TestSourceLimiterConcurrency(t *testing.T) {
	l := newSourceLimiter(2, 0)
	if l == nil {
		t.Fatal("limiter is nil with a concurrency bound")
	}
	r1, ok := l.acquire("192.0.2.1")
	if !ok {
		t.Fatal("first acquire refused")
	}
	if _, ok := l.acquire("192.0.2.1"); !ok {
		t.Fatal("second acquire refused")
	}
	if _, ok := l.acquire("192.0.2.1"); ok {
		t.Fatal("third acquire allowed above the concurrency bound")
	}
	r1()
	if _, ok := l.acquire("192.0.2.1"); !ok {
		t.Fatal("acquire after release refused")
	}
}

func TestSourceLimiterRate(t *testing.T) {
	l := newSourceLimiter(0, 2) // burst = max(2*qps, 4) = 4
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }

	for i := 0; i < 4; i++ {
		if _, ok := l.acquire("192.0.2.2"); !ok {
			t.Fatalf("acquire %d refused inside the burst", i)
		}
	}
	if _, ok := l.acquire("192.0.2.2"); ok {
		t.Fatal("acquire allowed above the burst")
	}
	now = now.Add(500 * time.Millisecond)
	if _, ok := l.acquire("192.0.2.2"); !ok {
		t.Fatal("acquire refused after the bucket refilled one token")
	}
}

func TestSourceLimiterDisabled(t *testing.T) {
	if l := newSourceLimiter(0, 0); l != nil {
		t.Fatal("limiter should be nil when both bounds are disabled")
	}
}

func TestSourceLimiterReleaseIsIdempotent(t *testing.T) {
	l := newSourceLimiter(1, 0)
	release, ok := l.acquire("192.0.2.3")
	if !ok {
		t.Fatal("acquire refused")
	}
	release()
	release()
	if _, ok := l.acquire("192.0.2.3"); !ok {
		t.Fatal("acquire refused after double release")
	}
}
