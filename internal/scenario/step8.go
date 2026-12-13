package scenario

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/resilience"
	"github.com/xiaobaowan1988/distributed-system/internal/server"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(8, "一个慢节点拖垮整个系统", func(w io.Writer, seed int64) error { _, err := Step8(w, seed); return err })
}

// OverloadRun is one run of the overload experiment.
type OverloadRun struct {
	Useful   []int // per second: operations answered OK within 1s of being asked
	Offered  []int // per second: operations asked
	MaxQueue int
	Shed     int // requests refused (busy) or dropped (expired) by the server
}

// Step8Result is what step 8 measured.
type Step8Result struct {
	Naive, Defended OverloadRun
}

const overloadSeconds = 8

func overload(seed int64, defended bool) OverloadRun {
	s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 3 * time.Millisecond})
	nodes := []string{"n1", "n2", "n3"}
	c := newCluster(s, map[int][]string{0: nodes}, nil, func(cfg *server.Config) {
		cfg.Capacity = 2 // 200 requests a second
		if defended {
			cfg.DropExpired = true
			cfg.MaxQueue = 15
		}
	})
	var run OverloadRun
	run.Useful = make([]int, overloadSeconds)
	run.Offered = make([]int, overloadSeconds)
	setup := addClient(s, "开户", &client.Client{Servers: nodes})
	setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: "张三", Amount: 0})
	s.RunUntil(10*time.Second, setup.Idle)
	s.RunFor(500 * time.Millisecond)
	start := s.Now()
	asked := map[string]time.Duration{}
	pol := client.Policy{Timeout: 100 * time.Millisecond, Budget: time.Second}
	if defended {
		pol.SendBudget = true
		pol.Backoff = resilience.Backoff{Base: 20 * time.Millisecond, Max: 300 * time.Millisecond}
	}
	n := 0
	for i := 0; i < 40; i++ {
		name := fmt.Sprintf("客户%02d", i)
		p := pol
		if defended {
			p.RetryBudget = &resilience.RetryBudget{Ratio: 0.2, MinPerSecond: 1, Window: time.Second}
		}
		cl := addClient(s, name, &client.Client{Servers: nodes, Policy: p})
		cl.OnDone = func(env actor.Env, r client.Result) {
			at := asked[r.Op.Key]
			if r.Err == nil && s.Now()-at <= time.Second {
				if sec := int((at - start) / time.Second); sec < overloadSeconds {
					run.Useful[sec]++
				}
			}
		}
		// Open loop: a new deposit every 250ms whatever happened to the
		// last one (users do not wait for each other).
		var ask func()
		ask = func() {
			if s.Now() >= start+overloadSeconds*time.Second {
				return
			}
			n++
			id := strconv.Itoa(n)
			asked[id] = s.Now()
			run.Offered[int((s.Now()-start)/time.Second)]++
			cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 1, Key: id})
			s.After(250*time.Millisecond, ask)
		}
		s.At(start+time.Duration(i)*250*time.Millisecond/40, ask)
	}
	// The leader slows down to half speed between 1s and 2s.
	var leader string
	s.At(start+time.Second, func() {
		leader = c.leader(0)
		c.srv[leader].SetCapacity(1)
	})
	s.At(start+2*time.Second, func() { c.srv[leader].SetCapacity(2) })
	var poll func()
	poll = func() {
		for _, id := range nodes {
			run.MaxQueue = max(run.MaxQueue, c.srv[id].QueueLen())
		}
		s.After(10*time.Millisecond, poll)
	}
	poll()
	s.RunFor(overloadSeconds * time.Second)
	for _, id := range nodes {
		st := c.srv[id].Stats
		run.Shed += st.Busy + st.Expired
	}
	return run
}

func joinInts(xs []int) string {
	var b []string
	for _, x := range xs {
		b = append(b, fmt.Sprintf("%3d", x))
	}
	return strings.Join(b, " ")
}

// Step8 shows a retry storm keeping a briefly slow system down, and the
// defences that let it recover.
func Step8(w io.Writer, seed int64) (Step8Result, error) {
	o := out{w}
	o.title(8, "一个慢节点拖垮整个系统")
	var res Step8Result
	o.f("leader 每秒能处理 200 个请求；40 个用户每人每 250 毫秒存一笔（每秒 160 笔，负载 80%%）。")
	o.f("第 1 秒到第 2 秒之间 leader 变慢一半（比如磁盘抖动），之后恢复。客户端超时 100 毫秒。")

	o.section("A. 天真的客户端：超时就立刻重试，服务端来者不拒")
	res.Naive = overload(seed, false)
	o.f("每秒请求数：  %s", joinInts(res.Naive.Offered))
	o.f("每秒有效完成：%s   （1 秒内成功答复的才算）", joinInts(res.Naive.Useful))
	o.f("服务端队列最长 %d。", res.Naive.MaxQueue)
	o.f("慢了 1 秒，之后却再也没恢复：队列一长，请求排队超过 100 毫秒，客户端超时重发，")
	o.f("服务端还在处理早已没人等的旧请求，新来的重发又排在后面——负载翻倍，队列只增不减。")

	o.section("B. 退避 + 重试预算 + 截止时间 + 有界队列")
	res.Defended = overload(seed, true)
	o.f("每秒请求数：  %s", joinInts(res.Defended.Offered))
	o.f("每秒有效完成：%s", joinInts(res.Defended.Useful))
	o.f("服务端队列最长 %d，拒绝或丢弃了 %d 个请求。", res.Defended.MaxQueue, res.Defended.Shed)
	o.f("客户端：重试前随机等待（指数退避加抖动），重试次数不超过请求数的 20%%。")
	o.f("服务端：队列满了立刻回 busy；请求带着剩余时间，排队超时的直接丢掉，不浪费处理能力。")

	o.conclude(
		"过载的系统里，重试会放大负载；短暂的变慢会变成永久的瘫痪（亚稳态故障）。",
		"客户端：指数退避加随机抖动、重试预算、整体截止时间；必要时用熔断器快速失败。",
		"服务端：有界队列、按截止时间丢弃无人等待的工作、尽早拒绝（busy 比超时便宜得多）。",
		"拒绝一部分请求，是为了让剩下的请求能成功：保护有效吞吐，而不是保护请求数。",
	)
	tail := func(r OverloadRun) int { return r.Useful[overloadSeconds-1] + r.Useful[overloadSeconds-2] }
	if tail(res.Naive)*2 > tail(res.Defended) {
		return res, fmt.Errorf("step 8: naive tail %v, defended %v", res.Naive.Useful, res.Defended.Useful)
	}
	if tail(res.Defended) < 2*140 {
		return res, fmt.Errorf("step 8: defended did not recover: %v", res.Defended.Useful)
	}
	return res, nil
}
