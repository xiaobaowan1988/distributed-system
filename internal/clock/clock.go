// Package clock is step 4: ordering events without a shared clock.
//
// Machine clocks drift and jump, so timestamps from different machines
// cannot say which event came first. This package has the alternatives:
//
//   - Lamport: a counter that respects cause and effect: if A could have
//     influenced B, A's number is smaller.
//   - Vector: one counter per node; it can also tell that two events did
//     not know about each other (concurrent), instead of silently picking
//     one.
//   - HLC (hybrid logical clock): wall time when clocks agree, a logical
//     counter when they do not, so timestamps stay close to real time and
//     still respect causality.
//   - Lease: a time-limited right, measured on the monotonic clock and
//     shortened by the worst drift we allow.
package clock

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Lamport is a Lamport clock.
type Lamport struct{ t uint64 }

// Tick records a local event and returns its time.
func (l *Lamport) Tick() uint64 { l.t++; return l.t }

// Observe records receiving a message stamped t and returns the time of
// the receive event.
func (l *Lamport) Observe(t uint64) uint64 {
	if t > l.t {
		l.t = t
	}
	l.t++
	return l.t
}

// Now returns the clock without advancing it.
func (l *Lamport) Now() uint64 { return l.t }

// Ordering is how two vector times relate.
type Ordering int

const (
	Equal Ordering = iota
	Before
	After
	Concurrent
)

func (o Ordering) String() string { return [...]string{"相同", "之前", "之后", "并发"}[o] }

// Vector is a vector clock: node → number of events seen from it.
type Vector map[string]uint64

// Copy returns a copy.
func (v Vector) Copy() Vector {
	c := Vector{}
	for k, n := range v {
		c[k] = n
	}
	return c
}

// Tick records a local event on node id.
func (v Vector) Tick(id string) { v[id]++ }

// Merge takes the element-wise maximum.
func (v Vector) Merge(o Vector) {
	for k, n := range o {
		if n > v[k] {
			v[k] = n
		}
	}
}

// Compare says whether v happened before, after, or concurrently with o.
func (v Vector) Compare(o Vector) Ordering {
	less, more := false, false
	for _, k := range keys(v, o) {
		switch {
		case v[k] < o[k]:
			less = true
		case v[k] > o[k]:
			more = true
		}
	}
	switch {
	case less && more:
		return Concurrent
	case less:
		return Before
	case more:
		return After
	}
	return Equal
}

func (v Vector) String() string {
	var parts []string
	for _, k := range keys(v, nil) {
		parts = append(parts, fmt.Sprintf("%s:%d", k, v[k]))
	}
	return "{" + strings.Join(parts, " ") + "}"
}

func keys(a, b Vector) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Timestamp is a hybrid logical clock time.
type Timestamp struct {
	Wall    int64  `json:"wall"`    // nanoseconds since the epoch
	Logical uint32 `json:"logical"` // breaks ties within one Wall value
}

// Less orders timestamps.
func (t Timestamp) Less(o Timestamp) bool {
	return t.Wall < o.Wall || (t.Wall == o.Wall && t.Logical < o.Logical)
}

func (t Timestamp) String() string {
	return fmt.Sprintf("%s+%d", time.Unix(0, t.Wall).UTC().Format("15:04:05.000"), t.Logical)
}

// HLC is a hybrid logical clock.
type HLC struct{ last Timestamp }

// Now returns a timestamp for a local event, given the physical wall
// clock. It never goes backwards, even if the wall clock does.
func (h *HLC) Now(phys time.Time) Timestamp {
	p := phys.UnixNano()
	if p > h.last.Wall {
		h.last = Timestamp{Wall: p}
	} else {
		h.last.Logical++
	}
	return h.last
}

// Update records receiving a timestamp and returns one later than both it
// and every earlier local timestamp.
func (h *HLC) Update(phys time.Time, remote Timestamp) Timestamp {
	p := phys.UnixNano()
	switch {
	case p > h.last.Wall && p > remote.Wall:
		h.last = Timestamp{Wall: p}
	case remote.Wall > h.last.Wall:
		h.last = Timestamp{Wall: remote.Wall, Logical: remote.Logical + 1}
	case h.last.Wall > remote.Wall:
		h.last.Logical++
	default: // equal walls
		h.last.Logical = max(h.last.Logical, remote.Logical) + 1
	}
	return h.last
}

// Lease is a time-limited right granted by someone else, seen from the
// holder.
//
// The holder starts counting when it asked (before the grantor started
// its own count), on its monotonic clock (which never jumps), and gives up
// MaxDrift of the duration in case its clock runs slow compared with the
// grantor's. The grantor waits the full duration on its own clock before
// granting again. As long as the two clocks differ in speed by less than
// MaxDrift, the holder stops before the grantor moves on.
type Lease struct {
	Requested time.Duration // holder's monotonic time when it asked
	Duration  time.Duration
	MaxDrift  float64 // e.g. 0.01 for clocks within 1% of each other
}

// Expiry is the holder's monotonic time at which it must stop.
func (l Lease) Expiry() time.Duration {
	return l.Requested + time.Duration(float64(l.Duration)*(1-l.MaxDrift))
}

// Valid reports whether the lease still holds at monotonic time now.
func (l Lease) Valid(now time.Duration) bool { return now < l.Expiry() }
