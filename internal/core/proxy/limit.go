package proxy

import (
	"hash/maphash"
	"sync"
	"time"
)

// sourceLimitBuckets is the size of the per-source limit table: a power of two
// so the index is a mask. A fixed table is used instead of a map keyed by
// address because the source of a relay is whatever address the client happens
// to hold — mobile networks rotate them, and a scanner can present new ones — so
// a map would let the limiter itself become the memory-exhaustion vector. Two
// sources sharing a bucket lose some fairness, never safety, and the hash seed
// is drawn per process so the pairing cannot be chosen from outside.
const sourceLimitBuckets = 1 << 13

// minSourceBurst keeps a low configured rate from clipping the handful of
// parallel connections a game console or a launcher opens when it starts.
const minSourceBurst = 4

// sourceBucket is one cell of the fixed table. active counts relays this bucket
// currently holds; tokens is a token bucket for new connections.
type sourceBucket struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
	active int
}

// sourceLimiter bounds how much one source address may ask of the relay: how
// many relays it may hold at once and how many new ones it may open per second.
// Both dimensions are optional; newSourceLimiter returns nil when both are off,
// which makes the check on the accept path a single nil compare.
type sourceLimiter struct {
	maxConns int
	qps      float64
	burst    float64
	seed     maphash.Seed
	buckets  []sourceBucket
	now      func() time.Time
}

func newSourceLimiter(maxConns, qps int) *sourceLimiter {
	if maxConns <= 0 && qps <= 0 {
		return nil
	}
	l := &sourceLimiter{
		maxConns: maxConns,
		qps:      float64(qps),
		seed:     maphash.MakeSeed(),
		buckets:  make([]sourceBucket, sourceLimitBuckets),
		now:      time.Now,
	}
	if qps > 0 {
		l.burst = float64(qps) * 2
		if l.burst < minSourceBurst {
			l.burst = minSourceBurst
		}
	}
	return l
}

// acquire admits one new relay for ip and returns the release that must be
// called when it ends. It fails when the source already holds maxConns relays
// or has spent its connection budget. A failed acquire holds nothing.
func (l *sourceLimiter) acquire(ip string) (func(), bool) {
	b := &l.buckets[maphash.String(l.seed, ip)&(sourceLimitBuckets-1)]
	now := l.now()

	b.mu.Lock()
	if l.qps > 0 {
		if b.last.IsZero() {
			// First connection through this bucket starts full, so a fresh
			// client is not penalised for the process having just started.
			b.tokens = l.burst
		} else if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
			b.tokens += elapsed * l.qps
			if b.tokens > l.burst {
				b.tokens = l.burst
			}
		}
		b.last = now
	}
	if l.maxConns > 0 && b.active >= l.maxConns {
		b.mu.Unlock()
		return nil, false
	}
	if l.qps > 0 {
		if b.tokens < 1 {
			b.mu.Unlock()
			return nil, false
		}
		b.tokens--
	}
	b.active++
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			if b.active > 0 {
				b.active--
			}
			b.mu.Unlock()
		})
	}, true
}
