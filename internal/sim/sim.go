// Package sim is a deterministic simulator for the whole system (step 9).
//
// All nodes run in one goroutine on simulated time. The network delays,
// drops, duplicates and reorders messages and can be partitioned; nodes
// can crash and restart, run slow, and have clocks that drift or jump.
// Every random choice comes from one seed, so a run that finds a bug can be
// replayed exactly with the same seed.
package sim

import (
	"container/heap"
	"fmt"
	"io"
	"math/rand"
	"sort"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// Config sets up a simulation.
type Config struct {
	Seed int64
	// Tick is how often (by its own clock) each node's Tick runs.
	Tick time.Duration
	// MinLatency..MaxLatency is the one-way message delay.
	MinLatency, MaxLatency time.Duration
	// DropRate and DupRate are the chances that a message is lost or
	// delivered twice.
	DropRate, DupRate float64
	// Start is the true wall time at the start.
	Start time.Time
	// Log receives node logs (nil = discard).
	Log io.Writer
}

// Stats counts what happened on the network.
type Stats struct {
	Sent, Delivered, Dropped, Duplicated int
}

// Sim is one simulation.
type Sim struct {
	cfg     Config
	rng     *rand.Rand
	now     time.Duration
	seq     uint64
	q       eventQueue
	nodes   map[string]*Node
	ids     []string
	blocked map[[2]string]bool
	Stats   Stats

	// OnDeliver, if set, sees every delivered message (tracing).
	OnDeliver func(t time.Duration, m msg.Message)
}

// New returns a simulation with defaults filled in.
func New(cfg Config) *Sim {
	if cfg.Tick == 0 {
		cfg.Tick = 10 * time.Millisecond
	}
	if cfg.MaxLatency == 0 {
		cfg.MinLatency, cfg.MaxLatency = time.Millisecond, 5*time.Millisecond
	}
	if cfg.Start.IsZero() {
		cfg.Start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return &Sim{cfg: cfg, rng: rand.New(rand.NewSource(cfg.Seed)), nodes: map[string]*Node{}, blocked: map[[2]string]bool{}}
}

// Now is the true simulated time since the start.
func (s *Sim) Now() time.Duration { return s.now }

// Rand is the simulation's random source (for workloads).
func (s *Sim) Rand() *rand.Rand { return s.rng }

// Node is a simulated machine.
type Node struct {
	s     *Sim
	id    string
	make  func() actor.Actor
	actor actor.Actor
	up    bool
	epoch int
	rng   *rand.Rand

	rate       float64       // clock speed: 1 = exact, 1.01 = 1% fast
	boot       time.Duration // true time of the last start
	monoBase   time.Duration // the monotonic clock at monoSince
	monoSince  time.Duration
	wallBase   time.Duration // the wall clock (minus Start) at wallSince
	wallSince  time.Duration
	wallOffset time.Duration // wall clock error

	cost      func(m msg.Message) time.Duration // processing time per message
	busyUntil time.Duration
	Queued    int // messages waiting to be processed
}

// Actor returns the node's current actor (to inspect its state in tests).
func (n *Node) Actor() actor.Actor { return n.actor }

// Up reports whether the node is running.
func (n *Node) Up() bool { return n.up }

// Add starts a node running the actor make returns. make is called again
// whenever the node restarts: whatever the actor must keep across a crash
// (its disk) must live outside it.
func (s *Sim) Add(id string, make func() actor.Actor) *Node {
	n := &Node{s: s, id: id, make: make, rate: 1, rng: rand.New(rand.NewSource(s.rng.Int63()))}
	s.nodes[id] = n
	s.ids = append(s.ids, id)
	sort.Strings(s.ids)
	n.start()
	return n
}

// Node returns a node by name.
func (s *Sim) Node(id string) *Node { return s.nodes[id] }

func (n *Node) start() {
	n.epoch++
	n.up = true
	n.boot = n.s.now
	n.monoBase, n.monoSince = 0, n.s.now
	n.busyUntil = n.s.now
	n.Queued = 0
	n.actor = n.make()
	ep := n.epoch
	// Nodes do not tick in lockstep.
	first := time.Duration(n.rng.Int63n(int64(n.s.cfg.Tick))) + 1
	n.s.after(first, func() { n.tick(ep) })
}

func (n *Node) tickEvery() time.Duration {
	return time.Duration(float64(n.s.cfg.Tick) / n.rate)
}

func (n *Node) tick(ep int) {
	if !n.up || n.epoch != ep {
		return
	}
	n.actor.Tick(env{n})
	n.s.after(n.tickEvery(), func() { n.tick(ep) })
}

// Crash stops a node: it loses everything not kept outside its actor, and
// messages to it are lost until Restart.
func (s *Sim) Crash(id string) {
	n := s.nodes[id]
	n.up = false
	n.epoch++
	n.actor = nil
}

// Restart starts a crashed node again.
func (s *Sim) Restart(id string) {
	if n := s.nodes[id]; !n.up {
		n.start()
	}
}

// SetClockRate makes a node's clock run fast (rate > 1) or slow (< 1)
// from now on. The clocks do not jump.
func (s *Sim) SetClockRate(id string, rate float64) {
	n := s.nodes[id]
	n.monoBase, n.monoSince = env{n}.Now(), s.now
	n.wallBase += time.Duration(float64(s.now-n.wallSince) * n.rate)
	n.wallSince = s.now
	n.rate = rate
}

// JumpWall moves a node's wall clock, as an NTP correction would.
func (s *Sim) JumpWall(id string, d time.Duration) { s.nodes[id].wallOffset += d }

// SetWallOffset sets how far a node's wall clock is off.
func (s *Sim) SetWallOffset(id string, d time.Duration) { s.nodes[id].wallOffset = d }

// SetCost gives a node a processing time per message: messages then queue
// while it is busy (step 8). nil = instant.
func (s *Sim) SetCost(id string, cost func(m msg.Message) time.Duration) { s.nodes[id].cost = cost }

// Partition splits the nodes into groups that cannot reach each other.
// Nodes not listed stay connected to everyone.
func (s *Sim) Partition(groups ...[]string) {
	side := map[string]int{}
	for i, g := range groups {
		for _, id := range g {
			side[id] = i + 1
		}
	}
	for _, a := range s.ids {
		for _, b := range s.ids {
			if side[a] != 0 && side[b] != 0 && side[a] != side[b] {
				s.blocked[[2]string{a, b}] = true
			}
		}
	}
}

// Cut blocks messages from a to b (one way).
func (s *Sim) Cut(a, b string) { s.blocked[[2]string{a, b}] = true }

// Isolate cuts a node off from all others, both ways.
func (s *Sim) Isolate(id string) {
	for _, o := range s.ids {
		if o != id {
			s.blocked[[2]string{id, o}] = true
			s.blocked[[2]string{o, id}] = true
		}
	}
}

// Heal restores all links.
func (s *Sim) Heal() { s.blocked = map[[2]string]bool{} }

// SetNetwork changes the latency and loss of the network.
func (s *Sim) SetNetwork(minLat, maxLat time.Duration, drop, dup float64) {
	s.cfg.MinLatency, s.cfg.MaxLatency, s.cfg.DropRate, s.cfg.DupRate = minLat, maxLat, drop, dup
}

// At runs fn at true time t.
func (s *Sim) At(t time.Duration, fn func()) {
	if t < s.now {
		t = s.now
	}
	s.push(t, fn)
}

// After runs fn d from now.
func (s *Sim) After(d time.Duration, fn func()) { s.after(d, fn) }

func (s *Sim) after(d time.Duration, fn func()) { s.push(s.now+d, fn) }

func (s *Sim) push(t time.Duration, fn func()) {
	s.seq++
	heap.Push(&s.q, event{t: t, seq: s.seq, fn: fn})
}

// RunFor runs the simulation for d of true time.
func (s *Sim) RunFor(d time.Duration) { s.RunUntil(s.now+d, nil) }

// RunUntil runs until true time end, or until done returns true (checked
// after every event). It reports whether done became true.
func (s *Sim) RunUntil(end time.Duration, done func() bool) bool {
	for s.q.Len() > 0 {
		if s.q[0].t > end {
			break
		}
		ev := heap.Pop(&s.q).(event)
		s.now = ev.t
		ev.fn()
		if done != nil && done() {
			return true
		}
	}
	if s.now < end {
		s.now = end
	}
	return done != nil && done()
}

func (s *Sim) send(from *Node, m msg.Message) {
	m.From = from.id
	s.Stats.Sent++
	depart := s.now
	if from.busyUntil > depart {
		depart = from.busyUntil
	}
	if s.blocked[[2]string{m.From, m.To}] || s.rng.Float64() < s.cfg.DropRate {
		s.Stats.Dropped++
		return
	}
	copies := 1
	if s.rng.Float64() < s.cfg.DupRate {
		copies = 2
		s.Stats.Duplicated++
	}
	for i := 0; i < copies; i++ {
		lat := s.cfg.MinLatency
		if span := s.cfg.MaxLatency - s.cfg.MinLatency; span > 0 {
			lat += time.Duration(s.rng.Int63n(int64(span)))
		}
		s.push(depart+lat, func() { s.arrive(m) })
	}
}

func (s *Sim) arrive(m msg.Message) {
	n := s.nodes[m.To]
	if n == nil || !n.up || s.blocked[[2]string{m.From, m.To}] {
		s.Stats.Dropped++
		return
	}
	if n.cost == nil {
		s.deliver(n, m)
		return
	}
	// The node handles one message at a time: wait for it to be free.
	ep := n.epoch
	start := s.now
	if n.busyUntil > start {
		start = n.busyUntil
	}
	n.busyUntil = start + n.cost(m)
	n.Queued++
	s.push(start, func() {
		if !n.up || n.epoch != ep {
			return
		}
		n.Queued--
		s.deliver(n, m)
	})
}

func (s *Sim) deliver(n *Node, m msg.Message) {
	s.Stats.Delivered++
	if s.OnDeliver != nil {
		s.OnDeliver(s.now, m)
	}
	n.actor.Receive(env{n}, m)
}

// env is a node's view of the world.
type env struct{ n *Node }

func (e env) ID() string { return e.n.id }

func (e env) Now() time.Duration {
	return e.n.monoBase + time.Duration(float64(e.n.s.now-e.n.monoSince)*e.n.rate)
}

func (e env) Wall() time.Time {
	return e.n.s.cfg.Start.Add(e.n.wallBase + time.Duration(float64(e.n.s.now-e.n.wallSince)*e.n.rate) + e.n.wallOffset)
}

func (e env) Send(m msg.Message) { e.n.s.send(e.n, m) }

func (e env) Rand() *rand.Rand { return e.n.rng }

func (e env) Logf(format string, args ...any) {
	if w := e.n.s.cfg.Log; w != nil {
		fmt.Fprintf(w, "[%9.3fs %-4s] %s\n", e.n.s.now.Seconds(), e.n.id, fmt.Sprintf(format, args...))
	}
}

// EnvOf returns a node's Env, to call into its actor from a scenario.
func (s *Sim) EnvOf(id string) actor.Env { return env{s.nodes[id]} }

type event struct {
	t   time.Duration
	seq uint64
	fn  func()
}

type eventQueue []event

func (q eventQueue) Len() int { return len(q) }
func (q eventQueue) Less(i, j int) bool {
	if q[i].t != q[j].t {
		return q[i].t < q[j].t
	}
	return q[i].seq < q[j].seq
}
func (q eventQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *eventQueue) Push(x any)   { *q = append(*q, x.(event)) }
func (q *eventQueue) Pop() any {
	old := *q
	ev := old[len(old)-1]
	*q = old[:len(old)-1]
	return ev
}
