// Package resilience is step 8: keeping one slow part from taking the
// whole system down.
//
// A slow dependency holds its callers' resources; callers that retry
// blindly multiply its load (a retry storm), so it never recovers. The
// tools here limit both:
//
//   - Backoff: wait longer between attempts, with random jitter so that
//     clients do not retry in lockstep.
//   - RetryBudget: retries may be at most a fraction of requests.
//   - Breaker: after many failures, stop calling a node for a while (fail
//     fast), then let a few probes through.
//   - TokenBucket: admit at most a given rate (load shedding on servers).
//
// Deadlines are carried in requests (msg.Request.Budget): a server drops
// work nobody is waiting for any more.
//
// All of them take the current time as an argument, so they work on any
// clock, simulated or real.
package resilience

import (
	"math/rand"
	"time"
)

// Backoff computes waits between attempts: Base, 2*Base, 4*Base... up to
// Max, each with "full jitter" (a random wait between 0 and the cap).
type Backoff struct {
	Base, Max time.Duration
}

// Wait returns how long to wait before attempt n (n = 1 is the first
// retry).
func (b Backoff) Wait(n int, rng *rand.Rand) time.Duration {
	if n <= 0 || b.Base <= 0 {
		return 0
	}
	d := b.Base
	for i := 1; i < n && d < b.Max; i++ {
		d *= 2
	}
	if b.Max > 0 && d > b.Max {
		d = b.Max
	}
	return time.Duration(rng.Int63n(int64(d))) + 1
}

// RetryBudget allows retries as long as they stay under Ratio of first
// attempts (plus MinPerSecond, so a quiet client can still retry). It
// counts over a sliding window.
type RetryBudget struct {
	Ratio        float64
	MinPerSecond float64
	Window       time.Duration

	events []budgetEvent
}

type budgetEvent struct {
	at    time.Duration
	retry bool
}

func (b *RetryBudget) trim(now time.Duration) {
	w := b.Window
	if w == 0 {
		w = 10 * time.Second
	}
	i := 0
	for i < len(b.events) && now-b.events[i].at > w {
		i++
	}
	b.events = b.events[i:]
}

// Request records a first attempt.
func (b *RetryBudget) Request(now time.Duration) {
	b.trim(now)
	b.events = append(b.events, budgetEvent{at: now})
}

// TryRetry reports whether a retry is allowed now, and records it if so.
func (b *RetryBudget) TryRetry(now time.Duration) bool {
	b.trim(now)
	var firsts, retries float64
	for _, e := range b.events {
		if e.retry {
			retries++
		} else {
			firsts++
		}
	}
	w := b.Window
	if w == 0 {
		w = 10 * time.Second
	}
	if retries+1 > firsts*b.Ratio+b.MinPerSecond*w.Seconds() {
		return false
	}
	b.events = append(b.events, budgetEvent{at: now, retry: true})
	return true
}

// BreakerState is the state of a circuit breaker.
type BreakerState int

const (
	Closed   BreakerState = iota // calls go through
	Open                         // calls fail fast
	HalfOpen                     // a few probe calls go through
)

func (s BreakerState) String() string {
	return [...]string{"closed", "open", "half-open"}[s]
}

// Breaker is a circuit breaker for one destination. It trips when, among
// the last Window results, at least MinCalls were seen and the failure
// rate reached FailureRate. It stays open for Cooldown, then lets one
// probe through: success closes it, failure opens it again.
type Breaker struct {
	FailureRate float64
	MinCalls    int
	Window      int
	Cooldown    time.Duration

	state    BreakerState
	results  []bool // recent results, true = failure
	openedAt time.Duration
	probing  bool
}

// State returns the breaker's state at time now.
func (b *Breaker) State(now time.Duration) BreakerState {
	if b.state == Open && now-b.openedAt >= b.Cooldown {
		b.state = HalfOpen
		b.probing = false
	}
	return b.state
}

// Allow reports whether a call may go out now.
func (b *Breaker) Allow(now time.Duration) bool {
	switch b.State(now) {
	case Closed:
		return true
	case HalfOpen:
		if b.probing {
			return false
		}
		b.probing = true
		return true
	}
	return false
}

// Record records the result of a call.
func (b *Breaker) Record(now time.Duration, failed bool) {
	switch b.State(now) {
	case HalfOpen:
		b.probing = false
		if failed {
			b.state, b.openedAt = Open, now
		} else {
			b.state, b.results = Closed, nil
		}
		return
	case Open:
		return
	}
	w := b.Window
	if w == 0 {
		w = 20
	}
	b.results = append(b.results, failed)
	if len(b.results) > w {
		b.results = b.results[len(b.results)-w:]
	}
	fails := 0
	for _, f := range b.results {
		if f {
			fails++
		}
	}
	if len(b.results) >= b.MinCalls && float64(fails) >= b.FailureRate*float64(len(b.results)) {
		b.state, b.openedAt, b.results = Open, now, nil
	}
}

// TokenBucket admits up to Rate events per second, with bursts up to
// Burst.
type TokenBucket struct {
	Rate  float64
	Burst float64

	tokens float64
	last   time.Duration
	init   bool
}

// Allow takes a token if one is available.
func (t *TokenBucket) Allow(now time.Duration) bool {
	if !t.init {
		t.tokens, t.last, t.init = t.Burst, now, true
	}
	t.tokens += (now - t.last).Seconds() * t.Rate
	if t.tokens > t.Burst {
		t.tokens = t.Burst
	}
	t.last = now
	if t.tokens < 1 {
		return false
	}
	t.tokens--
	return true
}
