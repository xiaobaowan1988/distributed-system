package scenario

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/clock"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(4, "每台机器都有自己的时钟", func(w io.Writer, seed int64) error { _, err := Step4(w, seed); return err })
}

// Step4Result is what step 4 measured.
type Step4Result struct {
	LWWWallWinner, LWWHLCWinner string
	WallOrder, LamportOrder     []string
	VectorRelation              clock.Ordering
	// Time both holders believed they held the lease.
	OverlapWallJump, OverlapSlowClock, OverlapWithMargin time.Duration
}

// Step4 shows timestamps from different clocks misordering events, the
// logical clocks that fix it, and leases broken by clock jumps and drift.
func Step4(w io.Writer, seed int64) (Step4Result, error) {
	o := out{w}
	o.title(4, "每台机器都有自己的时钟")
	var res Step4Result
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	o.section("问题一：按时间戳决定谁赢（时间戳大的赢）")
	o.f("节点 X 的时钟快 2 秒，Y 是准的。张三 10:00:00 在 X 改昵称为“小张”，10:00:01 在 Y 改为“张老三”。")
	type write struct {
		val string
		ts  clock.Timestamp
	}
	wx := write{"小张", clock.Timestamp{Wall: t0.Add(2 * time.Second).UnixNano()}}
	wy := write{"张老三", clock.Timestamp{Wall: t0.Add(1 * time.Second).UnixNano()}}
	lww := func(a, b write) string {
		if b.ts.Less(a.ts) {
			return a.val
		}
		return b.val
	}
	res.LWWWallWinner = lww(wx, wy)
	o.f("  按墙上时钟：X 记 %s，Y 记 %s → “%s”胜出，后改的被悄悄丢掉。", wx.ts, wy.ts, res.LWWWallWinner)
	var hx, hy clock.HLC
	wx.ts = hx.Now(t0.Add(2 * time.Second))
	// The client carries the timestamp it got from X to Y.
	wy.ts = hy.Update(t0.Add(1*time.Second), wx.ts)
	res.LWWHLCWinner = lww(wx, wy)
	o.f("  混合逻辑时钟（HLC），客户端把上次拿到的时间戳带给 Y：X 记 %s，Y 记 %s → “%s”胜出。", wx.ts, wy.ts, res.LWWHLCWinner)

	o.section("问题二：因果顺序被打乱")
	o.f("Y 的时钟慢 2 秒。李四在 X 上发帖，张三在 Y 上看到后回复。")
	type post struct {
		who, text string
		wall      time.Time
		lamport   uint64
	}
	var lx, ly clock.Lamport
	for i := 0; i < 4; i++ {
		lx.Tick() // X has done more work
	}
	q := post{"李四", "谁借我 30 元？", t0, lx.Tick()}
	ly.Observe(q.lamport) // Y receives the post
	a := post{"张三", "我借你", t0.Add(time.Second - 2*time.Second), ly.Tick()}
	posts := []post{q, a}
	sort.Slice(posts, func(i, j int) bool { return posts[i].wall.Before(posts[j].wall) })
	for _, p := range posts {
		res.WallOrder = append(res.WallOrder, p.who)
	}
	sort.Slice(posts, func(i, j int) bool { return posts[i].lamport < posts[j].lamport })
	for _, p := range posts {
		res.LamportOrder = append(res.LamportOrder, p.who)
	}
	o.f("  按墙上时钟排序：%s（回答跑到了问题前面）。", plural(res.WallOrder))
	o.f("  按 Lamport 时钟排序（提问 %d，回复 %d）：%s。", q.lamport, a.lamport, plural(res.LamportOrder))

	o.section("问题三：两次修改互不知情，该怎么办")
	vx, vy := clock.Vector{}, clock.Vector{}
	vx.Tick("X")
	vy.Tick("Y")
	res.VectorRelation = vx.Compare(vy)
	o.f("  X 上的修改 %s，Y 上的修改 %s：向量时钟判断为“%s”。", vx, vy, res.VectorRelation)
	o.f("  发现并发冲突后两个值都保留，交给用户或业务合并（第 6 步），而不是靠时间戳丢掉一个。")

	o.section("问题四：租约依赖时钟")
	o.f("租约服务 G 把 1 秒的租约给 H，到期后再给 K。H 必须在 G 给 K 之前停手。")
	overlap := func(mode holdMode, change func(s *sim.Sim)) time.Duration {
		s := sim.New(sim.Config{Seed: seed})
		var hStart, hEnd, kStart time.Duration = -1, -1, -1
		s.Add("G", func() actor.Actor { return &grantor{dur: time.Second} })
		s.Add("H", func() actor.Actor {
			return &holder{mode: mode, once: true, onHold: func(on bool) {
				if on {
					hStart = s.Now()
				} else {
					hEnd = s.Now()
				}
			}}
		})
		s.At(100*time.Millisecond, func() {
			s.Add("K", func() actor.Actor {
				return &holder{mode: mode, onHold: func(on bool) {
					if on && kStart < 0 {
						kStart = s.Now()
					}
				}}
			})
		})
		if change != nil {
			change(s)
		}
		s.RunFor(3 * time.Second)
		if hStart < 0 || kStart < 0 {
			return 0
		}
		if hEnd < 0 {
			hEnd = s.Now()
		}
		return max(0, hEnd-kStart)
	}
	res.OverlapWallJump = overlap(holdWall, func(s *sim.Sim) {
		s.At(600*time.Millisecond, func() { s.JumpWall("H", -500*time.Millisecond) })
	})
	o.f("  H 用墙上时钟算到期，0.6 秒时它的时钟被校准往回拨了 0.5 秒：H 和 K 同时持有租约 %v。", res.OverlapWallJump.Round(time.Millisecond))
	slow := func(s *sim.Sim) { s.SetClockRate("H", 0.8) }
	res.OverlapSlowClock = overlap(holdMono, slow)
	o.f("  改用单调时钟（不会回拨），但 H 的时钟比 G 慢 20%%：重叠 %v。", res.OverlapSlowClock.Round(time.Millisecond))
	res.OverlapWithMargin = overlap(holdMonoMargin, slow)
	o.f("  单调时钟 + 从请求发出时开始计时 + 预留 25%% 的时钟误差：重叠 %v。", res.OverlapWithMargin)

	o.conclude(
		"不同机器的时钟会走偏、会跳：用时间戳决定谁先谁后，会悄悄丢数据、打乱因果。",
		"判断先后用逻辑时钟（Lamport / HLC）；要发现并发冲突用向量时钟。",
		"计时（超时、租约）用单调时钟，并预留时钟误差：误差超出预留，租约就不安全（第 9 步会测出来）。",
	)
	if res.LWWHLCWinner != "张老三" || res.LamportOrder[0] != "李四" || res.VectorRelation != clock.Concurrent || res.OverlapWithMargin != 0 {
		return res, fmt.Errorf("logical clocks or lease margin did not hold: %+v", res)
	}
	return res, nil
}

type holdMode int

const (
	holdWall       holdMode = iota // expiry by the wall clock
	holdMono                       // monotonic clock, counted from the grant
	holdMonoMargin                 // monotonic, from the request, minus drift
)

// grantor hands out one lease at a time.
type grantor struct {
	dur   time.Duration
	until time.Duration
	held  bool
}

func (g *grantor) Tick(actor.Env) {}

func (g *grantor) Receive(env actor.Env, m msg.Message) {
	if m.Topic != "lease.req" {
		return
	}
	if g.held && env.Now() < g.until {
		return
	}
	g.held, g.until = true, env.Now()+g.dur
	data, _ := json.Marshal(g.dur)
	env.Send(msg.Message{Kind: msg.KBody, To: m.From, Topic: "lease.grant", Body: data})
}

// holder asks for the lease and believes it holds it until it expires.
type holder struct {
	mode    holdMode
	once    bool // ask only once
	asked   bool
	reqMono time.Duration
	holding bool
	done    bool
	expMono time.Duration
	expWall time.Time
	onHold  func(on bool)
}

func (h *holder) Tick(env actor.Env) {
	if h.holding {
		expired := false
		switch h.mode {
		case holdWall:
			expired = !env.Wall().Before(h.expWall)
		default:
			expired = env.Now() >= h.expMono
		}
		if expired {
			h.holding = false
			h.onHold(false)
			if h.once {
				h.done = true
			}
		}
		return
	}
	if h.done || (h.once && h.asked) {
		return
	}
	h.asked, h.reqMono = true, env.Now()
	env.Send(msg.Message{Kind: msg.KBody, To: "G", Topic: "lease.req"})
}

func (h *holder) Receive(env actor.Env, m msg.Message) {
	if m.Topic != "lease.grant" || h.holding || h.done {
		return
	}
	var dur time.Duration
	json.Unmarshal(m.Body, &dur)
	switch h.mode {
	case holdWall:
		h.expWall = env.Wall().Add(dur)
	case holdMono:
		h.expMono = env.Now() + dur
	case holdMonoMargin:
		h.expMono = clock.Lease{Requested: h.reqMono, Duration: dur, MaxDrift: 0.25}.Expiry()
	}
	h.holding = true
	h.onHold(true)
	if !h.once {
		h.asked = false
	}
}
