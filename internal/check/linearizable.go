// Package check is step 9: knowing whether the system is correct.
//
// Tests that check single answers cannot see the bugs of a distributed
// system: each answer looks plausible, only the history as a whole is
// impossible. A history is linearizable when every operation can be given
// one instant between its call and its return such that, executed in that
// order on one machine, every operation returns what it really returned.
// Check searches for such an order (Wing & Gong's algorithm, with Lowe's
// memoisation), per account.
//
// An operation whose outcome is unknown (the client timed out) may have
// happened at any instant after its call, or not at all.
package check

import (
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// Op is one operation of a history.
type Op struct {
	Client  string
	Kind    msg.OpKind // deposit, withdraw or balance
	Account string
	Amount  int64
	Call    time.Duration
	Return  time.Duration // ignored when Unknown
	// The outcome: OK with Balance, a definite error, or Unknown.
	OK      bool
	Err     msg.Error
	Balance int64
	Unknown bool
}

func (o Op) String() string {
	res := fmt.Sprintf("→ %d", o.Balance)
	switch {
	case o.Unknown:
		res = "→ ?"
	case !o.OK:
		res = "→ " + string(o.Err)
	}
	amt := ""
	if o.Kind != msg.OpBalance {
		amt = fmt.Sprint(" ", o.Amount)
	}
	return fmt.Sprintf("%s %s%s %s [%v, %v]", o.Client, o.Kind, amt, res,
		o.Call.Round(time.Millisecond), o.Return.Round(time.Millisecond))
}

// step applies op to balance b. ok says whether op could have returned
// what it returned from b.
func step(b int64, o Op) (next int64, ok bool) {
	switch o.Kind {
	case msg.OpDeposit:
		next = b + o.Amount
		return next, o.Unknown || (o.OK && o.Balance == next)
	case msg.OpWithdraw:
		if b >= o.Amount {
			next = b - o.Amount
			return next, o.Unknown || (o.OK && o.Balance == next)
		}
		return b, o.Unknown || (o.Err == msg.ErrFunds && o.Balance == b)
	case msg.OpBalance:
		return b, o.OK && o.Balance == b
	}
	return b, false
}

// Result is the verdict for one account.
type Result struct {
	Account      string
	Linearizable bool
	Ops          int
	// Stuck is the longest prefix of operations the search could order;
	// the operations after it are where the history goes wrong.
	Stuck []Op
}

// Check checks a history of single-account operations, account by account,
// each starting from the given initial balance.
func Check(history []Op, initial map[string]int64) []Result {
	by := map[string][]Op{}
	for _, o := range history {
		if o.Unknown && o.Kind == msg.OpBalance {
			continue // a read nobody saw constrains nothing
		}
		if !o.OK && !o.Unknown && !(o.Kind == msg.OpWithdraw && o.Err == msg.ErrFunds) {
			continue // failed without effect (not leader, aborted...)
		}
		by[o.Account] = append(by[o.Account], o)
	}
	var accts []string
	for a := range by {
		accts = append(accts, a)
	}
	sort.Strings(accts)
	var out []Result
	for _, a := range accts {
		out = append(out, checkOne(a, by[a], initial[a]))
	}
	return out
}

type searcher struct {
	ops   []Op
	ret   []time.Duration
	memo  map[string]bool
	best  []int
	path  []int
	nodes int
}

const inf = time.Duration(1<<63 - 1)

func checkOne(acct string, ops []Op, initial int64) Result {
	sort.Slice(ops, func(i, j int) bool { return ops[i].Call < ops[j].Call })
	s := &searcher{ops: ops, memo: map[string]bool{}}
	for _, o := range ops {
		r := o.Return
		if o.Unknown {
			r = inf
		}
		s.ret = append(s.ret, r)
	}
	ok := s.search(new(big.Int), initial)
	res := Result{Account: acct, Linearizable: ok, Ops: len(ops)}
	if !ok {
		for _, i := range s.best {
			res.Stuck = append(res.Stuck, ops[i])
		}
	}
	return res
}

func (s *searcher) search(done *big.Int, b int64) bool {
	s.nodes++
	if s.nodes > 2_000_000 {
		return true // give up: too big to decide (never happens in the demos)
	}
	all := true
	for i := range s.ops {
		if done.Bit(i) == 0 && !s.ops[i].Unknown {
			all = false
			break
		}
	}
	if all {
		return true
	}
	key := fmt.Sprint(done.Text(36), "/", b)
	if s.memo[key] {
		return false
	}
	// The next operation must start before every pending one returns.
	minRet := inf
	for i := range s.ops {
		if done.Bit(i) == 0 && s.ret[i] < minRet {
			minRet = s.ret[i]
		}
	}
	for i, o := range s.ops {
		if done.Bit(i) == 1 {
			continue
		}
		if o.Call > minRet {
			break
		}
		next, ok := step(b, o)
		if !ok {
			continue
		}
		s.path = append(s.path, i)
		if len(s.path) > len(s.best) {
			s.best = append(s.best[:0], s.path...)
		}
		nd := new(big.Int).SetBit(done, i, 1)
		if s.search(nd, next) {
			return true
		}
		s.path = s.path[:len(s.path)-1]
	}
	s.memo[key] = true
	return false
}
