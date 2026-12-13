package scenario

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/check"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/obs"
	"github.com/xiaobaowan1988/distributed-system/internal/resilience"
	"github.com/xiaobaowan1988/distributed-system/internal/server"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(9, "怎么知道它是对的", func(w io.Writer, seed int64) error { _, err := Step9(w, seed); return err })
}

// Step9Result is what step 9 measured.
type Step9Result struct {
	ChaosOps        int
	ChaosOK         bool
	Unsafe, Lease   bool // linearizable? (they should not be)
	ReadIndex       bool
	UnsafeExample   string
	LeaseExample    string
	SlowestTrace    string
	P50, P99        time.Duration
	Timeouts, Moved int
}

// history turns client results into a history for the checker.
func history(rc *recorder) []check.Op {
	var h []check.Op
	for _, t := range rc.results {
		k := t.r.Op.Kind
		if k != msg.OpDeposit && k != msg.OpWithdraw && k != msg.OpBalance {
			continue
		}
		o := check.Op{Client: t.client, Kind: k, Account: t.r.Op.Account, Amount: t.r.Op.Amount,
			Call: t.start, Return: t.end, OK: t.r.Err == nil, Unknown: t.r.Unknown()}
		if e, ok := t.r.Err.(msg.Error); ok {
			o.Err = e
			if e == msg.ErrSessionExpired {
				o.Unknown = true
			}
		}
		if t.r.Resp != nil {
			o.Balance = t.r.Resp.Balance
		}
		h = append(h, o)
	}
	return h
}

// staleRead finds a read that returned less than a deposit had already
// returned before the read began (deposits only: balances only grow).
func staleRead(h []check.Op) string {
	for _, r := range h {
		if r.Kind != msg.OpBalance || !r.OK {
			continue
		}
		for _, d := range h {
			if d.Kind == msg.OpDeposit && d.OK && d.Return < r.Call && d.Balance > r.Balance {
				return fmt.Sprintf("%s 在 %v 已确认存款后余额是 %d；%s 在 %v 开始读，却读到 %d",
					d.Client, d.Return.Round(time.Millisecond), d.Balance, r.Client, r.Call.Round(time.Millisecond), r.Balance)
			}
		}
	}
	return ""
}

func allLinearizable(rs []check.Result) bool {
	for _, r := range rs {
		if !r.Linearizable {
			return false
		}
	}
	return true
}

// staleRun cuts the leader off together with a reader, slows the leader's
// clock, and lets a writer on the other side deposit.
func staleRun(seed int64, mode string) (bool, string) {
	s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 3 * time.Millisecond})
	nodes := []string{"n1", "n2", "n3"}
	c := newCluster(s, map[int][]string{0: nodes}, nil, func(cfg *server.Config) {
		cfg.MaxDrift = 0.05 // the assumption: clocks are at most 5% off
		cfg.UnsafeReads = mode == "unsafe"
	})
	rc := &recorder{s: s}
	read := msg.ReadLinearizable
	if mode == "lease" {
		read = msg.ReadLease
	}
	pol := client.Policy{Timeout: 100 * time.Millisecond, Budget: 300 * time.Millisecond, Read: read}
	jia := addClient(s, "甲", &client.Client{Servers: nodes, Policy: pol})
	wpol := pol
	wpol.Timeout = 30 * time.Millisecond
	yi := addClient(s, "乙", &client.Client{Servers: nodes, Policy: wpol})
	yi.Submit(s.EnvOf("乙"), msg.Op{Kind: msg.OpOpen, Account: "张三", Amount: 100})
	s.RunUntil(5*time.Second, yi.Idle)
	jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpBalance, Account: "张三"})
	s.RunUntil(s.Now()+time.Second, jia.Idle)
	s.RunFor(100 * time.Millisecond)
	jia.OnDone, yi.OnDone = rc.done("甲"), rc.done("乙")
	old := c.leader(0)
	var rest []string
	for _, n := range nodes {
		if n != old {
			rest = append(rest, n)
		}
	}
	// The leader's clock slows to 20% (a VM paused by its host, a broken
	// clock source): more than the 5% the system assumes.
	s.SetClockRate(old, 0.2)
	s.Partition([]string{old, "甲"}, append(rest, "乙"))
	end := s.Now() + 1500*time.Millisecond
	var loop func(cl *client.Client, name string, op msg.Op)
	loop = func(cl *client.Client, name string, op msg.Op) {
		if s.Now() >= end {
			return
		}
		if cl.Idle() {
			cl.Submit(s.EnvOf(name), op)
		}
		s.After(5*time.Millisecond, func() { loop(cl, name, op) })
	}
	loop(jia, "甲", msg.Op{Kind: msg.OpBalance, Account: "张三"})
	loop(yi, "乙", msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 10})
	s.RunFor(1500 * time.Millisecond)
	s.Heal()
	s.RunFor(time.Second)
	h := history(rc)
	return allLinearizable(check.Check(h, map[string]int64{"张三": 100})), staleRead(h)
}

// Step9 checks the system with a linearizability checker and shows how
// traces and metrics explain a slow request.
func Step9(w io.Writer, seed int64) (Step9Result, error) {
	o := out{w}
	o.title(9, "怎么知道它是对的")
	var res Step9Result

	// A. Chaos plus a checker.
	o.section("A. 混沌测试 + 线性一致性检查")
	s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond, DropRate: 0.05})
	nodes := []string{"n1", "n2", "n3", "n4", "n5"}
	newCluster(s, map[int][]string{0: nodes}, nil, nil)
	rc := &recorder{s: s}
	pol := client.Policy{Timeout: 50 * time.Millisecond, Budget: time.Second,
		Backoff: resilience.Backoff{Base: 5 * time.Millisecond, Max: 50 * time.Millisecond}}
	setup := addClient(s, "开户", &client.Client{Servers: nodes, Policy: pol})
	accounts := []string{"张三", "李四"}
	for _, a := range accounts {
		setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: a, Amount: 100})
	}
	s.RunUntil(10*time.Second, setup.Idle)
	start := s.Now()
	var clients []*client.Client
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("客户%d", i+1)
		cl := addClient(s, name, &client.Client{Servers: nodes, Policy: pol})
		cl.OnDone = rc.done(name)
		clients = append(clients, cl)
		acct := accounts[i%2]
		for j := 0; j < 25; j++ {
			op := msg.Op{Account: acct, Amount: int64(1 + s.Rand().Intn(40))}
			op.Kind = []msg.OpKind{msg.OpDeposit, msg.OpWithdraw, msg.OpBalance}[s.Rand().Intn(3)]
			cl.Submit(s.EnvOf(name), op)
		}
	}
	var down string
	for t := 300 * time.Millisecond; t < 3*time.Second; t += 300 * time.Millisecond {
		s.At(start+t, func() {
			if down != "" {
				s.Restart(down)
				down = ""
			}
			s.Heal()
			id := nodes[s.Rand().Intn(len(nodes))]
			switch s.Rand().Intn(3) {
			case 0:
				s.Crash(id)
				down = id
			case 1:
				s.Isolate(id)
			default:
				s.Partition(nodes[:2], nodes[2:])
			}
		})
	}
	s.At(start+3*time.Second, func() {
		if down != "" {
			s.Restart(down)
		}
		s.Heal()
	})
	s.RunUntil(start+60*time.Second, func() bool {
		for _, cl := range clients {
			if !cl.Idle() {
				return false
			}
		}
		return s.Now() > start+3*time.Second
	})
	h := history(rc)
	res.ChaosOps = len(h)
	verdict := check.Check(h, map[string]int64{"张三": 100, "李四": 100})
	res.ChaosOK = allLinearizable(verdict)
	unk, retried := 0, 0
	for _, op := range h {
		if op.Unknown {
			unk++
		}
	}
	for _, t := range rc.results {
		if t.r.Attempts > 1 {
			retried++
		}
	}
	o.f("6 个客户对两个账户并发存、取、查共 %d 次，期间每 0.3 秒随机宕机、隔离或分区，丢包 5%%。", res.ChaosOps)
	o.f("%d 次操作重试过（同一个请求号，第 1 步）；%d 次最终超时，结果未知——可能执行了也可能没有，检查器两种都试。", retried, unk)
	o.f("检查器为每个操作在“调用”和“返回”之间找一个时刻，看能否排成一个单机顺序、")
	o.f("且每个操作的返回值都对得上：%s。", map[bool]string{true: "能，历史是线性一致的", false: "不能！"}[res.ChaosOK])

	// B. Two read shortcuts that look fine in normal tests.
	o.section("B. 两个平时测不出来的读 bug")
	o.f("leader 和读者甲被隔离到一边，同时 leader 的时钟慢到 20%%（系统假设误差不超过 5%%）；")
	o.f("另一边选出新 leader，乙不停存钱。")
	res.Unsafe, res.UnsafeExample = staleRun(seed, "unsafe")
	res.Lease, res.LeaseExample = staleRun(seed, "lease")
	res.ReadIndex, _ = staleRun(seed, "readindex")
	show := func(name string, lin bool, ex string) {
		if lin {
			o.f("%s：检查通过。", name)
			return
		}
		o.f("%s：检查失败。%s。", name, ex)
	}
	show("1) leader 直接读本地（“我是 leader，所以我的数据最新”）", res.Unsafe, res.UnsafeExample)
	show("2) 租约读（第 4 步的租约，但时钟误差超出了假设）", res.Lease, res.LeaseExample)
	show("3) ReadIndex（读之前向多数派确认自己仍是 leader）", res.ReadIndex, "")
	o.f("旧 leader 不知道自己已被取代；它的租约按自己的慢时钟还没到期。单看每个答复都“合理”，")
	o.f("只有把整段历史放在一起，才看出读到了已被覆盖的值。")

	// C. Traces and metrics.
	o.section("C. 一个请求为什么慢：trace 和指标")
	s = sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond})
	tr := obs.NewTracer(s.Now)
	mt := obs.NewMetrics()
	c := newCluster(s, map[int][]string{0: {"n1", "n2", "n3"}}, nil, func(cfg *server.Config) {
		cfg.Tracer, cfg.Metrics = tr, mt
	})
	pol = client.Policy{Timeout: 100 * time.Millisecond}
	setup = addClient(s, "开户", &client.Client{Servers: c.ids, Policy: pol})
	setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: "张三", Amount: 100})
	s.RunUntil(5*time.Second, setup.Idle)
	clients = nil
	slowest, slowestD := "", time.Duration(0)
	for i := 0; i < 5; i++ {
		name := fmt.Sprintf("客户%d", i+1)
		cl := addClient(s, name, &client.Client{Servers: c.ids, Policy: pol, Tracer: tr, Metrics: mt})
		cl.OnDone = func(_ actor.Env, r client.Result) {
			if d := r.End - r.Start; d > slowestD {
				slowest, slowestD = fmt.Sprintf("%s#%d", name, r.Seq), d
			}
		}
		clients = append(clients, cl)
		for j := 0; j < 20; j++ {
			cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 1})
		}
	}
	leader := c.leader(0)
	s.After(30*time.Millisecond, func() {
		s.Crash(leader)
		s.After(time.Second, func() { s.Restart(leader) })
	})
	s.RunUntil(s.Now()+30*time.Second, func() bool {
		for _, cl := range clients {
			if !cl.Idle() {
				return false
			}
		}
		return true
	})
	res.P50, res.P99 = mt.Quantile("client.latency", 0.5), mt.Quantile("client.latency", 0.99)
	res.Timeouts = mt.Count("client.timeouts")
	o.f("5 个客户各存 20 笔；开始 30 毫秒后 leader %s 宕机。指标：", leader)
	for _, l := range strings.Split(strings.TrimRight(mt.String(), "\n"), "\n") {
		o.f("%s", l)
	}
	o.f("平均值看起来还行，p99 才暴露出那几个慢请求。最慢的一个（%v）的 trace：", slowestD.Round(time.Millisecond))
	var buf bytes.Buffer
	tr.Print(&buf, slowest)
	res.SlowestTrace = buf.String()
	fmt.Fprint(w, res.SlowestTrace)

	o.conclude(
		"分布式系统的 bug 藏在“组合”里：每个答复单看都合理，整段历史却不可能。用线性一致性检查器检查历史。",
		"测试要在可重放的确定性模拟里跑：同一个种子，同样的网络、时钟、宕机，失败可以一模一样地重现。",
		"故障注入要包括时钟：租约、超时、过期都依赖“时间流速差不多”这个假设。",
		"线上靠 trace 和分布指标（p99 而不是平均值）回答“哪一步慢了、为什么”。",
	)
	switch {
	case !res.ChaosOK:
		return res, fmt.Errorf("step 9: the chaos history is not linearizable")
	case !res.ReadIndex:
		return res, fmt.Errorf("step 9: ReadIndex reads are not linearizable")
	case res.Unsafe || res.Lease:
		return res, fmt.Errorf("step 9: the checker missed a stale read (unsafe %v, lease %v)", res.Unsafe, res.Lease)
	case res.Timeouts == 0 || res.SlowestTrace == "":
		return res, fmt.Errorf("step 9: no trace of the slow request")
	}
	return res, nil
}
