package check

import (
	"testing"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func TestCheck(t *testing.T) {
	dep := func(c string, amt, bal int64, call, ret int) Op {
		return Op{Client: c, Kind: msg.OpDeposit, Account: "a", Amount: amt, OK: true, Balance: bal, Call: ms(call), Return: ms(ret)}
	}
	read := func(c string, bal int64, call, ret int) Op {
		return Op{Client: c, Kind: msg.OpBalance, Account: "a", OK: true, Balance: bal, Call: ms(call), Return: ms(ret)}
	}
	cases := []struct {
		name string
		h    []Op
		want bool
	}{
		{"sequential", []Op{dep("x", 10, 110, 0, 1), read("y", 110, 2, 3)}, true},
		{"concurrent read sees old", []Op{dep("x", 10, 110, 0, 5), read("y", 100, 1, 2)}, true},
		{"stale read", []Op{dep("x", 10, 110, 0, 1), read("y", 100, 2, 3)}, false},
		{"concurrent deposits", []Op{dep("x", 10, 120, 0, 5), dep("y", 10, 110, 1, 6)}, true},
		{"impossible balances", []Op{dep("x", 10, 110, 0, 1), dep("y", 10, 110, 2, 3)}, false},
		{"unknown may happen", []Op{
			{Client: "x", Kind: msg.OpDeposit, Account: "a", Amount: 10, Unknown: true, Call: 0},
			read("y", 110, 5, 6)}, true},
		{"unknown may not happen", []Op{
			{Client: "x", Kind: msg.OpDeposit, Account: "a", Amount: 10, Unknown: true, Call: 0},
			read("y", 100, 5, 6)}, true},
		{"unknown cannot undo", []Op{
			{Client: "x", Kind: msg.OpDeposit, Account: "a", Amount: 10, Unknown: true, Call: 0},
			read("y", 110, 5, 6), read("y", 100, 7, 8)}, false},
	}
	for _, c := range cases {
		r := Check(c.h, map[string]int64{"a": 100})
		if r[0].Linearizable != c.want {
			t.Errorf("%s: got %v", c.name, r[0].Linearizable)
		}
	}
}
