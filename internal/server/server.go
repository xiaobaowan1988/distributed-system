// Package server is the account service node: it hosts one replica of
// each raft group it belongs to and serves clients.
//
//   - Step 5: every group is a raft group; its FSM (ledger + session table
//   - transfers in flight) is changed only by committed log entries.
//   - Step 7: groups own slots of accounts; a transfer between groups runs
//     two-phase commit, the coordinator and the participant each being a
//     raft group, so neither side's decision is lost when a node dies.
//   - Step 8: the node admits a bounded amount of work: a queue with a
//     capacity per tick, requests whose client gave up are dropped, and
//     too many proposals in flight get ErrBusy.
//   - Step 10: slots move between groups online, driven by the meta group.
package server

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/obs"
	"github.com/xiaobaowan1988/distributed-system/internal/raft"
	"github.com/xiaobaowan1988/distributed-system/internal/shard"
)

// Config configures a server node.
type Config struct {
	ID string
	// Groups are the raft groups this node hosts, with their initial
	// members.
	Groups map[int][]string
	// Map is the initial shard map; nil means one unsharded group 0.
	Map *msg.ShardMap
	// Stores hold each group's raft state. They belong to the caller so
	// they survive a crash (a real node writes them to disk).
	Stores map[int]*raft.MemoryStorage

	ElectionTicks int           // default 10
	Tick          time.Duration // default 10ms
	MaxDrift      float64       // clock drift bound for leases (step 4)
	SessionTTL    time.Duration // default 1 minute
	TxnTimeout    time.Duration // abort a transfer not prepared in time (default 1s)

	// Step 8.
	Capacity    int  // client requests handled per tick; 0 = no limit
	MaxQueue    int  // requests waiting to be handled; 0 = no limit
	MaxPending  int  // proposals waiting to commit, per group; 0 = no limit
	DropExpired bool // drop queued requests whose client stopped waiting

	// UnsafeReads makes a leader answer linearizable reads from its own
	// state without checking it is still leader: the bug step 9 catches.
	UnsafeReads bool

	// Tracer and Metrics, if set, record what the server does (step 9).
	Tracer  *obs.Tracer
	Metrics *obs.Metrics

	// OnApply is called for every applied entry (tests, step 9).
	OnApply func(node string, group int, e msg.Entry, f *FSM)
	Logf    func(format string, args ...any)
}

// Stats counts what the server did with client requests (step 8).
type Stats struct {
	Received int // requests that arrived
	Handled  int // requests taken from the queue and handled
	Busy     int // refused at once: queue or proposals full
	Expired  int // dropped: the client had stopped waiting
	Answered int // answers sent
}

// Server is a server node.
type Server struct {
	cfg    Config
	groups map[int]*group
	m      *msg.ShardMap // routing: where other groups are
	queue  []queued
	env    actor.Env
	ticks  int
	nextID uint64
	Stats  Stats
}

type queued struct {
	m  msg.Message
	at time.Duration
}

type reply struct {
	to     string
	client string
	seq    uint64
	trace  string
}

type waiter struct {
	reply
	term uint64
}

type readReq struct {
	reply
	g     int
	op    msg.Op
	index uint64 // serve once applied
}

type group struct {
	id       int
	r        *raft.Raft
	fsm      *FSM
	waiters  map[uint64]waiter // log index → who waits for it
	byReq    map[string]uint64 // client/seq → log index
	txnWait  map[string][]reply
	reads    map[uint64]readReq // ReadIndex id → read
	ready    []readReq          // confirmed, waiting for apply
	proposed map[string]time.Duration
	txnSeen  map[string]time.Duration
}

// New returns a server.
func New(cfg Config) *Server {
	if cfg.Tick == 0 {
		cfg.Tick = 10 * time.Millisecond
	}
	if cfg.ElectionTicks == 0 {
		cfg.ElectionTicks = 10
	}
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = time.Minute
	}
	if cfg.TxnTimeout == 0 {
		cfg.TxnTimeout = time.Second
	}
	s := &Server{cfg: cfg, groups: map[int]*group{}}
	if cfg.Map != nil {
		s.m = cfg.Map.Clone()
	}
	return s
}

// Group returns the raft node and FSM of a hosted group.
func (s *Server) Group(g int) (*raft.Raft, *FSM) {
	gr := s.groups[g]
	if gr == nil {
		return nil, nil
	}
	return gr.r, gr.fsm
}

// Groups returns the ids of the hosted groups.
func (s *Server) Groups() []int {
	var out []int
	for g := range s.cfg.Groups {
		out = append(out, g)
	}
	sort.Ints(out)
	return out
}

// QueueLen is the number of requests waiting to be handled.
func (s *Server) QueueLen() int { return len(s.queue) }

// SetCapacity changes how many requests per tick the node can handle (a
// node slowed down by a bad disk or a noisy neighbour, step 8).
func (s *Server) SetCapacity(n int) { s.cfg.Capacity = n }

func (s *Server) init(env actor.Env) {
	s.env = env
	if len(s.groups) == len(s.cfg.Groups) {
		return
	}
	for _, g := range s.Groups() {
		if s.groups[g] != nil {
			continue
		}
		st := s.cfg.Stores[g]
		if st == nil {
			st = raft.NewMemoryStorage()
		}
		gid := g
		r := raft.New(raft.Config{ID: s.cfg.ID, Group: g, Peers: s.cfg.Groups[g], Storage: st,
			ElectionTicks: s.cfg.ElectionTicks, Tick: s.cfg.Tick, MaxDrift: s.cfg.MaxDrift,
			Now: env.Now, Logf: s.cfg.Logf})
		s.groups[g] = &group{id: gid, r: r, fsm: NewFSM(g, s.cfg.Map, s.cfg.SessionTTL),
			waiters: map[uint64]waiter{}, byReq: map[string]uint64{}, txnWait: map[string][]reply{},
			reads: map[uint64]readReq{}, proposed: map[string]time.Duration{}, txnSeen: map[string]time.Duration{}}
	}
}

// ---- receiving ----

// Receive handles a message.
func (s *Server) Receive(env actor.Env, m msg.Message) {
	s.init(env)
	switch m.Kind {
	case msg.KRequest:
		if m.Req == nil {
			return
		}
		s.Stats.Received++
		if s.cfg.Capacity == 0 {
			s.Stats.Handled++
			s.handle(m)
			return
		}
		if s.cfg.MaxQueue > 0 && len(s.queue) >= s.cfg.MaxQueue {
			s.Stats.Busy++
			s.answer(replyTo(m), &msg.Response{Err: msg.ErrBusy})
			return
		}
		s.queue = append(s.queue, queued{m: m, at: env.Now()})
	case msg.KVote, msg.KVoteResp, msg.KAppend, msg.KAppendResp:
		if g := s.groups[m.Group]; g != nil {
			g.r.Step(m)
			s.flush(g)
		}
	case msg.KTxnPrepare, msg.KTxnVote, msg.KTxnDecide, msg.KTxnAck:
		if g := s.groups[m.Group]; g != nil && g.r.IsLeader() && m.Txn != nil {
			s.handleTxn(g, m)
		}
	case msg.KMigrate, msg.KMigrateResp:
		if g := s.groups[m.Group]; g != nil && g.r.IsLeader() && m.Migrate != nil {
			s.handleMigrate(g, m)
		}
	case msg.KBody:
		if m.Topic == "map" {
			var nm msg.ShardMap
			if json.Unmarshal(m.Body, &nm) == nil && (s.m == nil || nm.Version > s.m.Version) {
				s.m = &nm
			}
		}
	}
}

func replyTo(m msg.Message) reply {
	return reply{to: m.From, client: m.Req.Client, seq: m.Req.Seq, trace: m.Trace}
}

func (s *Server) answer(r reply, resp *msg.Response) {
	resp.Client, resp.Seq = r.client, r.seq
	s.Stats.Answered++
	if resp.Err != "" {
		s.cfg.Tracer.Record(s.cfg.ID, r.trace, "回复 %s", resp.Err)
		s.cfg.Metrics.Inc("server.err." + string(resp.Err))
	} else {
		s.cfg.Tracer.Record(s.cfg.ID, r.trace, "回复成功")
	}
	s.env.Send(msg.Message{Kind: msg.KResponse, From: s.cfg.ID, To: r.to, Trace: r.trace, Resp: resp})
}

func (s *Server) notLeader(r reply, g *group) {
	s.answer(r, &msg.Response{Err: msg.ErrNotLeader, Leader: g.r.Leader()})
}

func (s *Server) handle(m msg.Message) {
	req := m.Req
	rp := replyTo(m)
	s.cfg.Tracer.Record(s.cfg.ID, m.Trace, "收到请求")
	g := s.groups[m.Group]
	if g == nil {
		s.answer(rp, &msg.Response{Err: msg.ErrWrongGroup})
		return
	}
	if req.Op.Kind == msg.OpGetMap {
		if g.fsm.Map == nil {
			s.answer(rp, &msg.Response{Err: msg.ErrBadRequest})
			return
		}
		s.answer(rp, &msg.Response{Map: g.fsm.Map.Clone(), Index: g.fsm.Applied})
		return
	}
	if req.Op.Kind.IsRead() {
		s.read(g, rp, req)
		return
	}
	if !g.r.IsLeader() {
		s.notLeader(rp, g)
		return
	}
	key := fmt.Sprintf("%s/%d", req.Client, req.Seq)
	if i, ok := g.byReq[key]; ok {
		// A retry of a request still waiting to commit: wait with it.
		w := g.waiters[i]
		w.reply = rp
		g.waiters[i] = w
		return
	}
	if id := g.fsm.Pending[req.Client]; id != "" && g.fsm.Txns[id] != nil && g.fsm.Txns[id].Seq == req.Seq {
		g.txnWait[id] = append(g.txnWait[id], rp)
		return
	}
	if s.cfg.MaxPending > 0 && len(g.waiters) >= s.cfg.MaxPending {
		s.Stats.Busy++
		s.answer(rp, &msg.Response{Err: msg.ErrBusy})
		return
	}
	if req.Op.Kind == msg.OpMoveSlot {
		if !g.fsm.Meta {
			s.answer(rp, &msg.Response{Err: msg.ErrBadRequest})
			return
		}
		s.propose(g, Command{Mig: &MigCmd{Step: "start", Slot: req.Op.Slot, To: req.Op.Target}})
		s.answer(rp, &msg.Response{})
		return
	}
	i, ok := s.propose(g, Command{Req: req})
	if !ok {
		s.notLeader(rp, g)
		return
	}
	s.cfg.Tracer.Record(s.cfg.ID, m.Trace, "写入日志 #%d（任期 %d），等多数派", i, g.r.Term())
	g.waiters[i] = waiter{reply: rp, term: g.r.Term()}
	g.byReq[key] = i
	s.flush(g)
}

func (s *Server) propose(g *group, c Command) (uint64, bool) {
	c.Time = s.env.Wall()
	data, _ := json.Marshal(c)
	i, _, ok := g.r.Propose(data)
	if ok {
		s.flush(g)
	}
	return i, ok
}

// proposeOnce proposes c unless the same key was proposed recently (a
// message resent by another group should not fill the log).
func (s *Server) proposeOnce(g *group, key string, c Command) {
	now := s.env.Now()
	if t, ok := g.proposed[key]; ok && now-t < 5*s.cfg.Tick {
		return
	}
	g.proposed[key] = now
	s.propose(g, c)
}

// ---- reads ----

func (s *Server) read(g *group, rp reply, req *msg.Request) {
	rr := readReq{reply: rp, g: g.id, op: req.Op}
	switch {
	case req.Read == msg.ReadStale:
		s.serveRead(g, rr)
	case req.Read == msg.ReadAtLeast:
		rr.index = req.MinIndex
		g.ready = append(g.ready, rr)
		s.serveReady(g)
	case !g.r.IsLeader():
		s.notLeader(rp, g)
	case s.cfg.UnsafeReads:
		s.serveRead(g, rr)
	default:
		s.nextID++
		g.reads[s.nextID] = rr
		s.cfg.Tracer.Record(s.cfg.ID, rp.trace, "读：向多数派确认自己仍是 leader")
		g.r.ReadIndex(s.nextID, req.Read == msg.ReadLease)
		s.flush(g)
	}
}

func (s *Server) serveRead(g *group, rr readReq) {
	resp := &msg.Response{Index: g.fsm.Applied}
	if e := g.fsm.check(rr.op.Account); e != "" && e != msg.ErrLocked {
		resp.Err = e
	} else if b, err := g.fsm.Ledger.Balance(rr.op.Account); err != nil {
		resp.Err = err.(msg.Error)
	} else {
		resp.Balance = b
	}
	s.answer(rr.reply, resp)
}

func (s *Server) serveReady(g *group) {
	kept := g.ready[:0]
	for _, rr := range g.ready {
		if rr.index <= g.fsm.Applied {
			s.serveRead(g, rr)
		} else {
			kept = append(kept, rr)
		}
	}
	g.ready = kept
}

// ---- raft output ----

// flush sends raft's messages and applies what it committed.
func (s *Server) flush(g *group) {
	for _, m := range g.r.Messages() {
		m.From = s.cfg.ID
		s.env.Send(m)
	}
	for _, e := range g.r.Committed() {
		res := g.fsm.Apply(e)
		if s.cfg.OnApply != nil {
			s.cfg.OnApply(s.cfg.ID, g.id, e, g.fsm)
		}
		s.afterApply(g, e, res)
	}
	for _, rs := range g.r.Reads() {
		if rr, ok := g.reads[rs.ID]; ok {
			delete(g.reads, rs.ID)
			rr.index = rs.Index
			g.ready = append(g.ready, rr)
		}
	}
	s.serveReady(g)
}

func (s *Server) afterApply(g *group, e msg.Entry, res Result) {
	if w, ok := g.waiters[e.Index]; ok {
		s.cfg.Tracer.Record(s.cfg.ID, w.trace, "日志 #%d 已提交并执行", e.Index)
		delete(g.waiters, e.Index)
		delete(g.byReq, fmt.Sprintf("%s/%d", w.client, w.seq))
		switch {
		case e.Term != w.term:
			// Another leader's entry took this index: ours was lost.
			s.notLeader(w.reply, g)
		case res.Resp != nil && res.Txn == "":
			s.answer(w.reply, res.Resp)
		case res.Txn != "":
			g.txnWait[res.Txn] = append(g.txnWait[res.Txn], w.reply)
		}
	}
	if res.Txn != "" && res.Resp != nil {
		for _, w := range g.txnWait[res.Txn] {
			r := *res.Resp
			r.Index = e.Index
			s.answer(w, &r)
		}
		delete(g.txnWait, res.Txn)
	}
	if !g.r.IsLeader() || e.Type != msg.EntryCommand {
		return
	}
	// Tell the other side at once instead of waiting for its resend.
	var c Command
	json.Unmarshal(e.Data, &c)
	switch {
	case c.Prepare != nil:
		s.sendVote(g, g.fsm.Txns[c.Prepare.ID])
	case c.Decide != nil:
		if t := g.fsm.Txns[c.Decide.ID]; t != nil && !t.Coord {
			s.sendToGroup(t.CoordGroup, msg.Message{Kind: msg.KTxnAck, Txn: &msg.Txn{ID: t.ID}})
		} else if t != nil {
			s.driveTxn(g, t, true)
		}
	case c.Req != nil && res.Txn != "" && res.Resp == nil:
		s.driveTxn(g, g.fsm.Txns[res.Txn], true)
	}
}

// ---- time ----

// Tick drives raft, the request queue and the work a leader must resend.
func (s *Server) Tick(env actor.Env) {
	s.init(env)
	s.ticks++
	for _, id := range s.Groups() {
		g := s.groups[id]
		g.r.Tick()
		s.flush(g)
		if !g.r.IsLeader() {
			s.dropWaiters(g)
			continue
		}
		if s.ticks%5 == 0 {
			for _, t := range g.fsm.OpenTxns() {
				s.driveTxn(g, t, false)
			}
			if g.fsm.Meta {
				s.driveMeta(g)
			}
		}
		if g.fsm.Meta && s.ticks%20 == 0 {
			s.broadcastMap(g)
		}
	}
	s.drainQueue()
}

// dropWaiters forgets everyone waiting on a node that is no longer
// leader. It does not answer them: their entries may still commit under
// the new leader, so "not leader" would be a lie. The clients time out,
// treat the outcome as unknown, and retry with the same id (step 1).
func (s *Server) dropWaiters(g *group) {
	if len(g.waiters) > 0 {
		g.waiters = map[uint64]waiter{}
	}
	if len(g.byReq) > 0 {
		g.byReq = map[string]uint64{}
	}
	if len(g.txnWait) > 0 {
		g.txnWait = map[string][]reply{}
	}
	if len(g.reads) > 0 {
		g.reads = map[uint64]readReq{}
	}
}

func (s *Server) drainQueue() {
	if s.cfg.Capacity == 0 {
		return
	}
	now := s.env.Now()
	n := 0
	for len(s.queue) > 0 && n < s.cfg.Capacity {
		q := s.queue[0]
		s.queue = s.queue[1:]
		if s.cfg.DropExpired && q.m.Req.Budget > 0 && now-q.at > q.m.Req.Budget {
			s.Stats.Expired++ // nobody waits for the answer: skip the work
			s.cfg.Tracer.Record(s.cfg.ID, q.m.Trace, "排队超过截止时间，丢弃")
			s.cfg.Metrics.Inc("server.expired")
			continue
		}
		n++
		s.Stats.Handled++
		s.handle(q.m)
	}
}

// ---- two-phase commit (step 7) ----

func (s *Server) sendToGroup(g int, m msg.Message) {
	if s.m == nil {
		return
	}
	m.Group, m.From = g, s.cfg.ID
	for _, n := range s.m.Groups[g] {
		m.To = n
		s.env.Send(m)
	}
}

// driveTxn sends what the coordinator owes the participant: the prepare
// while undecided (or an abort after a timeout), the decision until it is
// acknowledged.
func (s *Server) driveTxn(g *group, t *TxnState, now bool) {
	if t == nil || !t.Coord || s.m == nil {
		return
	}
	part := shard.GroupOf(s.m, t.To)
	if t.Phase == TxnPreparing {
		if _, ok := g.txnSeen[t.ID]; !ok {
			g.txnSeen[t.ID] = s.env.Now()
		}
		if s.env.Now()-g.txnSeen[t.ID] > s.cfg.TxnTimeout {
			s.proposeOnce(g, "decide/"+t.ID, Command{Decide: &msg.Txn{ID: t.ID, Coord: g.id, Commit: false}})
			return
		}
		s.sendToGroup(part, msg.Message{Kind: msg.KTxnPrepare,
			Txn: &msg.Txn{ID: t.ID, Coord: g.id, Account: t.To, Amount: t.Amount}})
		return
	}
	delete(g.txnSeen, t.ID)
	if !t.Acked {
		s.sendToGroup(part, msg.Message{Kind: msg.KTxnDecide,
			Txn: &msg.Txn{ID: t.ID, Coord: g.id, Commit: t.Phase == TxnCommitted}})
	}
}

func (s *Server) sendVote(g *group, t *TxnState) {
	if t == nil || t.Coord {
		return
	}
	s.sendToGroup(t.CoordGroup, msg.Message{Kind: msg.KTxnVote,
		Txn: &msg.Txn{ID: t.ID, Yes: t.Vote, Reason: t.Reason}})
}

func (s *Server) handleTxn(g *group, m msg.Message) {
	t := m.Txn
	st := g.fsm.Txns[t.ID]
	switch m.Kind {
	case msg.KTxnPrepare: // participant
		if st != nil {
			s.sendVote(g, st)
			return
		}
		s.proposeOnce(g, "prepare/"+t.ID, Command{Prepare: t})
	case msg.KTxnVote: // coordinator
		if st != nil && st.Coord && st.Phase == TxnPreparing {
			s.proposeOnce(g, "decide/"+t.ID, Command{Decide: &msg.Txn{ID: t.ID, Coord: g.id, Commit: t.Yes, Reason: t.Reason}})
		}
	case msg.KTxnDecide: // participant
		if st != nil && (st.Phase == TxnCommitted || st.Phase == TxnAborted) {
			s.sendToGroup(t.Coord, msg.Message{Kind: msg.KTxnAck, Txn: &msg.Txn{ID: t.ID}})
			return
		}
		s.proposeOnce(g, "decide/"+t.ID, Command{Decide: t})
	case msg.KTxnAck: // coordinator
		if st != nil && st.Coord && !st.Acked && st.Phase != TxnPreparing {
			s.proposeOnce(g, "done/"+t.ID, Command{Done: t.ID})
		}
	}
}

// ---- slot migration (step 10) ----

func (s *Server) broadcastMap(g *group) {
	if s.m == nil || g.fsm.Map.Version > s.m.Version {
		s.m = g.fsm.Map.Clone()
	}
	body, _ := json.Marshal(g.fsm.Map)
	seen := map[string]bool{}
	var gs []int
	for id := range g.fsm.Map.Groups {
		gs = append(gs, id)
	}
	sort.Ints(gs)
	for _, id := range gs {
		for _, n := range g.fsm.Map.Groups[id] {
			if !seen[n] && n != s.cfg.ID {
				seen[n] = true
				s.env.Send(msg.Message{Kind: msg.KBody, From: s.cfg.ID, To: n, Topic: "map", Body: body})
			}
		}
	}
}

// driveMeta sends each unfinished migration's current step to the group
// that must do it. Every step is idempotent, so resending is safe.
func (s *Server) driveMeta(g *group) {
	if s.m == nil || g.fsm.Map.Version > s.m.Version {
		s.m = g.fsm.Map.Clone()
	}
	for _, x := range g.fsm.ActiveMigrations() {
		m := &msg.Migrate{ID: x.ID, Slot: x.Slot, Target: x.To}
		to := x.From
		switch x.Phase {
		case "freezing":
			m.Step = "freeze"
		case "importing":
			m.Step, m.Data, to = "import", x.Data, x.To
		case "dropping":
			m.Step = "drop"
			s.broadcastMap(g) // the map changed: tell everyone first
		}
		s.sendToGroup(to, msg.Message{Kind: msg.KMigrate, Migrate: m})
	}
}

func (s *Server) handleMigrate(g *group, m msg.Message) {
	x := m.Migrate
	if m.Kind == msg.KMigrateResp { // meta
		next := map[string]string{"freeze": "frozen", "import": "imported", "drop": "dropped"}[x.Step]
		if x.OK && next != "" {
			s.proposeOnce(g, fmt.Sprintf("mig/%d/%s", x.ID, next), Command{Mig: &MigCmd{ID: x.ID, Step: next, Slot: x.Slot, Data: x.Data}})
		}
		return
	}
	done := g.fsm.MigDone[fmt.Sprintf("%d/%s", x.ID, x.Step)]
	if !done {
		s.proposeOnce(g, fmt.Sprintf("mig/%d/%s", x.ID, x.Step), Command{Mig: &MigCmd{ID: x.ID, Step: x.Step, Slot: x.Slot, Data: x.Data}})
		return
	}
	resp := &msg.Migrate{ID: x.ID, Step: x.Step, Slot: x.Slot, OK: true}
	if x.Step == "freeze" {
		if g.fsm.SlotLocked(x.Slot) {
			return // a transfer still holds an account of the slot: wait
		}
		resp.Data = g.fsm.ExportSlot(x.Slot)
	}
	s.sendToGroup(shard.MetaGroup, msg.Message{Kind: msg.KMigrateResp, Migrate: resp})
}

// ChangeMembers asks this node, which must lead group g, to add or remove
// one server (step 10). A node being added must already run, hosting the
// group with the old member list.
func (s *Server) ChangeMembers(g int, c raft.ConfigChange) error {
	gr := s.groups[g]
	if gr == nil || s.env == nil {
		return msg.ErrWrongGroup
	}
	if _, err := gr.r.ProposeConfig(c); err != nil {
		return err
	}
	s.flush(gr)
	return nil
}
