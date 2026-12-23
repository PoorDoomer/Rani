package abuse

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestLimiterBurstAndRefill(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(2, 3) // 2 tokens/sec, burst 3

	for i := 0; i < 3; i++ {
		if !l.Allow("ip-a", now) {
			t.Fatalf("call %d within burst denied", i+1)
		}
	}
	if l.Allow("ip-a", now) {
		t.Fatal("call beyond burst allowed")
	}

	// Half a second refills exactly one token.
	now = now.Add(500 * time.Millisecond)
	if !l.Allow("ip-a", now) {
		t.Fatal("refilled token denied")
	}
	if l.Allow("ip-a", now) {
		t.Fatal("second call without refill allowed")
	}

	// Long idle caps tokens at burst.
	now = now.Add(10 * time.Second)
	for i := 0; i < 3; i++ {
		if !l.Allow("ip-a", now) {
			t.Fatalf("post-idle call %d denied", i+1)
		}
	}
	if l.Allow("ip-a", now) {
		t.Fatal("tokens exceeded burst after idle")
	}

	// Keys are independent.
	if !l.Allow("ip-b", now) {
		t.Fatal("independent key denied")
	}
}

func TestLimiterBucketsStartFull(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(0.5, 3.5)
	if !l.Allow("k", now) {
		t.Fatal("first call denied")
	}
	if !l.Allow("k", now) {
		t.Fatal("second call denied")
	}
	if !l.Allow("k", now) {
		t.Fatal("fractional initial token denied")
	}
	if l.Allow("k", now) {
		t.Fatal("fourth call allowed")
	}
}

func TestLimiterAllowN(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(1, 5)

	if !l.AllowN("k", 3, now) {
		t.Fatal("AllowN(3) of burst 5 denied")
	}
	if l.AllowN("k", 3, now) {
		t.Fatal("AllowN(3) with 2 tokens left allowed")
	}
	if !l.AllowN("k", 2, now) {
		t.Fatal("AllowN(2) with 2 tokens left denied")
	}
	if l.AllowN("k", 1, now) {
		t.Fatal("empty bucket allowed a token")
	}
	if !l.AllowN("k", 0, now) {
		t.Fatal("zero-cost request denied")
	}
	if l.AllowN("k", 6, now) {
		t.Fatal("cost above burst allowed")
	}
	now = now.Add(4 * time.Second)
	if !l.AllowN("k", 4, now) {
		t.Fatal("AllowN(4) after 4s refill denied")
	}
}

func TestLimiterZeroRateAndBurst(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(0, 2)
	if !l.Allow("k", now) || !l.Allow("k", now) {
		t.Fatal("burst calls denied")
	}
	if l.Allow("k", now.Add(time.Hour)) {
		t.Fatal("zero-rate limiter refilled")
	}
	empty := NewLimiter(1, 0)
	if empty.Allow("k", now) {
		t.Fatal("zero-burst limiter allowed a call")
	}
}

func TestLimiterClockGoingBackwards(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(1, 2)
	if !l.Allow("k", now) || !l.Allow("k", now) {
		t.Fatal("burst calls denied")
	}
	// Earlier timestamp must not refill or corrupt the bucket.
	if l.Allow("k", now.Add(-time.Hour)) {
		t.Fatal("call with backwards clock allowed")
	}
	if !l.Allow("k", now.Add(time.Second)) {
		t.Fatal("refill after clock skew denied")
	}
}

func TestLimiterEvictsIdleAndFullEntries(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(1, 2)
	for i := 0; i < 50; i++ {
		if !l.Allow(fmt.Sprintf("k-%d", i), now) {
			t.Fatalf("key %d denied", i)
		}
	}
	if l.Len() != 50 {
		t.Fatalf("Len = %d, want 50", l.Len())
	}
	// Buckets that would have refilled to full during a long idle period are
	// evicted on the next prune.
	before := l.Len()
	if !l.Allow("fresh", now.Add(11*time.Minute)) {
		t.Fatal("fresh key denied after long idle")
	}
	if l.Len() >= before {
		t.Fatalf("stale buckets were not pruned: before=%d after=%d", before, l.Len())
	}
	if l.Len() != 1 {
		t.Fatalf("Len = %d after prune, want 1", l.Len())
	}
}

func TestLimiterMaxEntriesBounded(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(1, 1)
	l.maxEntries = 16
	l.pruneEvery = time.Hour

	for i := 0; i < 100; i++ {
		if !l.Allow(fmt.Sprintf("spent-%d", i), now) {
			t.Fatalf("key %d denied", i)
		}
	}
	if l.Len() > 16 {
		t.Fatalf("Len = %d, want <= 16", l.Len())
	}
	// A new key must still be admitted after eviction.
	now = now.Add(time.Second)
	if !l.Allow("newcomer", now) {
		t.Fatal("new key denied after eviction")
	}
	if l.Len() > 16 {
		t.Fatalf("Len = %d after newcomer, want <= 16", l.Len())
	}
}

func TestLimiterConcurrent(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := NewLimiter(100, 1000)
	var wg sync.WaitGroup
	const goroutines = 16
	const calls = 300

	var mu sync.Mutex
	allowed := 0
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < calls; i++ {
				if l.Allow(fmt.Sprintf("k-%d", g%4), now) {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			}
		}(g)
	}
	wg.Wait()

	// 4 keys x burst 1000 = 4000 maximum tokens at a frozen timestamp
	// (4800 calls are attempted in total).
	if allowed != 4000 {
		t.Fatalf("allowed = %d, want 4000", allowed)
	}
	if l.Len() > 4 {
		t.Fatalf("Len = %d, want <= 4", l.Len())
	}
}
