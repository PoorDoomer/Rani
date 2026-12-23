package abuse

import (
	"math"
	"sync"
	"time"
)

const (
	limiterMaxEntries   = 10000
	limiterPruneEvery   = 30 * time.Second
	limiterTokenEpsilon = 1e-9
)

type tokenBucket struct {
	tokens float64
	last   time.Time
}

// Limiter is an in-memory, concurrency-safe token-bucket rate limiter keyed
// by an arbitrary string (typically a blind IP token in hex). Buckets that
// have refilled to full are pruned periodically, and when the map grows
// beyond 10,000 entries the oldest buckets are evicted, keeping memory
// bounded without a background goroutine.
type Limiter struct {
	mu         sync.Mutex
	rate       float64 // tokens added per second
	burst      float64 // maximum tokens per bucket
	buckets    map[string]*tokenBucket
	lastPrune  time.Time
	maxEntries int
	pruneEvery time.Duration
}

// NewLimiter creates a limiter refilling at rate tokens per second with the
// given maximum burst capacity.
func NewLimiter(rate float64, burst float64) *Limiter {
	if rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		rate = 0
	}
	if burst < 0 || math.IsNaN(burst) || math.IsInf(burst, 0) {
		burst = 0
	}
	return &Limiter{
		rate:       rate,
		burst:      burst,
		buckets:    make(map[string]*tokenBucket),
		maxEntries: limiterMaxEntries,
		pruneEvery: limiterPruneEvery,
	}
}

// Allow consumes one token for key at time now.
func (l *Limiter) Allow(key string, now time.Time) bool {
	return l.AllowN(key, 1, now)
}

// AllowN consumes cost tokens for key at time now, returning false when the
// bucket has fewer than cost tokens available.
func (l *Limiter) AllowN(key string, cost float64, now time.Time) bool {
	if cost <= 0 {
		return true
	}
	if math.IsNaN(cost) || math.IsInf(cost, 0) {
		return false
	}
	if l.burst <= 0 || cost > l.burst+limiterTokenEpsilon {
		return false
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.buckets == nil {
		l.buckets = make(map[string]*tokenBucket)
	}
	if l.maxEntries <= 0 {
		l.maxEntries = limiterMaxEntries
	}

	l.maybePruneLocked(now)

	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxEntries {
			l.evictOldestLocked(len(l.buckets) - l.maxEntries + 1)
		}
		b = &tokenBucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	} else if now.After(b.last) {
		elapsed := now.Sub(b.last).Seconds()
		b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rate)
		b.last = now
	}

	if b.tokens+limiterTokenEpsilon < cost {
		return false
	}
	b.tokens -= cost
	if b.tokens < 0 {
		b.tokens = 0
	}
	return true
}

func (l *Limiter) maybePruneLocked(now time.Time) {
	needPrune := len(l.buckets) >= l.maxEntries
	if !needPrune {
		if l.lastPrune.IsZero() || now.Sub(l.lastPrune) >= l.pruneEvery || now.Before(l.lastPrune) {
			needPrune = true
		}
	}
	if !needPrune {
		return
	}
	l.lastPrune = now
	for k, b := range l.buckets {
		// A bucket may only be dropped when it would be full by now: dropping
		// a partially spent bucket early would hand the client free tokens.
		tokens := b.tokens
		if now.After(b.last) {
			tokens = math.Min(l.burst, tokens+now.Sub(b.last).Seconds()*l.rate)
		}
		if tokens >= l.burst-limiterTokenEpsilon {
			delete(l.buckets, k)
		}
	}
	if len(l.buckets) >= l.maxEntries {
		l.evictOldestLocked(len(l.buckets) - l.maxEntries + 1)
	}
}

// evictOldestLocked removes up to n buckets with the oldest last-use time.
func (l *Limiter) evictOldestLocked(n int) {
	for ; n > 0 && len(l.buckets) > 0; n-- {
		var oldestKey string
		var oldest time.Time
		first := true
		for k, b := range l.buckets {
			if first || b.last.Before(oldest) {
				oldestKey, oldest, first = k, b.last, false
			}
		}
		delete(l.buckets, oldestKey)
	}
}

// Len reports the number of tracked buckets (useful for tests and metrics).
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
