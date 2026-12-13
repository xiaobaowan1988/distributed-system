package resilience

import (
	"math/rand"
	"testing"
	"time"
)

func TestBackoff(t *testing.T) {
	b := Backoff{Base: 10 * time.Millisecond, Max: 80 * time.Millisecond}
	rng := rand.New(rand.NewSource(1))
	for n := 1; n < 10; n++ {
		limit := min(b.Base<<(n-1), b.Max)
		for i := 0; i < 100; i++ {
			if w := b.Wait(n, rng); w <= 0 || w > limit {
				t.Fatalf("attempt %d: wait %v, limit %v", n, w, limit)
			}
		}
	}
}

func TestRetryBudget(t *testing.T) {
	b := &RetryBudget{Ratio: 0.1, Window: time.Second}
	for i := 0; i < 100; i++ {
		b.Request(0)
	}
	n := 0
	for i := 0; i < 100; i++ {
		if b.TryRetry(0) {
			n++
		}
	}
	if n != 10 {
		t.Fatalf("%d retries allowed, want 10", n)
	}
	if b.TryRetry(2 * time.Second) {
		t.Fatal("retry allowed with no recent requests")
	}
}

func TestBreaker(t *testing.T) {
	b := &Breaker{FailureRate: 0.5, MinCalls: 4, Window: 10, Cooldown: time.Second}
	for i := 0; i < 4; i++ {
		b.Record(0, true)
	}
	if b.Allow(0) {
		t.Fatal("open breaker allowed a call")
	}
	if !b.Allow(time.Second) {
		t.Fatal("half-open breaker refused the probe")
	}
	if b.Allow(time.Second) {
		t.Fatal("half-open breaker allowed two probes")
	}
	b.Record(time.Second, false)
	if b.State(time.Second) != Closed {
		t.Fatal("successful probe did not close the breaker")
	}
}

func TestTokenBucket(t *testing.T) {
	tb := &TokenBucket{Rate: 10, Burst: 5}
	n := 0
	for i := 0; i < 100; i++ {
		if tb.Allow(0) {
			n++
		}
	}
	if n != 5 {
		t.Fatalf("burst %d, want 5", n)
	}
	n = 0
	for ms := 1; ms <= 1000; ms++ {
		if tb.Allow(time.Duration(ms) * time.Millisecond) {
			n++
		}
	}
	if n < 9 || n > 11 {
		t.Fatalf("%d in one second, want about 10", n)
	}
}
