package scenario

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/apstore"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(6, "网络断开时，要一致还是要可用", func(w io.Writer, seed int64) error { _, err := Step6(w, seed); return err })
}

// Step6Result is what step 6 measured.
type Step6Result struct {
	CPMinority, CPMajority int // successful writes during the partition (of 10 each)
	APMinority, APMajority int
	LikesDuring            [2]int64 // what each side read during the partition
	LikesAfter             []int64  // what every node reads after healing
	MV                     []string // multi-value register after healing
	LWW                    []string // last-writer-wins register after healing
	Overdraft              int64    // AP balance after both sides withdrew
}

var fiveNodes = []string{"n1", "n2", "n3", "n4", "n5"}

func partitionSides() ([]string, []string) {
	return []string{"n1", "n2", "甲"}, []string{"n3", "n4", "n5", "乙"}
}

// Step6 compares a CP and an AP service during a network partition.
func Step6(w io.Writer, seed int64) (Step6Result, error) {
	o := out{w}
	o.title(6, "网络断开时，要一致还是要可用")
	var res Step6Result
	o.f("五台机器被分成两边：{n1, n2, 甲} 和 {n3, n4, n5, 乙}，分区持续 3 秒。")

	// A. CP: the raft service of step 5.
	o.section("A. CP：第 5 步的 raft 账户服务")
	s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond})
	newCluster(s, map[int][]string{0: fiveNodes}, nil, nil)
	pol := client.Policy{Timeout: 100 * time.Millisecond, Budget: 300 * time.Millisecond}
	jia := addClient(s, "甲", &client.Client{Servers: fiveNodes, Policy: pol})
	yi := addClient(s, "乙", &client.Client{Servers: fiveNodes, Policy: pol})
	jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpOpen, Account: "张三", Amount: 100})
	s.RunUntil(5*time.Second, jia.Idle)
	left, right := partitionSides()
	s.Partition(left, right)
	s.RunFor(500 * time.Millisecond)
	count := func(n *int) func(actor.Env, client.Result) {
		return func(_ actor.Env, r client.Result) {
			if r.Err == nil {
				*n++
			}
		}
	}
	jia.OnDone, yi.OnDone = count(&res.CPMinority), count(&res.CPMajority)
	for i := 0; i < 10; i++ {
		jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 1})
		yi.Submit(s.EnvOf("乙"), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 1})
	}
	s.RunFor(2500 * time.Millisecond)
	o.f("少数派一侧的甲：10 笔存款成功 %d 笔。多数派一侧的乙：成功 %d 笔。", res.CPMinority, res.CPMajority)
	o.f("少数派写不进多数派，只能拒绝或超时：为了一致，放弃了这一侧的可用性。")

	// B. AP: CRDTs and gossip.
	o.section("B. AP：每台机器都直接接受写，事后用 gossip 合并（CRDT）")
	ap := func(lww bool) (*sim.Sim, map[string]*apstore.Node, *client.Client, *client.Client) {
		s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond})
		nodes := map[string]*apstore.Node{}
		for _, id := range fiveNodes {
			n := &apstore.Node{ID: id, Peers: fiveNodes, LWW: lww}
			nodes[id] = n
			s.Add(id, func() actor.Actor { return n })
		}
		p := client.Policy{Timeout: 100 * time.Millisecond, Budget: 300 * time.Millisecond}
		jia := addClient(s, "甲", &client.Client{Servers: []string{"n1", "n2"}, Policy: p})
		yi := addClient(s, "乙", &client.Client{Servers: []string{"n3", "n4", "n5"}, Policy: p})
		return s, nodes, jia, yi
	}
	s, nodes, jia, yi := ap(false)
	s.Partition(left, right)
	jia.OnDone, yi.OnDone = count(&res.APMinority), count(&res.APMajority)
	for i := 0; i < 10; i++ {
		jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpAPIncr, Key: "点赞", Amount: 1})
		yi.Submit(s.EnvOf("乙"), msg.Op{Kind: msg.OpAPIncr, Key: "点赞", Amount: 1})
	}
	jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpAPSet, Key: "昵称", Value: "小甲"})
	yi.Submit(s.EnvOf("乙"), msg.Op{Kind: msg.OpAPSet, Key: "昵称", Value: "小乙"})
	s.RunFor(time.Second)
	res.APMinority, res.APMajority = res.APMinority-1, res.APMajority-1 // the register writes
	res.LikesDuring[0], _ = nodes["n1"].Value("点赞")
	res.LikesDuring[1], _ = nodes["n5"].Value("点赞")
	o.f("甲成功 %d/10，乙成功 %d/10：两边都可用。", res.APMinority, res.APMajority)
	o.f("分区期间读“点赞”：甲这边 %d，乙那边 %d（各自只看到自己这一侧）。", res.LikesDuring[0], res.LikesDuring[1])
	s.Heal()
	s.RunFor(2 * time.Second)
	var after []string
	for _, id := range fiveNodes {
		v, _ := nodes[id].Value("点赞")
		res.LikesAfter = append(res.LikesAfter, v)
		after = append(after, fmt.Sprint(v))
	}
	_, res.MV = nodes["n1"].Value("昵称")
	o.f("恢复 2 秒后五台机器读“点赞”：%s。PN 计数器按机器分别计数，合并取最大值，一次都不丢。", strings.Join(after, " "))
	o.f("两边同时改了“昵称”。多值寄存器（向量时钟）保留两个并发值：%v，交给应用决定。", res.MV)

	s, nodes, jia, yi = ap(true)
	s.Partition(left, right)
	jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpAPSet, Key: "昵称", Value: "小甲"})
	yi.Submit(s.EnvOf("乙"), msg.Op{Kind: msg.OpAPSet, Key: "昵称", Value: "小乙"})
	s.RunFor(time.Second)
	s.Heal()
	s.RunFor(2 * time.Second)
	_, res.LWW = nodes["n1"].Value("昵称")
	o.f("换成“最后写入者胜”（HLC 时间戳）：只剩 %v，另一个写入被悄悄丢掉了。", res.LWW)

	// C. Balances on an AP store.
	o.section("C. 把余额放进 AP 存储会怎样")
	s, nodes, jia, yi = ap(false)
	jia.Submit(s.EnvOf("甲"), msg.Op{Kind: msg.OpAPIncr, Key: "张三余额", Amount: 100})
	s.RunFor(time.Second)
	s.Partition(left, right)
	withdraw := func(c *client.Client, name string) {
		c.OnDone = func(env actor.Env, r client.Result) {
			if r.Op.Kind == msg.OpAPGet && r.Err == nil && r.Resp.Balance >= 80 {
				c.Submit(env, msg.Op{Kind: msg.OpAPIncr, Key: "张三余额", Amount: -80})
			}
		}
		c.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpAPGet, Key: "张三余额"})
	}
	withdraw(jia, "甲")
	withdraw(yi, "乙")
	s.RunFor(time.Second)
	s.Heal()
	s.RunFor(2 * time.Second)
	res.Overdraft, _ = nodes["n1"].Value("张三余额")
	o.f("张三有 100。分区两边各自检查“余额 ≥ 80”，各自取 80，都成功。恢复后余额：%d。", res.Overdraft)
	o.f("计数器本身没错（两次 -80 都记上了），错的是“余额不能为负”这个约束：")
	o.f("它需要两边先商量，而分区时商量不了。")

	o.conclude(
		"分区发生时只能二选一：少数派一侧拒绝服务（CP），或者两边都接受、事后合并（AP）。",
		"AP 只适用于能自动合并的数据：计数器、集合、购物车；合并规则要满足交换、结合、幂等（CRDT）。",
		"有约束的数据（余额不能为负、用户名唯一）必须 CP：本系统的账户走 raft，点赞走 AP。",
		"“最后写入者胜”看似简单，实际是静默丢数据；保留并发值、交给应用，才不会丢。",
	)
	switch {
	case res.CPMinority != 0:
		return res, fmt.Errorf("step 6: the CP minority accepted %d writes", res.CPMinority)
	case res.CPMajority != 10 || res.APMinority != 10 || res.APMajority != 10:
		return res, fmt.Errorf("step 6: availability CP majority %d, AP %d/%d", res.CPMajority, res.APMinority, res.APMajority)
	case len(res.MV) != 2 || len(res.LWW) != 1 || res.Overdraft != -60:
		return res, fmt.Errorf("step 6: MV %v LWW %v overdraft %d", res.MV, res.LWW, res.Overdraft)
	}
	for _, v := range res.LikesAfter {
		if v != 20 {
			return res, fmt.Errorf("step 6: likes did not converge: %v", res.LikesAfter)
		}
	}
	return res, nil
}
