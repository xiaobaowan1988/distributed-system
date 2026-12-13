package server

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/ledger"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/session"
	"github.com/xiaobaowan1988/distributed-system/internal/shard"
)

// Command is the data of one raft log entry. Exactly one field besides
// Time is set.
type Command struct {
	// Time is the leader's wall clock when it proposed the entry. The FSM
	// only uses it through max(), so it never goes backwards, and every
	// replica sees the same value: session expiry is deterministic.
	Time time.Time `json:"time"`

	Req *msg.Request `json:"req,omitempty"`

	// Two-phase commit (step 7).
	Prepare *msg.Txn `json:"prepare,omitempty"` // participant: lock and vote
	Decide  *msg.Txn `json:"decide,omitempty"`  // both sides: commit or abort
	Done    string   `json:"done,omitempty"`    // coordinator: the participant acknowledged

	// Slot migration (step 10).
	Mig *MigCmd `json:"mig,omitempty"`
}

// MigCmd is one step of a slot migration, applied by a data group or the
// meta group.
type MigCmd struct {
	ID   uint64          `json:"id"`
	Step string          `json:"step"` // freeze, import, drop (data); start, moved, done (meta)
	Slot int             `json:"slot"`
	From int             `json:"from,omitempty"`
	To   int             `json:"to,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Txn phases.
const (
	TxnPreparing = "preparing"
	TxnPrepared  = "prepared" // participant voted yes
	TxnCommitted = "committed"
	TxnAborted   = "aborted"
)

// TxnState is a cross-shard transfer as one side records it.
type TxnState struct {
	ID    string `json:"id"`
	Coord bool   `json:"coord"` // this group is the coordinator
	Phase string `json:"phase"`

	// Coordinator side.
	Client  string    `json:"client,omitempty"`
	Seq     uint64    `json:"seq,omitempty"`
	From    string    `json:"from,omitempty"`
	To      string    `json:"to,omitempty"`
	Amount  int64     `json:"amount,omitempty"`
	Started time.Time `json:"started,omitempty"`
	Acked   bool      `json:"acked,omitempty"`

	// Participant side.
	CoordGroup int       `json:"coord_group,omitempty"`
	Account    string    `json:"account,omitempty"`
	Vote       bool      `json:"vote,omitempty"`
	Reason     msg.Error `json:"reason,omitempty"`
}

// Migration is a slot move as the meta group records it.
type Migration struct {
	ID    uint64          `json:"id"`
	Slot  int             `json:"slot"`
	From  int             `json:"from"`
	To    int             `json:"to"`
	Phase string          `json:"phase"` // freezing, importing, dropping, done
	Data  json.RawMessage `json:"data,omitempty"`
}

// FSM is the replicated state of one raft group: the same committed
// entries in the same order give the same FSM on every replica (step 5).
type FSM struct {
	Group int
	// Meta is true for the meta group (step 7): it holds the shard map
	// instead of accounts.
	Meta bool

	Ledger   *ledger.Ledger
	Sessions *session.Table
	// Owned and Frozen are per slot. Owned nil means this group owns every
	// account (no sharding).
	Owned  []bool
	Frozen []bool
	Locks  map[string]string // account → txn holding it
	Txns   map[string]*TxnState
	// pending maps client → the txn running its current request, so a
	// retry waits for the txn instead of starting another.
	Pending map[string]string

	// Meta group.
	Map        *msg.ShardMap
	Migrations map[uint64]*Migration
	nextMig    uint64

	// MigDone remembers the migration steps already applied (data groups).
	MigDone map[string]bool

	Time    time.Time
	Applied uint64
}

// NewFSM returns the initial state of group g. m is the initial shard map,
// or nil for one unsharded group.
func NewFSM(g int, m *msg.ShardMap, ttl time.Duration) *FSM {
	f := &FSM{Group: g, Ledger: ledger.New(), Sessions: session.New(ttl),
		Locks: map[string]string{}, Txns: map[string]*TxnState{}, Pending: map[string]string{},
		Migrations: map[uint64]*Migration{}, MigDone: map[string]bool{}}
	if m != nil {
		if g == shard.MetaGroup {
			f.Meta = true
			f.Map = m.Clone()
		} else {
			f.Owned = make([]bool, shard.Slots)
			for s, owner := range m.Slots {
				f.Owned[s] = owner == g
			}
		}
		f.Frozen = make([]bool, shard.Slots)
	}
	return f
}

// Owns reports whether this group serves the account now.
func (f *FSM) Owns(acct string) bool {
	return f.Owned == nil || f.Owned[shard.Slot(acct)]
}

func (f *FSM) frozen(acct string) bool {
	return f.Frozen != nil && f.Frozen[shard.Slot(acct)]
}

// check says whether an account can be used by a new operation: it must
// be here, and not held by a cross-shard transfer or a migration.
func (f *FSM) check(acct string) msg.Error {
	switch {
	case acct == "":
		return msg.ErrBadRequest
	case !f.Owns(acct):
		return msg.ErrWrongGroup
	case f.frozen(acct):
		return msg.ErrLocked
	case f.Locks[acct] != "":
		return msg.ErrLocked
	}
	return ""
}

// Result is what applying an entry produced.
type Result struct {
	Resp *msg.Response
	// Txn is set when the request started (or joined) a cross-shard
	// transfer: the answer comes when it is decided.
	Txn string
}

// Apply applies one committed entry.
func (f *FSM) Apply(e msg.Entry) Result {
	f.Applied = e.Index
	if e.Type != msg.EntryCommand {
		return Result{}
	}
	var c Command
	if err := json.Unmarshal(e.Data, &c); err != nil {
		panic(fmt.Sprintf("bad entry %d: %v", e.Index, err))
	}
	if c.Time.After(f.Time) {
		f.Time = c.Time
		f.Sessions.Expire(f.Time)
	}
	switch {
	case c.Req != nil:
		return f.applyReq(e.Index, c.Req)
	case c.Prepare != nil:
		f.applyPrepare(c.Prepare)
	case c.Decide != nil:
		return f.applyDecide(c.Decide)
	case c.Done != "":
		if t := f.Txns[c.Done]; t != nil {
			t.Acked = true
		}
	case c.Mig != nil:
		f.applyMig(c.Mig)
	}
	return Result{}
}

func (f *FSM) applyReq(index uint64, req *msg.Request) Result {
	if id := f.Pending[req.Client]; id != "" {
		if t := f.Txns[id]; t != nil && t.Seq == req.Seq {
			return Result{Txn: id}
		}
	}
	st, cached := f.Sessions.Check(req.Client, req.Seq, req.Age)
	resp := &msg.Response{Client: req.Client, Seq: req.Seq, Index: index}
	switch st {
	case session.Duplicate:
		cached.Index = index
		return Result{Resp: cached}
	case session.Stale:
		return Result{} // nobody waits for it
	case session.Expired:
		resp.Err = msg.ErrSessionExpired
		return Result{Resp: resp}
	}
	op := req.Op
	if err := f.check(op.Account); err != "" {
		resp.Err = err
		return Result{Resp: resp} // retryable: not recorded
	}
	var err error
	switch op.Kind {
	case msg.OpOpen:
		err = f.Ledger.Open(op.Account, op.Amount)
	case msg.OpDeposit:
		resp.Balance, err = f.Ledger.Deposit(op.Account, op.Amount)
	case msg.OpWithdraw:
		resp.Balance, err = f.Ledger.Withdraw(op.Account, op.Amount)
	case msg.OpBalance:
		resp.Balance, err = f.Ledger.Balance(op.Account)
	case msg.OpTransfer:
		if f.Owns(op.To) {
			if e := f.check(op.To); e != "" {
				resp.Err = e
				return Result{Resp: resp}
			}
			resp.Balance, err = f.Ledger.Transfer(op.Account, op.To, op.Amount)
			break
		}
		return f.beginTxn(index, req, resp)
	default:
		err = msg.ErrBadRequest
	}
	if err != nil {
		resp.Err = err.(msg.Error)
	}
	f.Sessions.Record(req.Client, req.Seq, *resp, f.Time)
	return Result{Resp: resp}
}

// beginTxn starts a cross-shard transfer as its coordinator: it takes the
// money from the source account and locks it; the participant group will
// lock the target account and vote.
func (f *FSM) beginTxn(index uint64, req *msg.Request, resp *msg.Response) Result {
	op := req.Op
	if op.Amount <= 0 || op.To == "" {
		resp.Err = msg.ErrBadRequest
		f.Sessions.Record(req.Client, req.Seq, *resp, f.Time)
		return Result{Resp: resp}
	}
	b, err := f.Ledger.Withdraw(op.Account, op.Amount)
	if err != nil {
		resp.Err, resp.Balance = err.(msg.Error), b
		f.Sessions.Record(req.Client, req.Seq, *resp, f.Time)
		return Result{Resp: resp}
	}
	id := fmt.Sprintf("g%d-%d", f.Group, index)
	f.Txns[id] = &TxnState{ID: id, Coord: true, Phase: TxnPreparing, Client: req.Client, Seq: req.Seq,
		From: op.Account, To: op.To, Amount: op.Amount, Started: f.Time}
	f.Locks[op.Account] = id
	f.Pending[req.Client] = id
	return Result{Txn: id}
}

func (f *FSM) applyPrepare(t *msg.Txn) {
	if f.Txns[t.ID] != nil {
		return // already voted (or already decided): the vote stands
	}
	st := &TxnState{ID: t.ID, CoordGroup: t.Coord, Account: t.Account, Amount: t.Amount}
	if e := f.check(t.Account); e != "" {
		st.Phase, st.Reason = TxnAborted, e
	} else if !f.Ledger.Has(t.Account) {
		st.Phase, st.Reason = TxnAborted, msg.ErrNoAccount
	} else {
		st.Phase, st.Vote = TxnPrepared, true
		f.Locks[t.Account] = t.ID
	}
	f.Txns[t.ID] = st
}

// applyDecide records the decision. At the coordinator it answers the
// client; at the participant it credits the account (on commit).
func (f *FSM) applyDecide(t *msg.Txn) Result {
	st := f.Txns[t.ID]
	if st == nil {
		// Participant: an abort for a txn whose prepare never arrived.
		// Remember it, so a late prepare is refused.
		f.Txns[t.ID] = &TxnState{ID: t.ID, CoordGroup: t.Coord, Phase: TxnAborted}
		return Result{}
	}
	if st.Phase == TxnCommitted || st.Phase == TxnAborted {
		return Result{}
	}
	if t.Commit {
		st.Phase = TxnCommitted
	} else {
		st.Phase = TxnAborted
	}
	if !st.Coord {
		if st.Phase == TxnCommitted {
			f.Ledger.Deposit(st.Account, st.Amount)
		}
		if f.Locks[st.Account] == st.ID {
			delete(f.Locks, st.Account)
		}
		return Result{}
	}
	resp := &msg.Response{Client: st.Client, Seq: st.Seq}
	if !t.Commit {
		f.Ledger.Deposit(st.From, st.Amount) // give the money back
		resp.Err = t.Reason
		if resp.Err == "" {
			resp.Err = msg.ErrAborted
		}
	}
	resp.Balance, _ = f.Ledger.Balance(st.From)
	delete(f.Locks, st.From)
	delete(f.Pending, st.Client)
	if !resp.Err.Retryable() {
		f.Sessions.Record(st.Client, st.Seq, *resp, f.Time)
	}
	return Result{Resp: resp, Txn: st.ID}
}

// slotAccounts says whether an account is in a slot.
func inSlot(slot int) func(string) bool {
	return func(a string) bool { return shard.Slot(a) == slot }
}

// SlotLocked reports whether a cross-shard transfer holds an account of
// the slot.
func (f *FSM) SlotLocked(slot int) bool {
	for a := range f.Locks {
		if shard.Slot(a) == slot {
			return true
		}
	}
	return false
}

type exported struct {
	Accounts json.RawMessage `json:"accounts"`
	Sessions json.RawMessage `json:"sessions"`
}

// ExportSlot returns the accounts of a slot and the session table.
func (f *FSM) ExportSlot(slot int) json.RawMessage {
	data, _ := json.Marshal(exported{Accounts: f.Ledger.Export(inSlot(slot)), Sessions: f.Sessions.Export()})
	return data
}

func (f *FSM) applyMig(m *MigCmd) {
	key := fmt.Sprintf("%d/%s", m.ID, m.Step)
	if f.Meta {
		f.applyMetaMig(m)
		return
	}
	if f.MigDone[key] {
		return
	}
	f.MigDone[key] = true
	switch m.Step {
	case "freeze":
		f.Frozen[m.Slot] = true
	case "import":
		var x exported
		json.Unmarshal(m.Data, &x)
		f.Ledger.Import(x.Accounts)
		f.Sessions.Merge(x.Sessions)
		f.Owned[m.Slot] = true
	case "drop":
		f.Owned[m.Slot] = false
		f.Frozen[m.Slot] = false
		f.Ledger.Drop(inSlot(m.Slot))
	}
}

func (f *FSM) applyMetaMig(m *MigCmd) {
	switch m.Step {
	case "start":
		for _, x := range f.Migrations {
			if x.Phase != "done" && x.Slot == m.Slot {
				return
			}
		}
		if f.Map.Slots[m.Slot] == m.To {
			return
		}
		f.nextMig++
		f.Migrations[f.nextMig] = &Migration{ID: f.nextMig, Slot: m.Slot, From: f.Map.Slots[m.Slot], To: m.To, Phase: "freezing"}
	case "frozen":
		if x := f.Migrations[m.ID]; x != nil && x.Phase == "freezing" {
			x.Phase, x.Data = "importing", m.Data
		}
	case "imported":
		if x := f.Migrations[m.ID]; x != nil && x.Phase == "importing" {
			x.Phase, x.Data = "dropping", nil
			f.Map.Slots[x.Slot] = x.To
			f.Map.Version++
		}
	case "dropped":
		if x := f.Migrations[m.ID]; x != nil && x.Phase == "dropping" {
			x.Phase = "done"
		}
	}
}

// ActiveMigrations returns the meta group's unfinished migrations, in
// order.
func (f *FSM) ActiveMigrations() []*Migration {
	var out []*Migration
	for _, x := range f.Migrations {
		if x.Phase != "done" {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// OpenTxns returns the transfers this group must still drive, in order.
func (f *FSM) OpenTxns() []*TxnState {
	var out []*TxnState
	for _, t := range f.Txns {
		if t.Coord && (t.Phase == TxnPreparing || !t.Acked) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
