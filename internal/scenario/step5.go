package scenario

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/ledger"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(5, "让所有机器对同一个顺序达成一致", func(w io.Writer, seed int64) error { _, err := Step5(w, seed); return err })
}

// Step5Result is what step 5 measured.
type Step5Result struct {
	Rounds, Diverged int // broadcast without agreement
	Leaders          int // leaders seen during the chaos run
	OK, Unknown      int
	Converged        bool
	MinorityOK       int // writes acknowledged by the cut-off leader
	Deposits         int64
	FinalBalance     int64
}

// bcast is a replica that applies operations in the order they arrive.
type bcast struct{ l *ledger.Ledger }

func (b *bcast) Tick(actor.Env) {}
func (b *bcast) Receive(env actor.Env, m msg.Message) {
	var op msg.Op
	json.Unmarshal(m.Body, &op)
	switch op.Kind {
	case msg.OpOpen:
		b.l.Open(op.Account, op.Amount)
	case msg.OpWithdraw:
		b.l.Withdraw(op.Account, op.Amount)
	}
}

type nobody struct{}

func (nobody) Tick(actor.Env)                 {}
func (nobody) Receive(actor.Env, msg.Message) {}

// Step5 shows that replicas must agree on one order, and that raft does.
func Step5(w io.Writer, seed int64) (Step5Result, error) {
	o := out{w}
	o.title(5, "让所有机器对同一个顺序达成一致")
	var res Step5Result

	// A. Every client sends to every replica; each applies in arrival order.
	o.section("A. 不排序：客户端把操作直接发给三台副本，各自按到达顺序执行")
	s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 10 * time.Millisecond})
	reps := map[string]*bcast{}
	for _, id := range repIDs {
		b := &bcast{l: ledger.New()}
		reps[id] = b
		s.Add(id, func() actor.Actor { return b })
	}
	s.Add("甲", func() actor.Actor { return nobody{} })
	s.Add("乙", func() actor.Actor { return nobody{} })
	send := func(from string, op msg.Op) {
		body, _ := json.Marshal(op)
		for _, id := range repIDs {
			s.EnvOf(from).Send(msg.Message{Kind: msg.KBody, To: id, Topic: "op", Body: body})
		}
	}
	res.Rounds = 20
	for i := 0; i < res.Rounds; i++ {
		acct := fmt.Sprintf("账户%02d", i)
		at := time.Duration(i) * 100 * time.Millisecond
		s.At(at, func() { send("甲", msg.Op{Kind: msg.OpOpen, Account: acct, Amount: 100}) })
		s.At(at+50*time.Millisecond, func() {
			send("甲", msg.Op{Kind: msg.OpWithdraw, Account: acct, Amount: 80})
			send("乙", msg.Op{Kind: msg.OpWithdraw, Account: acct, Amount: 30})
		})
	}
	s.RunFor(3 * time.Second)
	example := ""
	for i := 0; i < res.Rounds; i++ {
		acct := fmt.Sprintf("账户%02d", i)
		b1, _ := reps["r1"].l.Balance(acct)
		b2, _ := reps["r2"].l.Balance(acct)
		b3, _ := reps["r3"].l.Balance(acct)
		if b1 != b2 || b2 != b3 {
			res.Diverged++
			if example == "" {
				example = fmt.Sprintf("%s：r1=%d r2=%d r3=%d", acct, b1, b2, b3)
			}
		}
	}
	o.f("每轮：账户有 100，甲取 80、乙取 30，同时发出。谁先到谁成功，余额是 20 或 70。")
	o.f("%d 轮里有 %d 轮三台副本的余额不一致，例如 %s", res.Rounds, res.Diverged, example)
	o.f("同样的操作、不同的顺序，结果就不同：副本必须先对顺序达成一致。")

	// B. Raft under chaos.
	o.section("B. raft：五台机器，10 秒混沌（丢包 5%、随机宕机、随机隔离）")
	s = sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond, DropRate: 0.05})
	nodes := []string{"n1", "n2", "n3", "n4", "n5"}
	c := newCluster(s, map[int][]string{0: nodes}, nil, nil)
	accounts := []string{"张三", "李四", "王五", "赵六"}
	rc := &recorder{s: s}
	setup := addClient(s, "开户", &client.Client{Servers: nodes, Policy: client.Policy{Timeout: 100 * time.Millisecond}})
	setup.OnDone = (&recorder{s: s}).done("开户")
	for _, a := range accounts {
		setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: a, Amount: 1000})
	}
	s.RunUntil(5*time.Second, setup.Idle)
	var clients []*client.Client
	for i := 0; i < 4; i++ {
		name := fmt.Sprintf("客户%d", i+1)
		cl := addClient(s, name, &client.Client{Servers: nodes,
			Policy: client.Policy{Timeout: 100 * time.Millisecond, Budget: 5 * time.Second}})
		cl.OnDone = rc.done(name)
		clients = append(clients, cl)
		rng := s.Rand()
		for j := 0; j < 60; j++ {
			a, b := accounts[rng.Intn(4)], accounts[rng.Intn(4)]
			amt := int64(1 + rng.Intn(50))
			switch rng.Intn(3) {
			case 0:
				cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpDeposit, Account: a, Amount: amt})
			case 1:
				cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpWithdraw, Account: a, Amount: amt})
			default:
				if a != b {
					cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpTransfer, Account: a, To: b, Amount: amt})
				} else {
					cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpBalance, Account: a})
				}
			}
		}
	}
	start := s.Now()
	leaders := map[string]bool{}
	var watch func()
	watch = func() {
		if l := c.leader(0); l != "" {
			r, _ := c.srv[l].Group(0)
			leaders[fmt.Sprintf("%s@%d", l, r.Term())] = true
		}
		s.After(5*time.Millisecond, watch)
	}
	watch()
	var down []string
	for t := time.Second; t < 10*time.Second; t += time.Second {
		s.At(start+t, func() {
			for _, id := range down {
				s.Restart(id)
			}
			down = nil
			s.Heal()
			id := nodes[s.Rand().Intn(len(nodes))]
			if s.Rand().Intn(2) == 0 {
				s.Crash(id)
				down = append(down, id)
			} else {
				s.Isolate(id)
			}
		})
	}
	s.At(start+10*time.Second, func() {
		for _, id := range down {
			s.Restart(id)
		}
		down = nil
		s.Heal()
	})
	s.RunUntil(start+40*time.Second, func() bool {
		if s.Now() < start+10*time.Second {
			return false
		}
		for _, cl := range clients {
			if !cl.Idle() {
				return false
			}
		}
		return true
	})
	s.SetNetwork(time.Millisecond, 5*time.Millisecond, 0, 0)
	s.RunFor(2 * time.Second)
	res.Leaders = len(leaders)
	res.OK = rc.count(ok)
	res.Unknown = rc.count(unknown)
	res.Converged = c.converged(0)
	_, f := c.srv["n1"].Group(0)
	o.f("期间出现过 %d 任 leader；240 个操作里 %d 个得到了答复，%d 个超时（结果未知）。", res.Leaders, res.OK, res.Unknown)
	o.f("结束后五台机器都执行到了第 %d 条日志，余额：%s", f.Applied, snapshot(f))
	if res.Converged {
		o.f("五台机器的余额完全相同。")
	} else {
		o.f("五台机器的余额不同！")
	}

	// C. A leader cut off from the majority.
	o.section("C. leader 和甲一起被隔离在少数派一侧")
	s = sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond})
	c = newCluster(s, map[int][]string{0: nodes}, nil, nil)
	rc = &recorder{s: s}
	pol := client.Policy{Timeout: 100 * time.Millisecond}
	jia := addClient(s, "甲", &client.Client{Servers: nodes, Policy: pol})
	yi := addClient(s, "乙", &client.Client{Servers: nodes, Policy: pol})
	jia.OnDone, yi.OnDone = rc.done("甲"), rc.done("乙")
	jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpOpen, Account: "张三", Amount: 100})
	s.RunUntil(5*time.Second, jia.Idle)
	s.RunFor(200 * time.Millisecond)
	old := c.leader(0)
	var rest []string
	for _, n := range nodes {
		if n != old {
			rest = append(rest, n)
		}
	}
	s.Partition([]string{old, "甲"}, append(rest, "乙"))
	cut := s.Now()
	var minorityAt, newLeaderAt time.Duration
	jia.OnDone = func(env actor.Env, r client.Result) {
		rc.done("甲")(env, r)
		if r.Err == nil && s.Now() < cut+2*time.Second {
			res.MinorityOK++
		}
	}
	for i := 0; i < 5; i++ {
		jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 10})
		yi.Submit(s.EnvOf("乙"), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 100})
	}
	res.Deposits = 5*10 + 5*100
	var poll func()
	poll = func() {
		if r, _ := c.srv[old].Group(0); minorityAt == 0 && !r.IsLeader() {
			minorityAt = s.Now() - cut
		}
		if l := c.leader(0); newLeaderAt == 0 && l != "" && l != old {
			newLeaderAt = s.Now() - cut
		}
		s.After(time.Millisecond, poll)
	}
	poll()
	s.RunFor(2 * time.Second)
	yiDone := rc.count(func(r client.Result) bool { return r.Err == nil && r.Op.Kind == msg.OpDeposit && r.Op.Amount == 100 })
	o.f("隔离后 %v 多数派选出新 leader %s；旧 leader %s 在 %v 后发现联系不上多数派，自己退位。",
		newLeaderAt.Round(time.Millisecond), c.leader(0), old, minorityAt.Round(time.Millisecond))
	o.f("隔离的 2 秒内：乙的 5 笔存款成功 %d 笔；甲在少数派一侧，成功 %d 笔（写不到多数派就不能提交）。", yiDone, res.MinorityOK)
	s.Heal()
	s.RunUntil(s.Now()+20*time.Second, func() bool { return jia.Idle() && yi.Idle() })
	s.RunFor(time.Second)
	_, f = c.srv[old].Group(0)
	res.FinalBalance, _ = f.Ledger.Balance("张三")
	o.f("恢复后甲用同一个请求号重试，旧 leader 上没提交的日志被新 leader 的日志覆盖。")
	o.f("张三最终余额 %d = 100 + 甲 5×10 + 乙 5×100：每笔存款恰好一次。", res.FinalBalance)

	o.conclude(
		"副本要一致，不只要收到同样的操作，还要按同样的顺序执行：日志就是这个顺序。",
		"raft 用一个 leader 排序，日志写到多数派才算提交；任期号挡住旧 leader（第 3 步的 fencing）。",
		"新 leader 只能从日志最新的那批机器里选出，所以已提交的日志永远不会丢。",
		"被隔离在少数派的 leader 写不进任何东西：一致性的代价是少数派一侧不可用（第 6 步）。",
	)
	if res.Diverged == 0 {
		return res, fmt.Errorf("step 5: broadcast replicas never diverged")
	}
	if !res.Converged {
		return res, fmt.Errorf("step 5: raft replicas diverged")
	}
	if res.MinorityOK != 0 {
		return res, fmt.Errorf("step 5: the minority leader acknowledged %d writes", res.MinorityOK)
	}
	if res.FinalBalance != 100+res.Deposits {
		return res, fmt.Errorf("step 5: final balance %d, want %d", res.FinalBalance, 100+res.Deposits)
	}
	return res, nil
}
