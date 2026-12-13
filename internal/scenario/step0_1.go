package scenario

import (
	"fmt"
	"io"
	"math/rand"
	"sync"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/ledger"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/session"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(0, "一台机器，一切都很简单", func(w io.Writer, seed int64) error { _, err := Step0(w, seed); return err })
	register(1, "请求发出去，没有回音", func(w io.Writer, seed int64) error { _, err := Step1(w, seed); return err })
}

// Step0Result is what step 0 measured.
type Step0Result struct {
	Transfers   int
	Before      int64
	After       int64
	FailedFunds int
}

// Step0 runs concurrent transfers on the single-machine service: one lock
// orders them, so money is neither created nor lost.
func Step0(w io.Writer, seed int64) (Step0Result, error) {
	o := out{w}
	o.title(0, "一台机器，一切都很简单")
	svc := ledger.NewService()
	accts := []string{"张三", "李四", "王五", "赵六"}
	for _, a := range accts {
		svc.Open(a, 1000)
	}
	res := Step0Result{Before: svc.Total()}
	o.f("4 个账户各 1000 元，总额 %d。8 个线程同时做 1000 笔随机转账，每笔都先加锁。", res.Before)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed + int64(g)))
			for i := 0; i < 125; i++ {
				from, to := accts[rng.Intn(4)], accts[rng.Intn(4)]
				if from == to {
					to = accts[(rng.Intn(3)+1+indexOf(accts, from))%4]
				}
				err := svc.Transfer(from, to, int64(rng.Intn(300)+1))
				mu.Lock()
				res.Transfers++
				if err == msg.ErrFunds {
					res.FailedFunds++
				}
				mu.Unlock()
			}
		}(g)
	}
	wg.Wait()
	res.After = svc.Total()
	o.f("完成 %d 笔（其中 %d 笔因余额不足被拒绝），总额仍是 %d。", res.Transfers, res.FailedFunds, res.After)
	o.conclude(
		"结果是确定的：每次调用要么返回，要么程序崩溃。",
		"读到的就是最新的：只有一份数据。",
		"知道谁还活着：程序要么整个在跑，要么整个停了。",
		"只有一个时钟，谁先谁后一清二楚。",
		"一把锁就让并发转账排好了队。",
		"这五个保证都来自共用一块内存；换成网络，它们会在第 1、2、3、4、7 步依次丢掉。",
	)
	if res.After != res.Before {
		return res, fmt.Errorf("total changed: %d -> %d", res.Before, res.After)
	}
	return res, nil
}

func indexOf(xs []string, x string) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

// single is the account service on one machine, reached over the network.
type single struct {
	l     *ledger.Ledger
	sess  *session.Table
	dedup bool
	execs int // requests executed
}

func (s *single) Tick(actor.Env) {}

func (s *single) Receive(env actor.Env, m msg.Message) {
	if m.Kind != msg.KRequest {
		return
	}
	req := m.Req
	if s.dedup {
		st, cached := s.sess.Check(req.Client, req.Seq, req.Age)
		switch st {
		case session.Duplicate:
			env.Send(msg.Message{Kind: msg.KResponse, To: m.From, Resp: cached})
			return
		case session.Stale:
			return
		case session.Expired:
			env.Send(msg.Message{Kind: msg.KResponse, To: m.From, Resp: &msg.Response{Client: req.Client, Seq: req.Seq, Err: msg.ErrSessionExpired}})
			return
		}
	}
	resp := msg.Response{Client: req.Client, Seq: req.Seq}
	var err error
	switch req.Op.Kind {
	case msg.OpWithdraw:
		resp.Balance, err = s.l.Withdraw(req.Op.Account, req.Op.Amount)
		s.execs++
	case msg.OpBalance:
		resp.Balance, err = s.l.Balance(req.Op.Account)
	default:
		err = msg.ErrBadRequest
	}
	if err != nil {
		resp.Err = err.(msg.Error)
	}
	if s.dedup {
		s.sess.Record(req.Client, req.Seq, resp, env.Wall())
	}
	env.Send(msg.Message{Kind: msg.KResponse, To: m.From, Resp: &resp})
}

// Step1Run is one run of step 1.
type Step1Run struct {
	Name                string
	OK, Unknown, Failed int
	Executed            int   // withdrawals the server executed
	Balance             int64 // final balance
}

// Step1Result is what step 1 measured.
type Step1Result struct {
	Ops  int
	Runs []Step1Run
}

// Step1 sends 50 withdrawals of 10 over a network that loses 20% of
// messages, three ways: no retry, retry as a new request, retry with the
// same request id.
func Step1(w io.Writer, seed int64) (Step1Result, error) {
	o := out{w}
	o.title(1, "请求发出去，没有回音")
	const ops, amount, initial = 50, 10, 1000
	res := Step1Result{Ops: ops}
	o.f("张三有 %d 元。客户端依次发 %d 笔“取 %d 元”，网络随机丢掉 20%% 的消息（请求和回复都可能丢）。", initial, ops, amount)
	o.f("正确结果应是余额 %d。", initial-ops*amount)
	run := func(name string, mode client.RetryMode, dedup bool) Step1Run {
		s := sim.New(sim.Config{Seed: seed, DropRate: 0.2})
		srv := &single{l: ledger.New(), sess: session.New(time.Hour), dedup: dedup}
		srv.l.Open("张三", initial)
		s.Add("server", func() actor.Actor { return srv })
		rc := &recorder{s: s}
		c := addClient(s, "client", &client.Client{Servers: []string{"server"},
			Policy: client.Policy{Timeout: 50 * time.Millisecond, Retry: mode}})
		c.OnDone = rc.done("client")
		for i := 0; i < ops; i++ {
			c.Submit(s.EnvOf("client"), msg.Op{Kind: msg.OpWithdraw, Account: "张三", Amount: amount})
		}
		s.RunUntil(time.Minute, c.Idle)
		b, _ := srv.l.Balance("张三")
		return Step1Run{Name: name, OK: rc.count(ok), Unknown: rc.count(unknown),
			Failed: len(rc.results) - rc.count(ok) - rc.count(unknown), Executed: srv.execs, Balance: b}
	}
	show := func(r Step1Run) {
		o.f("  成功 %d，不知道结果 %d，失败 %d；服务端实际执行了 %d 次；最终余额 %d。", r.OK, r.Unknown, r.Failed, r.Executed, r.Balance)
	}

	o.section("做法一：超时就放弃，不重试")
	r := run("no-retry", client.NoRetry, false)
	res.Runs = append(res.Runs, r)
	show(r)
	o.f("  %d 笔“不知道结果”里，有 %d 笔其实执行了（回复丢了），%d 笔没执行（请求丢了）。客户端分不清。",
		r.Unknown, r.Executed-r.OK, r.Unknown-(r.Executed-r.OK))

	o.section("做法二：超时就重发，每次都当成新请求")
	r = run("retry-new-id", client.RetryNewID, true)
	res.Runs = append(res.Runs, r)
	show(r)
	o.f("  客户端以为只取了 %d 笔，服务端却执行了 %d 次：回复丢失的那些被重复扣款，多扣了 %d 元。",
		r.OK, r.Executed, (int64(initial-ops*amount) - r.Balance))

	o.section("做法三：超时就重发，带同一个请求编号，服务端去重")
	r = run("retry-same-id", client.RetrySameID, true)
	res.Runs = append(res.Runs, r)
	show(r)
	o.f("  重复的请求被认出来，直接返回上次的结果：每笔恰好执行一次。")

	o.conclude(
		"网络调用有三种结局：成功、失败、不知道。超时只说明没收到回复。",
		"不重试会丢操作，盲目重试会重复执行。",
		"给请求编号、服务端记住执行过的编号（幂等），重试才安全。",
		"去重表本身也要复制（第 5 步），否则换了主机就忘了哪些执行过。",
	)
	last := res.Runs[2]
	if last.Balance != initial-ops*amount || last.OK != ops {
		return res, fmt.Errorf("same-id retries: balance %d, ok %d", last.Balance, last.OK)
	}
	return res, nil
}
