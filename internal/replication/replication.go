// Package replication is steps 2 and 3: primary-backup replication and
// failover.
//
// One replica is the primary: it executes writes, appends them to its log
// and sends the log to the backups. When it answers the client depends on
// the Mode (step 2):
//
//   - Async: at once. Fast, but backups lag (stale reads) and a write the
//     primary acknowledged is lost if it crashes before sending it.
//   - Sync: once every backup has it. Nothing is lost, but one slow or dead
//     backup stops all writes.
//   - Quorum: once a majority (the primary included) has it.
//
// Reads can go to any replica (stale), to the primary, or to any replica
// that has caught up to the version the client last saw (read-your-writes).
//
// Failover (step 3): backups that stop hearing the primary promote one of
// them. Naively (Fencing off), the first backup to time out simply takes
// over, even if the old primary is only cut off and still serving: split
// brain. With Fencing, a backup needs votes from a majority to take over,
// each takeover gets a higher epoch, and replicas refuse a primary with an
// older epoch, so the old primary can no longer get a write acknowledged.
//
// This is a teaching version; step 5 (package raft) is the complete one.
package replication

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/ledger"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/session"
)

// Mode says when the primary answers a write.
type Mode int

const (
	Async Mode = iota
	Sync
	Quorum
)

func (m Mode) String() string { return [...]string{"异步", "同步", "多数派"}[m] }

// Config configures a replica.
type Config struct {
	Peers          []string // all replicas, this one included
	Mode           Mode
	InitialPrimary string
	Failover       bool // promote a backup when the primary is silent
	Fencing        bool // promotion needs a majority and a higher epoch
	HeartbeatTicks int  // default 2
	TimeoutTicks   int  // default 10 (+ random 0..10)
	// Setup creates the initial accounts. It must do the same on every
	// replica.
	Setup func(l *ledger.Ledger)
}

// Entry is one write in the log: the request and the answer it got.
type Entry struct {
	Epoch uint64      `json:"epoch"`
	Req   msg.Request `json:"req"`
}

// Replica is one replica.
type Replica struct {
	cfg Config
	id  string

	Epoch   uint64
	Primary string
	voted   uint64 // the epoch this replica last voted in

	Ledger *ledger.Ledger
	sess   *session.Table
	Log    []Entry

	// primary
	match   map[string]int
	waiting map[int][]waiter
	hb      int

	// backup
	silent    int
	timeout   int
	candidate bool
	votes     map[string]bool
}

type waiter struct {
	to   string
	resp msg.Response
}

// New returns a replica.
func New(id string, cfg Config) *Replica {
	if cfg.HeartbeatTicks == 0 {
		cfg.HeartbeatTicks = 2
	}
	if cfg.TimeoutTicks == 0 {
		cfg.TimeoutTicks = 10
	}
	sort.Strings(cfg.Peers)
	r := &Replica{cfg: cfg, id: id, Epoch: 1, Primary: cfg.InitialPrimary}
	r.reset()
	return r
}

func (r *Replica) reset() {
	r.Ledger = ledger.New()
	if r.cfg.Setup != nil {
		r.cfg.Setup(r.Ledger)
	}
	r.sess = session.New(time.Hour)
	r.Log = nil
}

// IsPrimary reports whether this replica thinks it is the primary.
func (r *Replica) IsPrimary() bool { return r.Primary == r.id }

// Version is the number of writes applied.
func (r *Replica) Version() int { return len(r.Log) }

func (r *Replica) lastEpoch() uint64 {
	if len(r.Log) == 0 {
		return 0
	}
	return r.Log[len(r.Log)-1].Epoch
}

func (r *Replica) majority() int { return len(r.cfg.Peers)/2 + 1 }

// apply executes a write and returns the answer.
func (r *Replica) apply(req msg.Request) msg.Response {
	resp := msg.Response{Client: req.Client, Seq: req.Seq}
	if st, cached := r.sess.Check(req.Client, req.Seq, 0); st == session.Duplicate {
		return *cached
	}
	var err error
	switch req.Op.Kind {
	case msg.OpDeposit:
		resp.Balance, err = r.Ledger.Deposit(req.Op.Account, req.Op.Amount)
	case msg.OpWithdraw:
		resp.Balance, err = r.Ledger.Withdraw(req.Op.Account, req.Op.Amount)
	default:
		err = msg.ErrBadRequest
	}
	if err != nil {
		resp.Err = err.(msg.Error)
	}
	r.sess.Record(req.Client, req.Seq, resp, time.Time{})
	return resp
}

// ---- wire payloads ----

type appendMsg struct {
	Epoch     uint64  `json:"epoch"`
	Start     int     `json:"start"` // version of the first entry
	PrevEpoch uint64  `json:"prev_epoch"`
	Entries   []Entry `json:"entries"`
}

type ackMsg struct {
	Epoch    uint64 `json:"epoch"`
	Version  int    `json:"version"`
	NeedSync bool   `json:"need_sync,omitempty"`
}

type syncMsg struct {
	Epoch uint64  `json:"epoch"`
	Log   []Entry `json:"log"`
}

type voteReq struct {
	Epoch     uint64 `json:"epoch"`
	LastEpoch uint64 `json:"last_epoch"`
	Version   int    `json:"version"`
}

type voteResp struct {
	Epoch   uint64 `json:"epoch"`
	Granted bool   `json:"granted"`
}

func send(env actor.Env, to, topic string, body any) {
	data, _ := json.Marshal(body)
	env.Send(msg.Message{Kind: msg.KBody, To: to, Topic: topic, Body: data})
}

func reply(env actor.Env, to string, resp msg.Response) {
	env.Send(msg.Message{Kind: msg.KResponse, To: to, Resp: &resp})
}

// Receive handles a message.
func (r *Replica) Receive(env actor.Env, m msg.Message) {
	switch m.Kind {
	case msg.KRequest:
		r.request(env, m)
	case msg.KBody:
		switch m.Topic {
		case "rep.append":
			var a appendMsg
			json.Unmarshal(m.Body, &a)
			r.onAppend(env, m.From, a)
		case "rep.ack":
			var a ackMsg
			json.Unmarshal(m.Body, &a)
			r.onAck(env, m.From, a)
		case "rep.sync":
			var s syncMsg
			json.Unmarshal(m.Body, &s)
			r.onSync(env, m.From, s)
		case "rep.vote_req":
			var v voteReq
			json.Unmarshal(m.Body, &v)
			r.onVoteReq(env, m.From, v)
		case "rep.vote":
			var v voteResp
			json.Unmarshal(m.Body, &v)
			r.onVote(env, m.From, v)
		}
	}
}

func (r *Replica) request(env actor.Env, m msg.Message) {
	req := *m.Req
	base := msg.Response{Client: req.Client, Seq: req.Seq}
	if req.Op.Kind == msg.OpBalance {
		switch {
		case req.Read == msg.ReadStale:
		case req.Read == msg.ReadAtLeast && uint64(r.Version()) >= req.MinIndex:
		case r.IsPrimary():
		default:
			base.Err, base.Leader = msg.ErrNotLeader, r.Primary
			reply(env, m.From, base)
			return
		}
		b, err := r.Ledger.Balance(req.Op.Account)
		base.Balance, base.Index = b, uint64(r.Version())
		if err != nil {
			base.Err = err.(msg.Error)
		}
		reply(env, m.From, base)
		return
	}
	if !r.IsPrimary() {
		base.Err, base.Leader = msg.ErrNotLeader, r.Primary
		reply(env, m.From, base)
		return
	}
	if st, cached := r.sess.Check(req.Client, req.Seq, 0); st == session.Duplicate {
		// A retry. If the write is still waiting for acknowledgements, the
		// retry waits with it: answering now would confirm a write that
		// is not replicated yet.
		for _, v := range r.waitingVersions() {
			ws := r.waiting[v]
			for _, w := range ws {
				if w.resp.Client == req.Client && w.resp.Seq == req.Seq {
					r.waiting[v] = append(ws, waiter{to: m.From, resp: w.resp})
					return
				}
			}
		}
		reply(env, m.From, *cached)
		return
	}
	resp := r.apply(req)
	r.Log = append(r.Log, Entry{Epoch: r.Epoch, Req: req})
	v := r.Version()
	resp.Index = uint64(v)
	if r.cfg.Mode == Async || len(r.cfg.Peers) == 1 {
		reply(env, m.From, resp)
	} else {
		if r.waiting == nil {
			r.waiting = map[int][]waiter{}
		}
		r.waiting[v] = append(r.waiting[v], waiter{to: m.From, resp: resp})
		r.replicate(env)
	}
	// Async: the log ships with the next heartbeat.
}

// replicate sends every backup what it is missing (also the heartbeat).
func (r *Replica) replicate(env actor.Env) {
	if r.match == nil {
		r.match = map[string]int{}
	}
	for _, p := range r.cfg.Peers {
		if p == r.id {
			continue
		}
		from := r.match[p] + 1
		a := appendMsg{Epoch: r.Epoch, Start: from}
		if from >= 2 && from-2 < len(r.Log) {
			a.PrevEpoch = r.Log[from-2].Epoch
		}
		if from-1 < len(r.Log) {
			end := min(len(r.Log), from-1+50)
			a.Entries = r.Log[from-1 : end]
		}
		send(env, p, "rep.append", a)
	}
}

func (r *Replica) onAppend(env actor.Env, from string, a appendMsg) {
	if r.cfg.Fencing && a.Epoch < r.Epoch {
		send(env, from, "rep.ack", ackMsg{Epoch: r.Epoch, Version: r.Version()})
		return
	}
	if a.Epoch > r.Epoch || r.Primary != from {
		if r.IsPrimary() && !r.cfg.Fencing {
			// Naive: a primary never hears that someone else took over.
			return
		}
		if a.Epoch > r.Epoch || !r.cfg.Fencing {
			r.becomeBackup(env, a.Epoch, from)
		}
	}
	r.silent = 0
	ack := ackMsg{Epoch: r.Epoch}
	prev := a.Start - 1
	switch {
	case prev > r.Version():
		// A gap: say where we are, the primary resends from there.
	case prev >= 1 && r.Log[prev-1].Epoch != a.PrevEpoch:
		ack.NeedSync = true
	default:
		for i, e := range a.Entries {
			idx := prev + i
			if idx < len(r.Log) {
				if r.Log[idx].Epoch != e.Epoch {
					ack.NeedSync = true
					break
				}
				continue
			}
			r.apply(e.Req)
			r.Log = append(r.Log, e)
		}
	}
	ack.Version = r.Version()
	send(env, from, "rep.ack", ack)
}

func (r *Replica) becomeBackup(env actor.Env, epoch uint64, primary string) {
	if r.IsPrimary() {
		env.Logf("看到更高的任期 %d，让位给 %s", epoch, primary)
		for _, v := range r.waitingVersions() {
			for _, w := range r.waiting[v] {
				w.resp.Err, w.resp.Leader = msg.ErrNotLeader, primary
				reply(env, w.to, w.resp)
			}
			delete(r.waiting, v)
		}
	}
	r.Epoch, r.Primary, r.candidate = max(r.Epoch, epoch), primary, false
}

func (r *Replica) onAck(env actor.Env, from string, a ackMsg) {
	if a.Epoch > r.Epoch && r.cfg.Fencing {
		r.becomeBackup(env, a.Epoch, "")
		return
	}
	if !r.IsPrimary() {
		return
	}
	if a.NeedSync {
		send(env, from, "rep.sync", syncMsg{Epoch: r.Epoch, Log: r.Log})
		return
	}
	r.match[from] = a.Version
	r.release(env)
}

// release answers the writes that are now replicated enough.
func (r *Replica) release(env actor.Env) {
	for _, v := range r.waitingVersions() {
		ws := r.waiting[v]
		n := 1 // the primary itself
		for _, p := range r.cfg.Peers {
			if p != r.id && r.match[p] >= v {
				n++
			}
		}
		need := r.majority()
		if r.cfg.Mode == Sync {
			need = len(r.cfg.Peers)
		}
		if n >= need {
			for _, w := range ws {
				reply(env, w.to, w.resp)
			}
			delete(r.waiting, v)
		}
	}
}

func (r *Replica) onSync(env actor.Env, from string, s syncMsg) {
	if r.cfg.Fencing && s.Epoch < r.Epoch {
		return
	}
	r.reset()
	for _, e := range s.Log {
		r.apply(e.Req)
		r.Log = append(r.Log, e)
	}
	r.Epoch, r.Primary = max(r.Epoch, s.Epoch), from
	send(env, from, "rep.ack", ackMsg{Epoch: r.Epoch, Version: r.Version()})
}

// ---- failover (step 3) ----

// Tick sends heartbeats (primary) or watches for a silent primary.
func (r *Replica) Tick(env actor.Env) {
	if r.IsPrimary() {
		r.hb++
		if r.hb >= r.cfg.HeartbeatTicks {
			r.hb = 0
			r.replicate(env)
		}
		return
	}
	if !r.cfg.Failover {
		return
	}
	if r.timeout == 0 {
		r.timeout = r.cfg.TimeoutTicks + env.Rand().Intn(r.cfg.TimeoutTicks+1)
	}
	r.silent++
	if r.silent < r.timeout {
		return
	}
	r.silent, r.timeout = 0, 0
	if !r.cfg.Fencing {
		env.Logf("主机 %s 没有心跳了，我接任主机", r.Primary)
		r.Epoch++
		r.Primary, r.match = r.id, map[string]int{}
		r.replicate(env)
		return
	}
	// Ask for votes in a new epoch.
	r.Epoch++
	r.voted, r.candidate = r.Epoch, true
	r.votes = map[string]bool{r.id: true}
	r.Primary = ""
	env.Logf("主机没有心跳了，发起第 %d 任选举", r.Epoch)
	for _, p := range r.cfg.Peers {
		if p != r.id {
			send(env, p, "rep.vote_req", voteReq{Epoch: r.Epoch, LastEpoch: r.lastEpoch(), Version: r.Version()})
		}
	}
}

func (r *Replica) onVoteReq(env actor.Env, from string, v voteReq) {
	if v.Epoch < r.Epoch || (v.Epoch == r.Epoch && r.voted >= v.Epoch) {
		send(env, from, "rep.vote", voteResp{Epoch: r.Epoch})
		return
	}
	upToDate := v.LastEpoch > r.lastEpoch() || (v.LastEpoch == r.lastEpoch() && v.Version >= r.Version())
	if r.IsPrimary() {
		r.becomeBackup(env, v.Epoch, "")
	}
	r.Epoch, r.candidate = v.Epoch, false
	if !upToDate {
		send(env, from, "rep.vote", voteResp{Epoch: r.Epoch})
		return
	}
	r.voted, r.silent = v.Epoch, 0
	send(env, from, "rep.vote", voteResp{Epoch: r.Epoch, Granted: true})
}

func (r *Replica) onVote(env actor.Env, from string, v voteResp) {
	if !r.candidate || v.Epoch != r.Epoch || !v.Granted {
		if v.Epoch > r.Epoch {
			r.Epoch, r.candidate = v.Epoch, false
		}
		return
	}
	r.votes[from] = true
	if len(r.votes) >= r.majority() {
		env.Logf("得到 %d 票（多数），成为第 %d 任主机", len(r.votes), r.Epoch)
		r.candidate = false
		r.Primary, r.match = r.id, map[string]int{}
		r.replicate(env)
	}
}

// Has reports whether the log holds the request (client, seq).
func (r *Replica) Has(client string, seq uint64) bool {
	for _, e := range r.Log {
		if e.Req.Client == client && e.Req.Seq == seq {
			return true
		}
	}
	return false
}

// waitingVersions returns the versions with waiting clients, in order, so
// that replies go out in the same order on every run.
func (r *Replica) waitingVersions() []int {
	vs := make([]int, 0, len(r.waiting))
	for v := range r.waiting {
		vs = append(vs, v)
	}
	sort.Ints(vs)
	return vs
}
