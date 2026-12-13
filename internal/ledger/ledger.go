// Package ledger is step 0: the account balances of one machine.
//
// Ledger is a plain, deterministic state machine: the same operations in
// the same order always give the same balances. Everything later in the
// system replicates or shards this one type. Service wraps it with a lock:
// the single-machine version of the account service, where all four
// "free guarantees" still hold.
package ledger

import (
	"encoding/json"
	"sort"
	"sync"

	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// Ledger holds account balances. It is not safe for concurrent use: on one
// machine Service adds a lock; in the distributed system every replica
// applies the same log in order (step 5), so no lock is needed.
type Ledger struct {
	balances map[string]int64
}

// New returns an empty ledger.
func New() *Ledger { return &Ledger{balances: map[string]int64{}} }

// Open creates an account with an initial balance.
func (l *Ledger) Open(acct string, initial int64) error {
	if acct == "" || initial < 0 {
		return msg.ErrBadRequest
	}
	if _, ok := l.balances[acct]; ok {
		return msg.ErrExists
	}
	l.balances[acct] = initial
	return nil
}

// Balance returns an account's balance.
func (l *Ledger) Balance(acct string) (int64, error) {
	b, ok := l.balances[acct]
	if !ok {
		return 0, msg.ErrNoAccount
	}
	return b, nil
}

// Deposit adds amount to an account and returns the new balance.
func (l *Ledger) Deposit(acct string, amount int64) (int64, error) {
	if amount <= 0 {
		return 0, msg.ErrBadRequest
	}
	b, ok := l.balances[acct]
	if !ok {
		return 0, msg.ErrNoAccount
	}
	l.balances[acct] = b + amount
	return b + amount, nil
}

// Withdraw takes amount from an account and returns the new balance.
func (l *Ledger) Withdraw(acct string, amount int64) (int64, error) {
	if amount <= 0 {
		return 0, msg.ErrBadRequest
	}
	b, ok := l.balances[acct]
	if !ok {
		return 0, msg.ErrNoAccount
	}
	if b < amount {
		return b, msg.ErrFunds
	}
	l.balances[acct] = b - amount
	return b - amount, nil
}

// Transfer moves amount between two accounts of this ledger, all or
// nothing, and returns the new balance of from.
func (l *Ledger) Transfer(from, to string, amount int64) (int64, error) {
	if amount <= 0 || from == to {
		return 0, msg.ErrBadRequest
	}
	fb, ok := l.balances[from]
	if !ok {
		return 0, msg.ErrNoAccount
	}
	if _, ok := l.balances[to]; !ok {
		return 0, msg.ErrNoAccount
	}
	if fb < amount {
		return fb, msg.ErrFunds
	}
	l.balances[from] -= amount
	l.balances[to] += amount
	return fb - amount, nil
}

// Has reports whether an account exists.
func (l *Ledger) Has(acct string) bool { _, ok := l.balances[acct]; return ok }

// Total is the sum of all balances. A transfer never changes it: tests use
// it to check that no money was created or lost.
func (l *Ledger) Total() int64 {
	var t int64
	for _, b := range l.balances {
		t += b
	}
	return t
}

// Accounts returns the account names, sorted.
func (l *Ledger) Accounts() []string {
	out := make([]string, 0, len(l.balances))
	for a := range l.balances {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

// Export returns the accounts for which keep is true, as JSON (used to move
// accounts between shards, step 10).
func (l *Ledger) Export(keep func(acct string) bool) json.RawMessage {
	part := map[string]int64{}
	for a, b := range l.balances {
		if keep(a) {
			part[a] = b
		}
	}
	data, _ := json.Marshal(part)
	return data
}

// Import adds exported accounts.
func (l *Ledger) Import(data json.RawMessage) error {
	var part map[string]int64
	if err := json.Unmarshal(data, &part); err != nil {
		return err
	}
	for a, b := range part {
		l.balances[a] = b
	}
	return nil
}

// Drop removes the accounts for which drop is true.
func (l *Ledger) Drop(drop func(acct string) bool) {
	for a := range l.balances {
		if drop(a) {
			delete(l.balances, a)
		}
	}
}

// Service is the single-machine account service: one ledger, one lock.
// On one machine a function call either returns or the whole program
// crashes, there is one clock, one copy of the data, and one lock orders
// all transfers.
type Service struct {
	mu sync.Mutex
	l  *Ledger
}

// NewService returns an empty service.
func NewService() *Service { return &Service{l: New()} }

// Open creates an account.
func (s *Service) Open(acct string, initial int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.l.Open(acct, initial)
}

// Balance returns an account's balance.
func (s *Service) Balance(acct string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.l.Balance(acct)
}

// Transfer moves money between two accounts.
func (s *Service) Transfer(from, to string, amount int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.l.Transfer(from, to, amount)
	return err
}

// Total is the sum of all balances.
func (s *Service) Total() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.l.Total()
}
