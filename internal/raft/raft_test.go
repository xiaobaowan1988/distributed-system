package raft

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// cluster is a tiny network for unit tests: messages are delivered in a
// random order, some dropped, some nodes cut off.
type cluster struct {
	t       *testing.T
	nodes   map[string]*Raft
	stores  map[string]*MemoryStorage
	applied map[string][]string
	queue   []msg.Message
	cut     map[string]bool
	down    map[string]bool
	rng     *rand.Rand
	now     time.Duration
	drop    float64
	ids     []string
}

func newCluster(t *testing.T, seed int64, ids ...string) *cluster {
	c := &cluster{t: t, nodes: map[string]*Raft{}, stores: map[string]*MemoryStorage{},
		applied: map[string][]string{}, cut: map[string]bool{}, down: map[string]bool{},
		rng: rand.New(rand.NewSource(seed)), ids: ids}
	for _, id := range ids {
		c.stores[id] = NewMemoryStorage()
		c.start(id)
	}
	return c
}

func (c *cluster) start(id string) {
	c.nodes[id] = New(Config{ID: id, Peers: c.ids, Storage: c.stores[id], ElectionTicks: 10,
		Now: func() time.Duration { return c.now }})
	c.applied[id] = nil
}

func (c *cluster) collect() {
	for _, id := range c.ids {
		if c.down[id] {
			continue
		}
		n := c.nodes[id]
		for _, m := range n.Messages() {
			m.From = id
			c.queue = append(c.queue, m)
		}
		for _, e := range n.Committed() {
			if e.Type == msg.EntryCommand {
				c.applied[id] = append(c.applied[id], string(e.Data))
			}
		}
	}
}

func (c *cluster) step() {
	c.collect()
	q := c.queue
	c.queue = nil
	c.rng.Shuffle(len(q), func(i, j int) { q[i], q[j] = q[j], q[i] })
	for _, m := range q {
		if c.down[m.To] || c.down[m.From] || c.cut[m.To] != c.cut[m.From] || c.rng.Float64() < c.drop {
			continue
		}
		c.nodes[m.To].Step(m)
	}
	for _, id := range c.ids {
		if !c.down[id] {
			c.nodes[id].Tick()
		}
	}
	c.now += 10 * time.Millisecond
	c.collect()
}

func (c *cluster) run(n int) {
	for i := 0; i < n; i++ {
		c.step()
	}
}

func (c *cluster) leader() *Raft {
	var l *Raft
	for _, id := range c.ids {
		if !c.down[id] && c.nodes[id].IsLeader() {
			if l == nil || c.nodes[id].Term() > l.Term() {
				l = c.nodes[id]
			}
		}
	}
	return l
}

func (c *cluster) checkPrefix() {
	// Every pair of nodes applied the same commands in the same order (one
	// is a prefix of the other).
	for _, a := range c.ids {
		for _, b := range c.ids {
			x, y := c.applied[a], c.applied[b]
			for i := 0; i < len(x) && i < len(y); i++ {
				if x[i] != y[i] {
					c.t.Fatalf("%s and %s differ at %d: %q vs %q", a, b, i, x[i], y[i])
				}
			}
		}
	}
}

func TestElectAndReplicate(t *testing.T) {
	c := newCluster(t, 1, "a", "b", "c")
	c.run(50)
	l := c.leader()
	if l == nil {
		t.Fatal("no leader")
	}
	for i := 0; i < 10; i++ {
		l.Propose([]byte(fmt.Sprint(i)))
	}
	c.run(10)
	for _, id := range c.ids {
		if len(c.applied[id]) != 10 {
			t.Fatalf("%s applied %d", id, len(c.applied[id]))
		}
	}
	c.checkPrefix()
}

func TestMinorityCannotCommit(t *testing.T) {
	c := newCluster(t, 2, "a", "b", "c", "d", "e")
	c.run(50)
	l := c.leader()
	c.cut[l.ID()] = true // the leader alone on one side
	idx, _, _ := l.Propose([]byte("lost"))
	c.run(100)
	if l.Commit() >= idx {
		t.Fatal("a leader cut off from the majority committed an entry")
	}
	if l.IsLeader() {
		t.Fatal("a leader cut off from the majority did not step down")
	}
	nl := c.leader()
	if nl == nil || nl == l {
		t.Fatal("the majority did not elect a new leader")
	}
	nl.Propose([]byte("kept"))
	c.run(20)
	delete(c.cut, l.ID())
	c.run(50)
	for _, id := range c.ids {
		got := c.applied[id]
		if len(got) != 1 || got[0] != "kept" {
			t.Fatalf("%s applied %v", id, got)
		}
	}
}

func TestChaos(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		c := newCluster(t, seed, "a", "b", "c", "d", "e")
		c.drop = 0.1
		n := 0
		for round := 0; round < 400; round++ {
			if l := c.leader(); l != nil && round%3 == 0 {
				l.Propose([]byte(fmt.Sprint(n)))
				n++
			}
			if round%40 == 0 {
				// Crash or cut a random node, bring back the others.
				for _, id := range c.ids {
					if c.down[id] {
						c.down[id] = false
						c.start(id) // restart from storage
					}
					delete(c.cut, id)
				}
				id := c.ids[c.rng.Intn(len(c.ids))]
				if c.rng.Intn(2) == 0 {
					c.down[id] = true
				} else {
					c.cut[id] = true
				}
			}
			c.step()
			c.checkPrefix()
		}
		for _, id := range c.ids {
			if c.down[id] {
				c.down[id] = false
				c.start(id)
			}
			delete(c.cut, id)
		}
		c.drop = 0
		c.run(100)
		c.checkPrefix()
		first := c.applied[c.ids[0]]
		for _, id := range c.ids {
			if len(c.applied[id]) != len(first) {
				t.Fatalf("seed %d: %s applied %d, %s applied %d", seed, id, len(c.applied[id]), c.ids[0], len(first))
			}
		}
		if len(first) == 0 {
			t.Fatalf("seed %d: nothing committed", seed)
		}
	}
}

func TestReadIndex(t *testing.T) {
	c := newCluster(t, 3, "a", "b", "c")
	c.run(50)
	l := c.leader()
	l.ReadIndex(1, false)
	if len(l.Reads()) != 0 {
		t.Fatal("a ReadIndex read was answered before the majority confirmed")
	}
	c.run(3)
	// The read is confirmed after one round trip; Reads() was drained by
	// nobody in run, so it is still there.
	rs := l.Reads()
	if len(rs) != 1 || rs[0].ID != 1 {
		t.Fatalf("reads %v", rs)
	}
	// A leader cut off cannot confirm.
	c.cut[l.ID()] = true
	l.ReadIndex(2, false)
	c.run(5)
	if rs := l.Reads(); len(rs) != 0 {
		t.Fatal("a cut-off leader confirmed a read")
	}
}

func TestLease(t *testing.T) {
	c := newCluster(t, 4, "a", "b", "c")
	c.run(50)
	l := c.leader()
	if !l.LeaseValid() {
		t.Fatal("no lease after heartbeats")
	}
	l.ReadIndex(1, true)
	if rs := l.Reads(); len(rs) != 1 {
		t.Fatal("a lease read was not served at once")
	}
	c.cut[l.ID()] = true
	c.run(10) // 100ms, the lease is at most 100ms
	if l.LeaseValid() {
		t.Fatal("the lease outlived the election timeout")
	}
}

func TestMembership(t *testing.T) {
	c := newCluster(t, 5, "a", "b", "c")
	c.run(50)
	l := c.leader()
	l.Propose([]byte("x"))
	c.run(5)
	// Add d.
	c.ids = append(c.ids, "d")
	c.stores["d"] = NewMemoryStorage()
	c.nodes["d"] = New(Config{ID: "d", Peers: []string{"a", "b", "c"}, Storage: c.stores["d"], ElectionTicks: 10,
		Now: func() time.Duration { return c.now }})
	if _, err := l.ProposeConfig(ConfigChange{Add: "d"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ProposeConfig(ConfigChange{Add: "e"}); err == nil {
		t.Fatal("two changes in flight")
	}
	c.run(10)
	if len(c.applied["d"]) != 1 || len(c.nodes["d"].Voters()) != 4 {
		t.Fatalf("d applied %v, voters %v", c.applied["d"], c.nodes["d"].Voters())
	}
	// Remove the leader.
	if _, err := l.ProposeConfig(ConfigChange{Remove: l.ID()}); err != nil {
		t.Fatal(err)
	}
	c.run(60)
	nl := c.leader()
	if nl == nil || nl.ID() == l.ID() {
		t.Fatal("no new leader after removing the old one")
	}
	nl.Propose([]byte("y"))
	c.run(10)
	for _, id := range nl.Voters() {
		if got := c.applied[id]; len(got) != 2 {
			t.Fatalf("%s applied %v", id, got)
		}
	}
}
