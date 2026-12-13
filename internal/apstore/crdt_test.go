package apstore

import (
	"math/rand"
	"testing"
)

// Replicas that receive the same updates through merges in any order end
// in the same state.
func TestCounterConverges(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	nodes := []string{"a", "b", "c"}
	cs := map[string]*PNCounter{}
	for _, n := range nodes {
		cs[n] = NewPNCounter()
	}
	var want int64
	for i := 0; i < 1000; i++ {
		n := nodes[rng.Intn(3)]
		d := int64(rng.Intn(21) - 10)
		cs[n].Add(n, d)
		want += d
		if rng.Intn(3) == 0 {
			a, b := nodes[rng.Intn(3)], nodes[rng.Intn(3)]
			cs[a].Merge(cs[b])
			cs[a].Merge(cs[b]) // idempotent
		}
	}
	for _, a := range nodes {
		for _, b := range nodes {
			cs[a].Merge(cs[b])
		}
	}
	for _, n := range nodes {
		if cs[n].Value() != want {
			t.Fatalf("%s: %d, want %d", n, cs[n].Value(), want)
		}
	}
}

func TestMVRegister(t *testing.T) {
	var a, b MVRegister
	a.Set("a", "x")
	b.Merge(&a)
	b.Set("b", "y") // saw x: replaces it
	a.Merge(&b)
	if v := a.Values(); len(v) != 1 || v[0] != "y" {
		t.Fatalf("ordered writes: %v", v)
	}
	a.Set("a", "p") // concurrent with q
	b.Set("b", "q")
	a.Merge(&b)
	b.Merge(&a)
	if v := a.Values(); len(v) != 2 || v[0] != "p" || v[1] != "q" {
		t.Fatalf("concurrent writes: %v", v)
	}
	if v := b.Values(); len(v) != 2 {
		t.Fatalf("b: %v", v)
	}
	a.Set("a", "r") // resolves the conflict
	b.Merge(&a)
	if v := b.Values(); len(v) != 1 || v[0] != "r" {
		t.Fatalf("resolved: %v", v)
	}
}
