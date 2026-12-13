package scenario

import (
	"fmt"
	"io"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/ledger"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/replication"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(2, "机器坏了，于是多存几份", func(w io.Writer, seed int64) error { _, err := Step2(w, seed); return err })
	register(3, "主机没响应了，换谁当主机", func(w io.Writer, seed int64) error { _, err := Step3(w, seed); return err })
}

var repIDs = []string{"r1", "r2", "r3"}

func repCluster(s *sim.Sim, cfg replication.Config) map[string]*replication.Replica {
	cfg.Peers, cfg.InitialPrimary = repIDs, "r1"
	out := map[string]*replication.Replica{}
	for _, id := range repIDs {
		r := replication.New(id, cfg)
		out[id] = r
		s.Add(id, func() actor.Actor { return r })
	}
	return out
}

func openZhang(amount int64) func(l *ledger.Ledger) {
	return func(l *ledger.Ledger) { l.Open("张三", amount) }
}

// Step2Result is what step 2 measured.
type Step2Result struct {
	StaleReads, StaleReadsRYW int // reads older than the client's own write
	Reads                     int
	LostAsync, LostQuorum     int // acknowledged writes lost on failover
	AckedAsync, AckedQuorum   int
	SyncOK, QuorumOK          int // writes that succeeded with one backup down
	Writes                    int
}

// Step2 shows what replication modes cost: stale reads, lost writes,
// writes stuck behind a dead backup.
func Step2(w io.Writer, seed int64) (Step2Result, error) {
	o := out{w}
	o.title(2, "机器坏了，于是多存几份")
	var res Step2Result
	o.f("三台机器 r1（主）、r2、r3 各存一份余额。网络单程延迟 5~30 毫秒。")

	// A. Stale reads.
	stale := func(ryw bool) (int, int) {
		s := sim.New(sim.Config{Seed: seed, MinLatency: 5 * time.Millisecond, MaxLatency: 30 * time.Millisecond})
		repCluster(s, replication.Config{Mode: replication.Async, Setup: openZhang(100)})
		expect, staleN, reads := int64(100), 0, 0
		c := addClient(s, "张三", &client.Client{Servers: repIDs,
			Policy: client.Policy{Read: msg.ReadStale, ReadYourWrites: ryw, Timeout: 200 * time.Millisecond}})
		c.OnDone = func(env actor.Env, r client.Result) {
			if r.Err != nil {
				return
			}
			if r.Op.Kind == msg.OpDeposit {
				expect = r.Resp.Balance
			} else {
				reads++
				if r.Resp.Balance < expect {
					staleN++
				}
			}
		}
		for i := 0; i < 30; i++ {
			c.Submit(s.EnvOf("张三"), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 10})
			c.Submit(s.EnvOf("张三"), msg.Op{Kind: msg.OpBalance, Account: "张三"})
		}
		s.RunUntil(time.Minute, c.Idle)
		return staleN, reads
	}
	o.section("问题一：异步复制，查余额被分到副本上")
	res.StaleReads, res.Reads = stale(false)
	o.f("张三存一笔钱、马上查余额，重复 30 次：%d 次查询里有 %d 次看到的余额比自己刚存完的还少。", res.Reads, res.StaleReads)
	o.section("补救：读己之写（带上自己见过的版本号）")
	res.StaleReadsRYW, _ = stale(true)
	o.f("查询带上“我至少见过第 N 版”，副本没追上就转给主机：旧数据 %d 次。", res.StaleReadsRYW)

	// B. Lost writes on failover.
	lost := func(mode replication.Mode) (lostN, acked int) {
		s := sim.New(sim.Config{Seed: seed, MinLatency: 5 * time.Millisecond, MaxLatency: 30 * time.Millisecond})
		reps := repCluster(s, replication.Config{Mode: mode, Failover: true, Fencing: true, Setup: openZhang(0)})
		var okSeqs []uint64
		c := addClient(s, "张三", &client.Client{Servers: repIDs, Policy: client.Policy{Timeout: 200 * time.Millisecond}})
		c.OnDone = func(env actor.Env, r client.Result) {
			if r.Err == nil {
				okSeqs = append(okSeqs, r.Seq)
				if len(okSeqs) == 20 {
					s.Crash("r1") // right after the primary acknowledged a write
				}
			}
		}
		for i := 0; i < 40; i++ {
			c.Submit(s.EnvOf("张三"), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 1})
		}
		s.RunUntil(time.Minute, c.Idle)
		var survivor *replication.Replica
		for _, id := range []string{"r2", "r3"} {
			if reps[id].IsPrimary() {
				survivor = reps[id]
			}
		}
		if survivor == nil {
			survivor = reps["r2"]
		}
		for _, seq := range okSeqs {
			if !survivor.Has("张三", seq) {
				lostN++
			}
		}
		return lostN, len(okSeqs)
	}
	o.section("问题二：异步复制，主机刚回复“成功”就宕机")
	res.LostAsync, res.AckedAsync = lost(replication.Async)
	o.f("张三连续存 40 笔，r1 在回复第 20 笔“成功”后立刻宕机，r2/r3 选出新主机。")
	o.f("异步：客户端收到 %d 个“成功”，新主机上找不到其中 %d 笔。", res.AckedAsync, res.LostAsync)
	res.LostQuorum, res.AckedQuorum = lost(replication.Quorum)
	o.f("多数派：客户端收到 %d 个“成功”，丢失 %d 笔（回复前至少两台已存下）。", res.AckedQuorum, res.LostQuorum)

	// C. Sync with a dead backup.
	stuck := func(mode replication.Mode) int {
		s := sim.New(sim.Config{Seed: seed})
		repCluster(s, replication.Config{Mode: mode, Setup: openZhang(0)})
		s.Crash("r3")
		n := 0
		c := addClient(s, "张三", &client.Client{Servers: []string{"r1"},
			Policy: client.Policy{Timeout: 100 * time.Millisecond, MaxAttempts: 2, Retry: client.RetrySameID}})
		c.OnDone = func(env actor.Env, r client.Result) {
			if r.Err == nil {
				n++
			}
		}
		for i := 0; i < 20; i++ {
			c.Submit(s.EnvOf("张三"), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 1})
		}
		s.RunUntil(time.Minute, c.Idle)
		return n
	}
	o.section("问题三：同步复制，一台副本宕机")
	res.Writes = 20
	res.SyncOK = stuck(replication.Sync)
	res.QuorumOK = stuck(replication.Quorum)
	o.f("r3 宕机后写 20 笔：同步复制成功 %d 笔（每笔都在等 r3）；多数派成功 %d 笔。", res.SyncOK, res.QuorumOK)

	o.conclude(
		"多存几份就会有新有旧：异步复制读副本会读到旧数据，主机宕机会丢掉已确认的写入。",
		"同步复制不丢数据，但任何一台副本出问题，所有写入都卡住。",
		"折中：多数派确认（不丢、坏一台照常写）+ 读己之写（副本没追上就不回答）。",
	)
	if res.StaleReadsRYW != 0 || res.LostQuorum != 0 || res.QuorumOK != res.Writes {
		return res, fmt.Errorf("fixes did not hold: %+v", res)
	}
	return res, nil
}

// Step3Result is what step 3 measured.
type Step3Result struct {
	NaivePrimaries   []string // replicas that think they are primary during the partition
	NaiveWithdrawn   int64    // money withdrawn with acknowledgement
	NaiveBalances    map[string]int64
	FencedPrimaries  []string
	FencedWithdrawn  int64
	FencedBalances   map[string]int64
	FencedOldOutcome string
}

// Step3 cuts the primary off: naive failover gives two primaries; votes
// and epochs give one.
func Step3(w io.Writer, seed int64) (Step3Result, error) {
	o := out{w}
	o.title(3, "主机没响应了，换谁当主机")
	var res Step3Result
	o.f("张三账户 100 元，r1 是主机。0.2 秒时网络把 r1 和客户端甲隔在一边，r2、r3 和客户端乙在另一边。")
	o.f("1 秒时，甲找 r1 取 80 元，乙找 r2/r3 取 80 元。3 秒时网络恢复。")
	run := func(cfg replication.Config) (prims []string, withdrawn int64, bal map[string]int64, oldOutcome string) {
		s := sim.New(sim.Config{Seed: seed})
		cfg.Failover, cfg.Setup = true, openZhang(100)
		reps := repCluster(s, cfg)
		pol := client.Policy{Timeout: 200 * time.Millisecond, Budget: 4 * time.Second}
		a := addClient(s, "甲", &client.Client{Servers: []string{"r1", "r2", "r3"}, Policy: pol})
		b := addClient(s, "乙", &client.Client{Servers: []string{"r2", "r3"}, Policy: pol})
		record := func(who string) func(actor.Env, client.Result) {
			return func(env actor.Env, r client.Result) {
				switch {
				case r.Err == nil:
					withdrawn += r.Op.Amount
					if who == "甲" {
						oldOutcome = "成功"
					}
				case who == "甲":
					oldOutcome = fmt.Sprint(r.Err)
				}
			}
		}
		a.OnDone, b.OnDone = record("甲"), record("乙")
		s.At(200*time.Millisecond, func() { s.Partition([]string{"r1", "甲"}, []string{"r2", "r3", "乙"}) })
		s.At(time.Second, func() {
			a.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpWithdraw, Account: "张三", Amount: 80})
			b.Submit(s.EnvOf("乙"), msg.Op{Kind: msg.OpWithdraw, Account: "张三", Amount: 80})
		})
		s.At(2500*time.Millisecond, func() {
			for _, id := range repIDs {
				if reps[id].IsPrimary() {
					prims = append(prims, fmt.Sprintf("%s(任期 %d)", id, reps[id].Epoch))
				}
			}
		})
		s.At(3*time.Second, s.Heal)
		s.RunFor(8 * time.Second)
		bal = map[string]int64{}
		for _, id := range repIDs {
			bal[id], _ = reps[id].Ledger.Balance("张三")
		}
		return
	}
	o.section("问题：简单的故障切换（第一个等不到心跳的副本直接接任）")
	res.NaivePrimaries, res.NaiveWithdrawn, res.NaiveBalances, _ = run(replication.Config{Mode: replication.Async})
	o.f("隔离期间自认为是主机的：%s。", plural(res.NaivePrimaries))
	o.f("两边都取款成功，共取出 %d 元（账户只有 100 元）。", res.NaiveWithdrawn)
	o.f("网络恢复后各副本余额：r1=%d r2=%d r3=%d，脑裂造成的分歧不会自己消失。",
		res.NaiveBalances["r1"], res.NaiveBalances["r2"], res.NaiveBalances["r3"])

	o.section("补救：多数派投票 + 任期号（副本拒绝旧任期的主机）+ 多数派确认")
	res.FencedPrimaries, res.FencedWithdrawn, res.FencedBalances, res.FencedOldOutcome =
		run(replication.Config{Mode: replication.Quorum, Fencing: true})
	o.f("隔离期间自认为是主机的：%s（r1 还以为自己是主机，但它凑不够多数，写入得不到确认）。", plural(res.FencedPrimaries))
	o.f("一共取出 %d 元。甲的请求结果：%s（网络恢复后它用同一编号重试，到了新主机，余额已不够）。",
		res.FencedWithdrawn, res.FencedOldOutcome)
	o.f("网络恢复后各副本余额：r1=%d r2=%d r3=%d，r1 看到更高的任期后让位并同步了新主机的数据。",
		res.FencedBalances["r1"], res.FencedBalances["r2"], res.FencedBalances["r3"])

	o.conclude(
		"“没有心跳”分不清是挂了还是隔开了，误判就会有两个主机同时写：脑裂。",
		"要求多数票才能上任：两个多数必有交集，同一任期不会有两个主机。",
		"任期号让旧主机的请求被拒绝；多数派确认让被隔离的旧主机写不成功。",
	)
	if res.FencedWithdrawn != 80 || res.FencedBalances["r1"] != 20 || res.FencedBalances["r2"] != 20 {
		return res, fmt.Errorf("fencing did not prevent split brain: %+v", res)
	}
	return res, nil
}
