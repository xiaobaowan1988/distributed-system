package scenario

import (
	"fmt"
	"sort"
	"strings"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/raft"
	"github.com/xiaobaowan1988/distributed-system/internal/server"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

// cluster is a set of server nodes hosting raft groups.
type cluster struct {
	s      *sim.Sim
	ids    []string
	groups map[int][]string
	srv    map[string]*server.Server
	stores map[string]map[int]*raft.MemoryStorage
}

// newCluster starts one server per node named in groups. tweak may change
// each node's config.
func newCluster(s *sim.Sim, groups map[int][]string, m *msg.ShardMap, tweak func(*server.Config)) *cluster {
	c := &cluster{s: s, groups: groups, srv: map[string]*server.Server{}, stores: map[string]map[int]*raft.MemoryStorage{}}
	seen := map[string]bool{}
	var gs []int
	for g := range groups {
		gs = append(gs, g)
	}
	sort.Ints(gs)
	for _, g := range gs {
		for _, id := range groups[g] {
			if !seen[id] {
				seen[id] = true
				c.ids = append(c.ids, id)
			}
		}
	}
	for _, id := range c.ids {
		c.addNode(id, m, tweak)
	}
	return c
}

func (c *cluster) addNode(id string, m *msg.ShardMap, tweak func(*server.Config)) {
	mine := map[int][]string{}
	c.stores[id] = map[int]*raft.MemoryStorage{}
	for g, ms := range c.groups {
		for _, x := range ms {
			if x == id {
				mine[g] = ms
				c.stores[id][g] = raft.NewMemoryStorage()
			}
		}
	}
	c.s.Add(id, func() actor.Actor {
		cfg := server.Config{ID: id, Groups: mine, Map: m, Stores: c.stores[id]}
		if tweak != nil {
			tweak(&cfg)
		}
		srv := server.New(cfg)
		c.srv[id] = srv
		return srv
	})
}

// leader returns the node leading group g with the highest term, or "".
func (c *cluster) leader(g int) string {
	best, term := "", uint64(0)
	for _, id := range c.groups[g] {
		if !c.s.Node(id).Up() {
			continue
		}
		if r, _ := c.srv[id].Group(g); r != nil && r.IsLeader() && r.Term() >= term {
			best, term = id, r.Term()
		}
	}
	return best
}

// snapshot describes a replica's ledger.
func snapshot(f *server.FSM) string {
	var b strings.Builder
	for _, a := range f.Ledger.Accounts() {
		bal, _ := f.Ledger.Balance(a)
		fmt.Fprintf(&b, "%s=%d ", a, bal)
	}
	return b.String()
}

// converged reports whether every replica of group g applied the same
// entries and holds the same ledger.
func (c *cluster) converged(g int) bool {
	first, applied := "", uint64(0)
	for i, id := range c.groups[g] {
		_, f := c.srv[id].Group(g)
		if f == nil {
			return false
		}
		if i == 0 {
			first, applied = snapshot(f), f.Applied
			continue
		}
		if snapshot(f) != first || f.Applied != applied {
			return false
		}
	}
	return true
}
