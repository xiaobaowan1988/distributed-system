// Package raft is step 5: getting every replica to agree on one order.
//
// Replicas that apply the same commands in the same order end in the same
// state, so the problem is agreeing on a log. Raft solves it with the tools
// of steps 2 and 3:
//
//   - One leader orders the commands (it is elected by a majority, step 3).
//   - Terms number the leaders; anything from an older term is refused.
//   - An entry is committed once a majority stores it (step 2); only
//     entries of the leader's own term are committed by counting, earlier
//     ones follow them.
//   - A replica votes only for a candidate whose log is at least as up to
//     date as its own, so a new leader always has every committed entry
//     (two majorities always share a member).
//
// Reads are linearizable through ReadIndex (the leader confirms with a
// majority that it is still leader) or, faster, a lease (step 4): after a
// majority answered a heartbeat sent at time t, no other leader can be
// elected before t + election timeout, as long as clocks drift less than
// MaxDrift.
//
// Membership changes one server at a time (step 10): any majority of the
// old configuration and any majority of the new one share a member.
//
// Raft is a pure state machine: Step and Tick change it, the caller then
// sends Messages() and applies Committed(). Storage keeps what must survive
// a crash.
package raft

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// State is a node's role.
type State int

const (
	Follower State = iota
	Candidate
	Leader
)

func (s State) String() string { return [...]string{"follower", "candidate", "leader"}[s] }

// Config configures a raft node.
type Config struct {
	ID    string
	Group int
	// Peers is the initial configuration: the voters when the log is
	// empty. A node added later gets the same list (it is not in it).
	Peers []string
	// ElectionTicks is the minimum election timeout; each node waits a
	// random time in [ElectionTicks, 2*ElectionTicks). Default 10.
	ElectionTicks int
	// HeartbeatTicks is how often the leader sends heartbeats. Default 1.
	HeartbeatTicks int
	// Tick is how long a tick is, for leases.
	Tick time.Duration
	// MaxDrift is how much faster or slower clocks may run than each other
	// (0.05 = 5%). Leases are shortened by it.
	MaxDrift float64
	Storage  Storage
	// Now is the node's monotonic clock.
	Now func() time.Duration
	// Logf logs (may be nil).
	Logf func(format string, args ...any)
}

// ConfigChange is the data of an EntryConfig entry.
type ConfigChange struct {
	Add    string `json:"add,omitempty"`
	Remove string `json:"remove,omitempty"`
}

// ReadState says a read with this ID may be served once the state machine
// has applied Index.
type ReadState struct {
	ID    uint64
	Index uint64
}

// Raft is one node of a raft group.
type Raft struct {
	cfg Config
	st  Storage

	term   uint64
	vote   string
	state  State
	leader string

	commit  uint64
	applied uint64
	voters  map[string]bool

	electionElapsed  int
	randomTimeout    int
	heartbeatElapsed int
	votes            map[string]bool

	// leader
	next, match map[string]uint64
	active      map[string]bool // heard from since the last quorum check
	round       uint64
	roundSent   map[uint64]time.Duration
	acked       map[string]uint64 // highest round each peer answered
	leaseUntil  time.Duration
	reads       []pendingRead

	msgs       []msg.Message
	readyReads []ReadState
}

type pendingRead struct {
	id    uint64
	index uint64
	round uint64
	lease bool
}

// New starts a node from what its storage holds.
func New(cfg Config) *Raft {
	if cfg.ElectionTicks == 0 {
		cfg.ElectionTicks = 10
	}
	if cfg.HeartbeatTicks == 0 {
		cfg.HeartbeatTicks = 1
	}
	if cfg.Tick == 0 {
		cfg.Tick = 10 * time.Millisecond
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Duration { return 0 }
	}
	r := &Raft{cfg: cfg, st: cfg.Storage}
	r.term, r.vote = r.st.HardState()
	r.recomputeVoters()
	r.resetElection()
	return r
}

func (r *Raft) logf(format string, args ...any) {
	if r.cfg.Logf != nil {
		r.cfg.Logf("[g%d %s t%d] %s", r.cfg.Group, r.state, r.term, fmt.Sprintf(format, args...))
	}
}

// ---- status ----

func (r *Raft) ID() string               { return r.cfg.ID }
func (r *Raft) State() State             { return r.state }
func (r *Raft) Term() uint64             { return r.term }
func (r *Raft) Leader() string           { return r.leader }
func (r *Raft) IsLeader() bool           { return r.state == Leader }
func (r *Raft) Commit() uint64           { return r.commit }
func (r *Raft) LastIndex() uint64        { return r.st.LastIndex() }
func (r *Raft) Applied() uint64          { return r.applied }
func (r *Raft) Entry(i uint64) msg.Entry { return r.st.Entry(i) }

// Voters returns the current configuration, sorted.
func (r *Raft) Voters() []string {
	out := make([]string, 0, len(r.voters))
	for v := range r.voters {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// LeaseValid reports whether the leader's lease holds now.
func (r *Raft) LeaseValid() bool {
	return r.state == Leader && r.cfg.Now() < r.leaseUntil
}

// ---- log helpers ----

func (r *Raft) lastTerm() uint64 { return r.termAt(r.st.LastIndex()) }

func (r *Raft) termAt(i uint64) uint64 {
	if i == 0 || i > r.st.LastIndex() {
		return 0
	}
	return r.st.Entry(i).Term
}

func (r *Raft) majority() int { return len(r.voters)/2 + 1 }

// recomputeVoters derives the configuration from the initial peers and
// every config entry in the log (a change takes effect when appended).
func (r *Raft) recomputeVoters() {
	r.voters = map[string]bool{}
	for _, p := range r.cfg.Peers {
		r.voters[p] = true
	}
	for i := uint64(1); i <= r.st.LastIndex(); i++ {
		if e := r.st.Entry(i); e.Type == msg.EntryConfig {
			r.applyConfig(e)
		}
	}
}

func (r *Raft) applyConfig(e msg.Entry) {
	var c ConfigChange
	json.Unmarshal(e.Data, &c)
	if c.Add != "" {
		r.voters[c.Add] = true
	}
	if c.Remove != "" {
		delete(r.voters, c.Remove)
	}
}

func (r *Raft) pendingConfig() bool {
	for i := r.commit + 1; i <= r.st.LastIndex(); i++ {
		if r.st.Entry(i).Type == msg.EntryConfig {
			return true
		}
	}
	return false
}

// ---- outputs ----

// Messages returns and clears the messages to send.
func (r *Raft) Messages() []msg.Message {
	out := r.msgs
	r.msgs = nil
	return out
}

// Committed returns the committed entries not handed out yet; the caller
// must apply them in order.
func (r *Raft) Committed() []msg.Entry {
	var out []msg.Entry
	for r.applied < r.commit {
		r.applied++
		out = append(out, r.st.Entry(r.applied))
	}
	return out
}

// Reads returns and clears the reads that may now be served.
func (r *Raft) Reads() []ReadState {
	out := r.readyReads
	r.readyReads = nil
	return out
}

func (r *Raft) send(to string, kind msg.Kind, p msg.Raft) {
	p.Term = r.term
	r.msgs = append(r.msgs, msg.Message{Kind: kind, To: to, Group: r.cfg.Group, Raft: &p})
}

// ---- role changes ----

func (r *Raft) resetElection() {
	r.electionElapsed = 0
	r.randomTimeout = r.cfg.ElectionTicks + randInt(r.cfg.ID, r.term, r.cfg.ElectionTicks)
}

// randInt gives each node a different timeout without a shared random
// source (deterministic, so simulations replay exactly).
func randInt(id string, term uint64, n int) int {
	h := uint64(14695981039346656037)
	for _, c := range []byte(id) {
		h = (h ^ uint64(c)) * 1099511628211
	}
	h = (h ^ term) * 1099511628211
	h ^= h >> 29
	return int(h % uint64(n))
}

func (r *Raft) setTerm(term uint64) {
	if term != r.term {
		r.term, r.vote = term, ""
		r.st.SetHardState(r.term, r.vote)
	}
}

func (r *Raft) becomeFollower(term uint64, leader string) {
	if r.state == Leader {
		r.logf("step down (term %d)", term)
	}
	r.setTerm(term)
	r.state, r.leader = Follower, leader
	r.reads, r.leaseUntil = nil, 0
	r.resetElection()
}

func (r *Raft) campaign() {
	if !r.voters[r.cfg.ID] {
		return
	}
	r.setTerm(r.term + 1)
	r.state, r.leader = Candidate, ""
	r.vote = r.cfg.ID
	r.st.SetHardState(r.term, r.vote)
	r.votes = map[string]bool{r.cfg.ID: true}
	r.resetElection()
	r.logf("campaign")
	if len(r.votes) >= r.majority() {
		r.becomeLeader()
		return
	}
	for _, p := range r.Voters() {
		if p != r.cfg.ID {
			r.send(p, msg.KVote, msg.Raft{LastIndex: r.st.LastIndex(), LastTerm: r.lastTerm()})
		}
	}
}

func (r *Raft) becomeLeader() {
	r.state, r.leader = Leader, r.cfg.ID
	r.next, r.match = map[string]uint64{}, map[string]uint64{}
	r.acked, r.roundSent = map[string]uint64{}, map[uint64]time.Duration{}
	r.active = map[string]bool{}
	r.heartbeatElapsed = 0
	r.electionElapsed = 0
	r.logf("became leader")
	// An empty entry of the new term: committing it commits everything
	// before it, and tells the leader what is committed (needed for
	// ReadIndex).
	r.appendEntry(msg.EntryNoop, nil)
	r.broadcast()
}

func (r *Raft) appendEntry(t msg.EntryType, data []byte) uint64 {
	e := msg.Entry{Term: r.term, Index: r.st.LastIndex() + 1, Type: t, Data: data}
	r.st.Append([]msg.Entry{e})
	if t == msg.EntryConfig {
		r.applyConfig(e)
	}
	r.match[r.cfg.ID] = e.Index
	r.maybeCommit()
	return e.Index
}

// ---- client API ----

// Propose appends a command if this node is the leader. It returns the
// entry's index and term.
func (r *Raft) Propose(data []byte) (index, term uint64, ok bool) {
	if r.state != Leader {
		return 0, 0, false
	}
	i := r.appendEntry(msg.EntryCommand, data)
	r.broadcast()
	return i, r.term, true
}

// ProposeConfig proposes adding or removing one server. Only one change
// may be in flight.
func (r *Raft) ProposeConfig(c ConfigChange) (uint64, error) {
	if r.state != Leader {
		return 0, msg.ErrNotLeader
	}
	if r.pendingConfig() {
		return 0, fmt.Errorf("a configuration change is already in progress")
	}
	data, _ := json.Marshal(c)
	i := r.appendEntry(msg.EntryConfig, data)
	r.broadcast()
	return i, nil
}

// ReadIndex asks to serve a linearizable read. With lease, a valid lease
// answers at once; otherwise the leader confirms with a majority first.
// The answer comes from Reads(). It fails if this node is not the leader.
func (r *Raft) ReadIndex(id uint64, lease bool) bool {
	if r.state != Leader {
		return false
	}
	if r.termAt(r.commit) != r.term {
		// Nothing of this term committed yet: the leader does not know the
		// commit index. Wait for the no-op entry.
		r.reads = append(r.reads, pendingRead{id: id, lease: lease})
		return true
	}
	r.startRead(pendingRead{id: id, lease: lease})
	return true
}

func (r *Raft) startRead(p pendingRead) {
	p.index = r.commit
	if len(r.voters) == 1 || (p.lease && r.LeaseValid()) {
		r.readyReads = append(r.readyReads, ReadState{ID: p.id, Index: p.index})
		return
	}
	p.round = r.round + 1
	r.reads = append(r.reads, p)
	r.broadcast()
}

// ---- replication ----

func (r *Raft) broadcast() {
	r.round++
	r.roundSent[r.round] = r.cfg.Now()
	for _, p := range r.Voters() {
		if p != r.cfg.ID {
			r.sendAppend(p)
		}
	}
	r.heartbeatElapsed = 0
}

func (r *Raft) sendAppend(to string) {
	next := r.next[to]
	if next == 0 {
		next = r.st.LastIndex() + 1
		r.next[to] = next
	}
	prev := next - 1
	p := msg.Raft{PrevIndex: prev, PrevTerm: r.termAt(prev), Commit: r.commit, Round: r.round}
	for i := next; i <= r.st.LastIndex() && len(p.Entries) < 64; i++ {
		p.Entries = append(p.Entries, r.st.Entry(i))
	}
	r.send(to, msg.KAppend, p)
}

// maybeCommit advances the commit index to the highest entry of this term
// stored on a majority.
func (r *Raft) maybeCommit() {
	if r.state != Leader {
		return
	}
	for n := r.st.LastIndex(); n > r.commit; n-- {
		if r.termAt(n) != r.term {
			break // older terms are committed only through a newer entry
		}
		count := 0
		for v := range r.voters {
			if r.match[v] >= n {
				count++
			}
		}
		if count >= r.majority() {
			r.commit = n
			r.afterCommit()
			return
		}
	}
}

func (r *Raft) afterCommit() {
	// Reads waiting for the first commit of this term can start.
	if r.termAt(r.commit) == r.term {
		var waiting []pendingRead
		for _, p := range r.reads {
			if p.round == 0 {
				waiting = append(waiting, p)
			}
		}
		if len(waiting) > 0 {
			kept := r.reads[:0]
			for _, p := range r.reads {
				if p.round != 0 {
					kept = append(kept, p)
				}
			}
			r.reads = kept
			for _, p := range waiting {
				r.startRead(p)
			}
		}
	}
	// A leader removed from the configuration steps down once the change
	// is committed.
	if !r.voters[r.cfg.ID] && !r.pendingConfig() {
		r.logf("removed from the group")
		r.becomeFollower(r.term, "")
	}
}

// ---- message handling ----

// Step handles a message.
func (r *Raft) Step(m msg.Message) {
	p := m.Raft
	if p == nil {
		return
	}
	if m.Kind == msg.KVote && r.leader != "" && r.electionElapsed < r.cfg.ElectionTicks {
		// We heard from a leader less than an election timeout ago: ignore
		// the candidate (it may be a node that was cut off). This is also
		// what makes leases safe.
		return
	}
	switch {
	case p.Term > r.term:
		leader := ""
		if m.Kind == msg.KAppend {
			leader = m.From
		}
		r.becomeFollower(p.Term, leader)
	case p.Term < r.term:
		switch m.Kind {
		case msg.KVote:
			r.send(m.From, msg.KVoteResp, msg.Raft{})
		case msg.KAppend:
			r.send(m.From, msg.KAppendResp, msg.Raft{Round: p.Round})
		}
		return
	}
	switch m.Kind {
	case msg.KVote:
		upToDate := p.LastTerm > r.lastTerm() || (p.LastTerm == r.lastTerm() && p.LastIndex >= r.st.LastIndex())
		grant := (r.vote == "" || r.vote == m.From) && upToDate && r.state == Follower
		if grant {
			r.vote = m.From
			r.st.SetHardState(r.term, r.vote)
			r.resetElection()
		}
		r.send(m.From, msg.KVoteResp, msg.Raft{Granted: grant})
	case msg.KVoteResp:
		if r.state != Candidate || !p.Granted {
			return
		}
		r.votes[m.From] = true
		if len(r.votes) >= r.majority() {
			r.becomeLeader()
		}
	case msg.KAppend:
		r.handleAppend(m.From, p)
	case msg.KAppendResp:
		r.handleAppendResp(m.From, p)
	}
}

func (r *Raft) handleAppend(from string, p *msg.Raft) {
	if r.state != Follower {
		r.becomeFollower(r.term, from)
	}
	r.leader = from
	r.resetElection()
	resp := msg.Raft{Round: p.Round}
	if p.PrevIndex > r.st.LastIndex() || r.termAt(p.PrevIndex) != p.PrevTerm {
		// Mismatch: suggest where to retry, skipping a whole conflicting
		// term at a time.
		hint := min(p.PrevIndex-1, r.st.LastIndex())
		if t := r.termAt(hint); t > 0 && p.PrevIndex <= r.st.LastIndex() {
			for hint > 0 && r.termAt(hint) == t {
				hint--
			}
		}
		resp.Match = hint
		r.send(from, msg.KAppendResp, resp)
		return
	}
	for i, e := range p.Entries {
		idx := p.PrevIndex + 1 + uint64(i)
		if idx <= r.st.LastIndex() {
			if r.termAt(idx) == e.Term {
				continue
			}
			if idx <= r.commit {
				panic(fmt.Sprintf("raft: committed entry %d overwritten", idx))
			}
			r.st.TruncateFrom(idx)
			r.recomputeVoters()
		}
		r.st.Append(p.Entries[i:])
		for _, ne := range p.Entries[i:] {
			if ne.Type == msg.EntryConfig {
				r.applyConfig(ne)
			}
		}
		break
	}
	last := p.PrevIndex + uint64(len(p.Entries))
	if c := min(p.Commit, last); c > r.commit {
		r.commit = c
	}
	resp.Success, resp.Match = true, last
	r.send(from, msg.KAppendResp, resp)
}

func (r *Raft) handleAppendResp(from string, p *msg.Raft) {
	if r.state != Leader {
		return
	}
	r.active[from] = true
	if p.Round > r.acked[from] {
		r.acked[from] = p.Round
		r.updateLease()
		r.checkReads()
	}
	if p.Success {
		if p.Match > r.match[from] {
			r.match[from] = p.Match
		}
		r.next[from] = r.match[from] + 1
		r.maybeCommit()
		if r.next[from] <= r.st.LastIndex() {
			r.sendAppend(from)
		}
		return
	}
	r.next[from] = max(1, min(r.next[from]-1, p.Match+1))
	r.sendAppend(from)
}

// quorumRound is the highest round a majority (the leader included) has
// answered.
func (r *Raft) quorumRound() uint64 {
	var rounds []uint64
	for v := range r.voters {
		if v == r.cfg.ID {
			rounds = append(rounds, r.round)
		} else {
			rounds = append(rounds, r.acked[v])
		}
	}
	sort.Slice(rounds, func(i, j int) bool { return rounds[i] > rounds[j] })
	return rounds[r.majority()-1]
}

func (r *Raft) updateLease() {
	q := r.quorumRound()
	sent, ok := r.roundSent[q]
	if !ok {
		return
	}
	d := time.Duration(float64(time.Duration(r.cfg.ElectionTicks)*r.cfg.Tick) * (1 - r.cfg.MaxDrift))
	if until := sent + d; until > r.leaseUntil {
		r.leaseUntil = until
	}
	for k := range r.roundSent {
		if k < q {
			delete(r.roundSent, k)
		}
	}
}

func (r *Raft) checkReads() {
	q := r.quorumRound()
	kept := r.reads[:0]
	for _, p := range r.reads {
		if p.round != 0 && p.round <= q {
			r.readyReads = append(r.readyReads, ReadState{ID: p.id, Index: p.index})
		} else {
			kept = append(kept, p)
		}
	}
	r.reads = kept
}

// ---- time ----

// Tick advances time by one tick.
func (r *Raft) Tick() {
	r.electionElapsed++
	if r.state == Leader {
		r.heartbeatElapsed++
		if r.heartbeatElapsed >= r.cfg.HeartbeatTicks {
			r.broadcast()
		}
		// Check quorum: a leader that has not heard from a majority for an
		// election timeout steps down (it is probably cut off).
		if r.electionElapsed >= r.cfg.ElectionTicks {
			r.electionElapsed = 0
			n := 1
			for v := range r.voters {
				if v != r.cfg.ID && r.active[v] {
					n++
				}
			}
			r.active = map[string]bool{}
			if n < r.majority() {
				r.logf("lost contact with the majority")
				r.becomeFollower(r.term, "")
			}
		}
		return
	}
	if r.electionElapsed >= r.randomTimeout {
		r.campaign()
	}
}
