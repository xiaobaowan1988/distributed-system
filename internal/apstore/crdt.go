// Package apstore is step 6: the other side of CAP.
//
// When the network splits, a system must either refuse requests on one
// side (CP: the raft account service of step 5) or accept them on both
// sides and reconcile afterwards (AP: this store). Reconciling only works
// for data whose concurrent updates can be merged without asking anyone:
// CRDTs (conflict-free replicated data types). Their merge is commutative,
// associative and idempotent, so replicas that saw the same updates, in
// any order and any number of times, end in the same state.
package apstore

import (
	"sort"

	"github.com/xiaobaowan1988/distributed-system/internal/clock"
)

// PNCounter is a counter that can go up and down. Each replica counts its
// own increments and decrements; the value is the sum over replicas, and
// merging takes the per-replica maximum. No increment is ever lost.
type PNCounter struct {
	P map[string]int64 `json:"p"`
	N map[string]int64 `json:"n"`
}

// NewPNCounter returns a zero counter.
func NewPNCounter() *PNCounter { return &PNCounter{P: map[string]int64{}, N: map[string]int64{}} }

// Add adds d (which may be negative) on replica node.
func (c *PNCounter) Add(node string, d int64) {
	if d >= 0 {
		c.P[node] += d
	} else {
		c.N[node] -= d
	}
}

// Value is the counter's value.
func (c *PNCounter) Value() int64 {
	var v int64
	for _, x := range c.P {
		v += x
	}
	for _, x := range c.N {
		v -= x
	}
	return v
}

// Merge merges another replica's counter into c.
func (c *PNCounter) Merge(o *PNCounter) {
	for k, x := range o.P {
		c.P[k] = max(c.P[k], x)
	}
	for k, x := range o.N {
		c.N[k] = max(c.N[k], x)
	}
}

// Sibling is one value of a multi-value register with the version vector
// of the write that produced it.
type Sibling struct {
	Value   string       `json:"value"`
	Version clock.Vector `json:"version"`
}

// MVRegister keeps every value written concurrently (step 4's vector
// clocks tell concurrent from ordered writes). A write that saw the
// current values replaces them; writes that did not see each other are
// both kept, and the application resolves the conflict (as a shopping
// cart would by taking the union).
type MVRegister struct {
	Siblings []Sibling `json:"siblings"`
}

// Set writes value on replica node, replacing every value it has seen.
func (r *MVRegister) Set(node, value string) {
	v := clock.Vector{}
	for _, s := range r.Siblings {
		v.Merge(s.Version)
	}
	v.Tick(node)
	r.Siblings = []Sibling{{Value: value, Version: v}}
}

// Values returns the current values, sorted.
func (r *MVRegister) Values() []string {
	var out []string
	for _, s := range r.Siblings {
		out = append(out, s.Value)
	}
	sort.Strings(out)
	return out
}

// Merge keeps the siblings of both sides that no other sibling supersedes.
func (r *MVRegister) Merge(o *MVRegister) {
	all := append(append([]Sibling(nil), r.Siblings...), o.Siblings...)
	var keep []Sibling
	for i, s := range all {
		dominated := false
		for j, t := range all {
			if i == j {
				continue
			}
			switch s.Version.Compare(t.Version) {
			case clock.Before:
				dominated = true
			case clock.Equal:
				dominated = j < i // keep one copy of duplicates
			}
			if dominated {
				break
			}
		}
		if !dominated {
			keep = append(keep, s)
		}
	}
	sort.Slice(keep, func(i, j int) bool { return keep[i].Value < keep[j].Value })
	r.Siblings = keep
}

// LWWRegister keeps the value with the highest timestamp (hybrid logical
// clock, ties broken by node). Concurrent writes are resolved silently:
// one of them is lost.
type LWWRegister struct {
	Value string          `json:"value"`
	TS    clock.Timestamp `json:"ts"`
	Node  string          `json:"node"`
}

func (r *LWWRegister) newer(ts clock.Timestamp, node string) bool {
	return r.TS.Less(ts) || (r.TS == ts && r.Node < node)
}

// Set writes value with timestamp ts on node.
func (r *LWWRegister) Set(value string, ts clock.Timestamp, node string) {
	if r.newer(ts, node) {
		r.Value, r.TS, r.Node = value, ts, node
	}
}

// Merge keeps the newer write.
func (r *LWWRegister) Merge(o *LWWRegister) { r.Set(o.Value, o.TS, o.Node) }
