// Package session is step 1: making retries safe.
//
// A request that timed out may or may not have been executed. The client
// must retry, so the server must recognise a retry: each client numbers its
// requests (Client, Seq), one at a time, and the server remembers, per
// client, the last Seq it executed and the answer it gave. A retry gets the
// remembered answer instead of being executed again: the request is
// idempotent.
//
// The table is part of the replicated state (it is updated by the same log
// entries as the balances), so a new leader knows which requests were
// already executed. Entries expire after TTL without activity; time comes
// from the log entries themselves, so every replica expires the same
// entries at the same point.
package session

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// Status is what Check found.
type Status int

const (
	// Fresh: a request not executed yet. Execute it, then Record it.
	Fresh Status = iota
	// Duplicate: already executed. Answer with the remembered response.
	Duplicate
	// Stale: older than the last executed request of this client. The
	// client has moved on and no longer waits for it: ignore it.
	Stale
	// Expired: the client's entry was forgotten, so this may be a retry
	// of an executed request. Answer msg.ErrSessionExpired.
	Expired
)

// Entry is what the table remembers about one client.
type Entry struct {
	Seq  uint64       `json:"seq"`
	Resp msg.Response `json:"resp"`
	Last time.Time    `json:"last"`
}

// Table remembers the last request of each client.
type Table struct {
	TTL     time.Duration
	clients map[string]*Entry
}

// New returns an empty table whose entries expire after ttl.
func New(ttl time.Duration) *Table { return &Table{TTL: ttl, clients: map[string]*Entry{}} }

// Check classifies a request. For Duplicate it also returns the answer.
//
// age is how long ago the client first sent this request. An entry is
// kept for TTL after the request ran, and the request ran after it was
// first sent: so if the table does not know the client and age is well
// under TTL, the request never ran. Only an older retry may have run and
// been forgotten. (Half of TTL leaves room for clocks that run at slightly
// different speeds, step 4.)
func (t *Table) Check(client string, seq uint64, age time.Duration) (Status, *msg.Response) {
	e, ok := t.clients[client]
	switch {
	case !ok && t.TTL > 0 && age > t.TTL/2:
		return Expired, nil
	case !ok || seq > e.Seq:
		return Fresh, nil
	case seq == e.Seq:
		r := e.Resp
		return Duplicate, &r
	default:
		return Stale, nil
	}
}

// Record remembers the answer to a request executed at time now (the
// time stamped in its log entry).
func (t *Table) Record(client string, seq uint64, resp msg.Response, now time.Time) {
	t.clients[client] = &Entry{Seq: seq, Resp: resp, Last: now}
}

// Expire forgets clients not seen since now-TTL. It must be driven by
// time from the log, so all replicas forget the same clients.
func (t *Table) Expire(now time.Time) {
	if t.TTL <= 0 {
		return
	}
	for c, e := range t.clients {
		if now.Sub(e.Last) > t.TTL {
			delete(t.clients, c)
		}
	}
}

// Len is the number of clients remembered.
func (t *Table) Len() int { return len(t.clients) }

// Export returns the table as JSON.
func (t *Table) Export() json.RawMessage {
	data, _ := json.Marshal(t.clients)
	return data
}

// Merge adds exported entries, keeping the newer entry of a client known
// to both (step 10: when a slot moves to another group, the requests the
// old group executed must not run again in the new one).
func (t *Table) Merge(data json.RawMessage) error {
	var in map[string]*Entry
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	keys := make([]string, 0, len(in))
	for c := range in {
		keys = append(keys, c)
	}
	sort.Strings(keys)
	for _, c := range keys {
		if e, ok := t.clients[c]; !ok || in[c].Seq > e.Seq {
			t.clients[c] = in[c]
		}
	}
	return nil
}
