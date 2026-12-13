// Package msg holds every message the nodes of the system exchange.
//
// Everything that crosses the network is a Message. Keeping all wire types
// in one package lets the simulator, the real TCP transport and the codec
// (step 10) handle them alike.
package msg

import (
	"encoding/json"
	"time"
)

// Kind says what a Message is.
type Kind string

const (
	// Client requests and their answers (step 1).
	KRequest  Kind = "request"
	KResponse Kind = "response"

	// Raft (steps 2, 3, 5).
	KVote       Kind = "vote"
	KVoteResp   Kind = "vote_resp"
	KAppend     Kind = "append"
	KAppendResp Kind = "append_resp"

	// Two-phase commit between shard groups (step 7).
	KTxnPrepare Kind = "txn_prepare"
	KTxnVote    Kind = "txn_vote"
	KTxnDecide  Kind = "txn_decide"
	KTxnAck     Kind = "txn_ack"

	// Slot migration between shard groups (step 10).
	KMigrate     Kind = "migrate"
	KMigrateResp Kind = "migrate_resp"

	// Anything else carries its payload in Body: primary-backup
	// replication (step 2), AP gossip (step 6).
	KBody Kind = "body"
)

// Message is one network message.
type Message struct {
	Kind  Kind   `json:"kind"`
	From  string `json:"from"`
	To    string `json:"to"`
	Group int    `json:"group,omitempty"` // raft group the message is for
	Trace string `json:"trace,omitempty"` // trace id (step 9)

	Raft    *Raft     `json:"raft,omitempty"`
	Req     *Request  `json:"req,omitempty"`
	Resp    *Response `json:"resp,omitempty"`
	Txn     *Txn      `json:"txn,omitempty"`
	Migrate *Migrate  `json:"migrate,omitempty"`

	// Topic and Body carry the payload of KBody messages.
	Topic string          `json:"topic,omitempty"`
	Body  json.RawMessage `json:"body,omitempty"`
}

// ---- client requests (step 1) ----

// Op is one operation a client asks for.
type Op struct {
	Kind    OpKind `json:"kind"`
	Account string `json:"account,omitempty"`
	To      string `json:"to,omitempty"` // transfer target
	Amount  int64  `json:"amount,omitempty"`

	// AP store (step 6).
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`

	// Slot migration (step 10).
	Slot   int `json:"slot,omitempty"`
	Target int `json:"target,omitempty"`
}

// OpKind names an operation.
type OpKind string

const (
	OpOpen     OpKind = "open"
	OpDeposit  OpKind = "deposit"
	OpWithdraw OpKind = "withdraw"
	OpTransfer OpKind = "transfer"
	OpBalance  OpKind = "balance"

	OpGetMap   OpKind = "get_map"   // read the shard map
	OpMoveSlot OpKind = "move_slot" // move a slot to another group

	OpAPIncr OpKind = "ap_incr" // add to a counter (CRDT)
	OpAPGet  OpKind = "ap_get"  // read a counter or register
	OpAPSet  OpKind = "ap_set"  // write a register
)

// IsRead reports whether op only reads.
func (k OpKind) IsRead() bool {
	return k == OpBalance || k == OpGetMap || k == OpAPGet
}

// ReadLevel says how fresh a read must be (step 2).
type ReadLevel string

const (
	// ReadLinearizable reads the latest committed state: the leader
	// confirms with a majority that it is still leader (ReadIndex).
	ReadLinearizable ReadLevel = ""
	// ReadLease lets the leader answer alone while its lease holds (step 4).
	ReadLease ReadLevel = "lease"
	// ReadStale lets any replica answer from what it has.
	ReadStale ReadLevel = "stale"
	// ReadAtLeast lets any replica answer once it has applied MinIndex:
	// read-your-writes and monotonic reads.
	ReadAtLeast ReadLevel = "at_least"
)

// Request is a client request. (Client, Seq) identifies it: a retry
// carries the same pair, so the server can tell it from a new request.
type Request struct {
	Client string `json:"client"`
	Seq    uint64 `json:"seq"`
	Op     Op     `json:"op"`
	// Age is how long ago the client first sent this request (0 on the
	// first attempt): a retry's age tells the server whether the request
	// could have run so long ago that it forgot about it (step 1).
	Age time.Duration `json:"age,omitempty"`

	// Budget is how long the client will still wait, counted from when
	// this message was sent (step 8). Servers drop requests whose budget
	// ran out: nobody is waiting for the answer any more. 0 = no limit.
	Budget time.Duration `json:"budget,omitempty"`

	Read     ReadLevel `json:"read,omitempty"`
	MinIndex uint64    `json:"min_index,omitempty"`
}

// Response answers a Request.
type Response struct {
	Client string `json:"client"`
	Seq    uint64 `json:"seq"`
	Err    Error  `json:"err,omitempty"`

	Balance int64     `json:"balance,omitempty"`
	Index   uint64    `json:"index,omitempty"`  // log index the answer reflects
	Leader  string    `json:"leader,omitempty"` // leader hint for ErrNotLeader
	Value   string    `json:"value,omitempty"`
	Values  []string  `json:"values,omitempty"`
	Map     *ShardMap `json:"map,omitempty"`
}

// Error is an error code sent over the network.
type Error string

func (e Error) Error() string { return string(e) }

const (
	ErrNotLeader   Error = "not_leader"         // ask Response.Leader instead
	ErrWrongGroup  Error = "wrong_group"        // the slot is not here: refresh the shard map
	ErrBusy        Error = "busy"               // overloaded: back off (step 8)
	ErrDeadline    Error = "deadline_exceeded"  // the client's budget ran out
	ErrNoAccount   Error = "no_account"         // the account does not exist
	ErrExists      Error = "account_exists"     // open: the account already exists
	ErrFunds       Error = "insufficient_funds" // not enough money
	ErrLocked      Error = "locked"             // a cross-shard transfer holds the account: retry
	ErrAborted     Error = "aborted"            // the cross-shard transfer was aborted
	ErrBadRequest  Error = "bad_request"
	ErrUnavailable Error = "unavailable" // no majority reachable (step 6)
	// ErrSessionExpired: the server forgot this client's requests, so it
	// cannot tell a retry from a new request (step 1). The outcome of the
	// request is unknown.
	ErrSessionExpired Error = "session_expired"
)

// Retryable reports whether the same request may succeed if sent again.
func (e Error) Retryable() bool {
	switch e {
	case ErrNotLeader, ErrWrongGroup, ErrBusy, ErrLocked, ErrUnavailable:
		return true
	}
	return false
}

// ShardMap says which raft group owns which slot (step 7).
type ShardMap struct {
	Version uint64           `json:"version"`
	Slots   []int            `json:"slots"`  // slot → group
	Groups  map[int][]string `json:"groups"` // group → member nodes
}

// Clone returns a deep copy.
func (m *ShardMap) Clone() *ShardMap {
	c := &ShardMap{Version: m.Version, Slots: append([]int(nil), m.Slots...), Groups: map[int][]string{}}
	for g, ms := range m.Groups {
		c.Groups[g] = append([]string(nil), ms...)
	}
	return c
}

// ---- raft (steps 2, 3, 5) ----

// Raft is the payload of raft messages.
type Raft struct {
	Term uint64 `json:"term"`

	// Vote request: the candidate's last log entry. Vote response: Granted.
	LastIndex uint64 `json:"last_index,omitempty"`
	LastTerm  uint64 `json:"last_term,omitempty"`
	Granted   bool   `json:"granted,omitempty"`

	// Append request.
	PrevIndex uint64  `json:"prev_index,omitempty"`
	PrevTerm  uint64  `json:"prev_term,omitempty"`
	Entries   []Entry `json:"entries,omitempty"`
	Commit    uint64  `json:"commit,omitempty"`

	// Append response: Success, and Match = the follower's last index that
	// matches the leader (on success) or a hint where to retry (on reject).
	Success bool   `json:"success,omitempty"`
	Match   uint64 `json:"match,omitempty"`

	// Round numbers a heartbeat round so the leader can tell which round
	// an answer belongs to (ReadIndex and leases).
	Round uint64 `json:"round,omitempty"`
}

// EntryType says what a log entry holds.
type EntryType uint8

const (
	EntryCommand EntryType = iota // a state machine command
	EntryNoop                     // written by a new leader to commit earlier entries
	EntryConfig                   // a membership change (step 10)
)

// Entry is one raft log entry.
type Entry struct {
	Term  uint64    `json:"term"`
	Index uint64    `json:"index"`
	Type  EntryType `json:"type,omitempty"`
	Data  []byte    `json:"data,omitempty"`
}

// ---- two-phase commit (step 7) ----

// Txn is the payload of 2PC messages between shard groups.
type Txn struct {
	ID      string `json:"id"`
	Coord   int    `json:"coord"`             // coordinator group
	Account string `json:"account,omitempty"` // the participant's account
	Amount  int64  `json:"amount,omitempty"`  // credited to Account
	Yes     bool   `json:"yes,omitempty"`     // vote
	Commit  bool   `json:"commit,omitempty"`  // decision
	Reason  Error  `json:"reason,omitempty"`  // why the vote is no
}

// ---- slot migration (step 10) ----

// Migrate is the payload of migration messages.
type Migrate struct {
	ID     uint64          `json:"id"`
	Step   string          `json:"step"` // freeze, import, drop
	Slot   int             `json:"slot"`
	Target int             `json:"target,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	OK     bool            `json:"ok,omitempty"`
	Err    Error           `json:"err,omitempty"`
}
