package scenario

import (
	"fmt"
	"io"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/resilience"
	"github.com/xiaobaowan1988/distributed-system/internal/server"
	"github.com/xiaobaowan1988/distributed-system/internal/shard"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(7, "一组机器装不下，于是分片", func(w io.Writer, seed int64) error { _, err := Step7(w, seed); return err })
}

// Step7Result is what step 7 measured.
type Step7Result struct {
	Throughput1, Throughput3 float64 // operations per second
	NaiveLost                int64   // money lost by the naive cross-shard transfer
	Transfers, Committed     int
	Aborted, Unknown         int
	Total, Want              int64
	LocksLeft, OpenTxns      int
	NoAccount                msg.Error
}

// shardedGroups is the layout used from step 7 on: a meta group and three
// data groups of three nodes each.
func shardedGroups() (map[int][]string, *msg.ShardMap) {
	groups := map[int][]string{
		0: {"n1", "n2", "n3"},
		1: {"n1", "n2", "n3"},
		2: {"n4", "n5", "n6"},
		3: {"n7", "n8", "n9"},
	}
	m := shard.InitialMap(groups[0], [][]string{groups[1], groups[2], groups[3]})
	return groups, m
}

// total sums the balances held by the leader (or any replica) of each data
// group, and counts locks and open transfers.
func (c *cluster) total() (sum int64, locks, open int) {
	for g := range c.groups {
		if g == shard.MetaGroup && len(c.groups) > 1 {
			continue
		}
		id := c.leader(g)
		if id == "" {
			id = c.groups[g][0]
		}
		_, f := c.srv[id].Group(g)
		sum += f.Ledger.Total()
		locks += len(f.Locks)
		open += len(f.OpenTxns())
	}
	return
}

// Step7 shows sharding and cross-shard transfers.
func Step7(w io.Writer, seed int64) (Step7Result, error) {
	o := out{w}
	o.title(7, "一组机器装不下，于是分片")
	var res Step7Result
	o.f("每台机器每 10 毫秒只能处理 2 个请求（每秒 200 个）。")

	// A. Throughput: one group vs three.
	o.section("A. 一个 raft 组 vs 三个 raft 组")
	accounts := make([]string, 30)
	for i := range accounts {
		accounts[i] = fmt.Sprintf("户%02d", i)
	}
	measure := func(groups map[int][]string, m *msg.ShardMap) float64 {
		s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond})
		newCluster(s, groups, m, func(cfg *server.Config) { cfg.Capacity = 2 })
		var servers []string
		if m == nil {
			servers = groups[0]
		}
		pol := client.Policy{Timeout: 500 * time.Millisecond}
		setup := addClient(s, "开户", &client.Client{Servers: servers, Map: m, Policy: pol})
		for _, a := range accounts {
			setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: a, Amount: 1000})
		}
		s.RunUntil(20*time.Second, setup.Idle)
		start := s.Now()
		n := 0
		for i := 0; i < 30; i++ {
			name := fmt.Sprintf("客户%02d", i)
			c := addClient(s, name, &client.Client{Servers: servers, Map: m, Policy: pol})
			c.OnDone = func(env actor.Env, r client.Result) {
				if r.Err == nil && s.Now() < start+3*time.Second {
					n++
				}
				c.Submit(env, msg.Op{Kind: msg.OpDeposit, Account: accounts[env.Rand().Intn(len(accounts))], Amount: 1})
			}
			c.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpDeposit, Account: accounts[i], Amount: 1})
		}
		s.RunFor(3 * time.Second)
		return float64(n) / 3
	}
	res.Throughput1 = measure(map[int][]string{0: {"n1", "n2", "n3"}}, nil)
	groups, m := shardedGroups()
	res.Throughput3 = measure(groups, m)
	o.f("30 个客户不停存款。一个组：每秒 %.0f 笔（全压在一个 leader 上）。", res.Throughput1)
	o.f("按账户哈希分到 64 个槽、三个组：每秒 %.0f 笔。", res.Throughput3)

	// B. A transfer between groups, done naively.
	o.section("B. 跨组转账：先在 A 组扣钱，再去 B 组加钱")
	s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond})
	c := newCluster(s, groups, m, nil)
	pol := client.Policy{Timeout: 200 * time.Millisecond, Backoff: resilience.Backoff{Base: 10 * time.Millisecond, Max: 100 * time.Millisecond}}
	setup := addClient(s, "开户", &client.Client{Map: m, Policy: pol})
	for _, a := range accounts {
		setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: a, Amount: 1000})
	}
	s.RunUntil(20*time.Second, setup.Idle)
	before, _, _ := c.total()
	var pairs [][2]string
	for _, a := range accounts {
		for _, b := range accounts {
			if shard.GroupOf(m, a) != shard.GroupOf(m, b) && len(pairs) < 10 {
				pairs = append(pairs, [2]string{a, b})
				break
			}
		}
	}
	naive := addClient(s, "粗心客户", &client.Client{Map: m, Policy: pol})
	naive.OnDone = func(env actor.Env, r client.Result) {
		if r.Op.Kind == msg.OpWithdraw && r.Err == nil {
			s.Crash("粗心客户") // dies between the two halves
		}
	}
	naive.Submit(s.EnvOf("粗心客户"), msg.Op{Kind: msg.OpWithdraw, Account: pairs[0][0], Amount: 100})
	naive.Submit(s.EnvOf("粗心客户"), msg.Op{Kind: msg.OpDeposit, Account: pairs[0][1], Amount: 100})
	s.RunFor(2 * time.Second)
	after, _, _ := c.total()
	res.NaiveLost = before - after
	o.f("%s → %s 转 100：扣款成功后客户端崩溃，加款没发出去。全系统少了 %d 元。", pairs[0][0], pairs[0][1], res.NaiveLost)
	o.f("两个组各自都是一致的，但“两边都做或都不做”没有人保证。")

	// C. Two-phase commit between raft groups, under chaos.
	o.section("C. 两阶段提交：协调者和参与者都是 raft 组；期间丢包、宕 leader、整组宕机")
	s = sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond, DropRate: 0.03})
	c = newCluster(s, groups, m, nil)
	setup = addClient(s, "开户", &client.Client{Map: m, Policy: pol})
	for _, a := range accounts {
		setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: a, Amount: 1000})
	}
	s.RunUntil(20*time.Second, setup.Idle)
	res.Want = int64(len(accounts)) * 1000
	rc := &recorder{s: s}
	var clients []*client.Client
	bpol := pol
	bpol.Budget = 10 * time.Second
	for i := 0; i < 8; i++ {
		name := fmt.Sprintf("客户%d", i+1)
		cl := addClient(s, name, &client.Client{Map: m, Policy: bpol})
		cl.OnDone = rc.done(name)
		clients = append(clients, cl)
		for j := 0; j < 25; j++ {
			a, b := accounts[s.Rand().Intn(len(accounts))], accounts[s.Rand().Intn(len(accounts))]
			if a == b {
				continue
			}
			res.Transfers++
			cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpTransfer, Account: a, To: b, Amount: int64(1 + s.Rand().Intn(300))})
		}
	}
	start := s.Now()
	s.At(start+500*time.Millisecond, func() {
		if l := c.leader(1); l != "" {
			s.Crash(l)
			s.After(time.Second, func() { s.Restart(l) })
		}
	})
	s.At(start+2*time.Second, func() {
		for _, id := range groups[3] {
			s.Crash(id)
		}
	})
	s.At(start+3500*time.Millisecond, func() {
		for _, id := range groups[3] {
			s.Restart(id)
		}
	})
	s.RunUntil(start+60*time.Second, func() bool {
		for _, cl := range clients {
			if !cl.Idle() {
				return false
			}
		}
		return true
	})
	s.SetNetwork(time.Millisecond, 5*time.Millisecond, 0, 0)
	s.RunFor(3 * time.Second)
	res.Committed = rc.count(ok)
	res.Aborted = rc.count(failedErr(msg.ErrAborted)) + rc.count(failedErr(msg.ErrFunds))
	res.Unknown = rc.count(unknown)
	res.Total, res.LocksLeft, res.OpenTxns = c.total()
	o.f("8 个客户共 %d 笔随机转账（约三分之二跨组）。成功 %d，余额不足或中止 %d，超时 %d。",
		res.Transfers, res.Committed, res.Aborted, res.Unknown)
	o.f("0.5 秒时组 1 的 leader 宕机，2~3.5 秒组 3 整组宕机。")
	o.f("结束后全系统总额 %d（应为 %d），残留的锁 %d 个，未完成的事务 %d 个。", res.Total, res.Want, res.LocksLeft, res.OpenTxns)

	// D. The participant says no.
	nc := addClient(s, "转给不存在的人", &client.Client{Map: m, Policy: pol})
	nc.OnDone = func(env actor.Env, r client.Result) {
		if e, ok := r.Err.(msg.Error); ok {
			res.NoAccount = e
		}
	}
	ghost := "不存在"
	for i := 0; shard.GroupOf(m, ghost) == shard.GroupOf(m, accounts[0]); i++ {
		ghost = fmt.Sprintf("不存在%d", i)
	}
	nc.Submit(s.EnvOf("转给不存在的人"), msg.Op{Kind: msg.OpTransfer, Account: accounts[0], To: ghost, Amount: 10})
	s.RunUntil(s.Now()+5*time.Second, nc.Idle)
	s.RunFor(time.Second)
	t2, _, _ := c.total()
	o.f("转给另一组里不存在的账户：参与者投反对票，结果 %s，钱退回（总额仍为 %d）。", res.NoAccount, t2)

	o.conclude(
		"按账户哈希分槽、槽归组：每个组只处理自己的账户，吞吐随组数增长。",
		"跨组操作要“都做或都不做”：两阶段提交，先锁住并投票，全票同意才提交。",
		"经典 2PC 怕协调者宕机后参与者永远锁着；这里协调者和参与者都是 raft 组，决定写进日志，不会丢。",
		"代价：跨组转账要多几轮网络往返，持有锁的时间更长；能不跨组就不跨组（选好分片键）。",
	)
	switch {
	case res.Throughput3 < 2*res.Throughput1:
		return res, fmt.Errorf("step 7: three groups gave %.0f/s, one group %.0f/s", res.Throughput3, res.Throughput1)
	case res.NaiveLost != 100:
		return res, fmt.Errorf("step 7: naive transfer lost %d", res.NaiveLost)
	case res.Total != res.Want || t2 != res.Want:
		return res, fmt.Errorf("step 7: total %d / %d, want %d", res.Total, t2, res.Want)
	case res.LocksLeft != 0 || res.OpenTxns != 0:
		return res, fmt.Errorf("step 7: %d locks, %d open transfers left", res.LocksLeft, res.OpenTxns)
	case res.NoAccount != msg.ErrNoAccount:
		return res, fmt.Errorf("step 7: transfer to a missing account: %q", res.NoAccount)
	case res.Committed == 0:
		return res, fmt.Errorf("step 7: no transfer committed")
	}
	return res, nil
}
