package scenario

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/codec"
	"github.com/xiaobaowan1988/distributed-system/internal/config"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/raft"
	"github.com/xiaobaowan1988/distributed-system/internal/resilience"
	"github.com/xiaobaowan1988/distributed-system/internal/server"
	"github.com/xiaobaowan1988/distributed-system/internal/shard"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

func init() {
	register(10, "系统要一直改，而且不能停", func(w io.Writer, seed int64) error { _, err := Step10(w, seed); return err })
}

// Step10Result is what step 10 measured.
type Step10Result struct {
	NaiveMemo, CodecMemo string
	// Membership change.
	Members          []string
	MemberOK         int
	MemberBalance    int64
	MemberWant       int64
	MemberMaxLatency time.Duration
	// Slot migration.
	FromGroup, ToGroup int
	MapVersion         uint64
	MigOK              int
	MigBalance         int64
	MigWant            int64
	MigMaxLatency      time.Duration
	SourceStillHas     bool
	ConfigErrors       int
}

// transferV1 is the transfer record as old nodes know it.
type transferV1 struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Amount int64  `json:"amount"`
	Status string `json:"status"`
}

// transferV2 adds a memo.
type transferV2 struct {
	transferV1
	Memo string `json:"memo,omitempty"`
}

// Step10 shows changes made while the system runs.
func Step10(w io.Writer, seed int64) (Step10Result, error) {
	o := out{w}
	o.title(10, "系统要一直改，而且不能停")
	var res Step10Result

	// A. Rolling upgrade: old and new nodes share data.
	o.section("A. 滚动升级：新旧版本同时在线")
	rec, _ := json.Marshal(transferV2{transferV1{From: "张三", To: "李四", Amount: 50, Status: "pending"}, "房租"})
	o.f("新版本节点写下一条转账记录：%s", rec)
	var old transferV1
	json.Unmarshal(rec, &old)
	old.Status = "done"
	naive, _ := json.Marshal(old)
	var back transferV2
	json.Unmarshal(naive, &back)
	res.NaiveMemo = back.Memo
	o.f("旧版本节点读出来、改状态、写回（普通结构体）：%s —— 备注没了。", naive)
	unk, _ := codec.Decode(rec, &old)
	old.Status = "done"
	kept, _ := codec.Encode(old, unk)
	back = transferV2{}
	json.Unmarshal(kept, &back)
	res.CodecMemo = back.Memo
	o.f("旧版本节点保留不认识的字段再写回：%s —— 备注还在。", kept)

	// B. Replacing a machine of a raft group while it serves.
	o.section("B. 在线换机器：raft 组 {n1, n2, n3} 换成 {n1, n2, n4}，客户端一直在存钱")
	s := sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond})
	nodes := []string{"n1", "n2", "n3"}
	c := newCluster(s, map[int][]string{0: nodes}, nil, nil)
	pol := client.Policy{Timeout: 100 * time.Millisecond, Budget: 10 * time.Second,
		Backoff: resilience.Backoff{Base: 10 * time.Millisecond, Max: 100 * time.Millisecond}}
	all := []string{"n1", "n2", "n3", "n4"}
	setup := addClient(s, "开户", &client.Client{Servers: all, Policy: pol})
	setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: "张三", Amount: 100})
	s.RunUntil(5*time.Second, setup.Idle)
	stop := false
	var clients []*client.Client
	for i := 0; i < 3; i++ {
		name := fmt.Sprintf("客户%d", i+1)
		cl := addClient(s, name, &client.Client{Servers: all, Policy: pol})
		cl.OnDone = func(env actor.Env, r client.Result) {
			if r.Err == nil {
				res.MemberOK++
				res.MemberMaxLatency = max(res.MemberMaxLatency, r.End-r.Start)
			}
			if !stop {
				cl.Submit(env, msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 1})
			}
		}
		clients = append(clients, cl)
		cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpDeposit, Account: "张三", Amount: 1})
	}
	s.RunFor(300 * time.Millisecond)
	// Start n4 with the old member list: it is not a voter yet.
	c.stores["n4"] = map[int]*raft.MemoryStorage{0: raft.NewMemoryStorage()}
	s.Add("n4", func() actor.Actor {
		srv := server.New(server.Config{ID: "n4", Groups: map[int][]string{0: nodes}, Stores: c.stores["n4"]})
		c.srv["n4"] = srv
		return srv
	})
	c.groups[0] = all
	leader := c.leader(0)
	if err := c.srv[leader].ChangeMembers(0, raft.ConfigChange{Add: "n4"}); err != nil {
		return res, err
	}
	o.f("1) 启动 n4，leader %s 提议“加入 n4”：组变成 4 台，多数派是 3。n4 从日志追上进度。", leader)
	s.RunFor(500 * time.Millisecond)
	leader = c.leader(0)
	r4, f4 := c.srv["n4"].Group(0)
	_, fl := c.srv[leader].Group(0)
	o.f("   n4 已执行到第 %d 条（leader 在第 %d 条），投票成员：%s", f4.Applied, fl.Applied, plural(r4.Voters()))
	if err := c.srv[leader].ChangeMembers(0, raft.ConfigChange{Remove: "n3"}); err != nil {
		return res, err
	}
	s.RunFor(300 * time.Millisecond)
	s.Crash("n3")
	c.groups[0] = []string{"n1", "n2", "n4"}
	leader = c.leader(0)
	r, _ := c.srv[leader].Group(0)
	res.Members = r.Voters()
	o.f("2) 提议“移除 n3”，提交后关掉 n3。现在的成员：%s", plural(res.Members))
	victim := "n1"
	if leader == "n1" {
		victim = "n2"
	}
	s.Crash(victim)
	o.f("3) 再关掉老成员 %s：剩下的两台仍是 {n1, n2, n4} 的多数派，照常服务。", victim)
	s.RunFor(500 * time.Millisecond)
	s.Restart(victim)
	stop = true
	s.RunUntil(s.Now()+20*time.Second, func() bool {
		for _, cl := range clients {
			if !cl.Idle() {
				return false
			}
		}
		return true
	})
	s.RunFor(500 * time.Millisecond)
	_, f := c.srv["n4"].Group(0)
	res.MemberBalance, _ = f.Ledger.Balance("张三")
	res.MemberWant = 100 + int64(res.MemberOK)
	o.f("期间 %d 笔存款全部成功，最慢一笔 %v；n4 上张三余额 %d = 100 + %d。",
		res.MemberOK, res.MemberMaxLatency.Round(time.Millisecond), res.MemberBalance, res.MemberOK)
	o.f("为什么一次只换一台：从 {1,2,3} 直接换成 {1,4,5}，旧多数派 {2,3} 和新多数派 {4,5}")
	o.f("可能同时存在、互不相交，各选一个 leader。一次只加或只减一台，新旧多数派总有交集。")

	// C. Moving a slot between groups online.
	o.section("C. 在线迁移分片：把张三所在的槽从一个组搬到另一个组，客户端照常存钱")
	s = sim.New(sim.Config{Seed: seed, MinLatency: time.Millisecond, MaxLatency: 5 * time.Millisecond})
	groups, m := shardedGroups()
	c = newCluster(s, groups, m, nil)
	slot := shard.Slot("张三")
	res.FromGroup = m.Slots[slot]
	res.ToGroup = res.FromGroup%3 + 1
	var same []string
	for i := 0; len(same) < 3; i++ {
		a := fmt.Sprintf("同槽%d", i)
		if shard.Slot(a) == slot {
			same = append(same, a)
		}
	}
	accts := append([]string{"张三"}, same...)
	setup = addClient(s, "开户", &client.Client{Map: m, Policy: pol})
	for _, a := range accts {
		setup.Submit(s.EnvOf("开户"), msg.Op{Kind: msg.OpOpen, Account: a, Amount: 100})
	}
	s.RunUntil(10*time.Second, setup.Idle)
	stop = false
	clients = nil
	for i, a := range accts {
		name := fmt.Sprintf("存钱%d", i+1)
		acct := a
		cl := addClient(s, name, &client.Client{Map: m.Clone(), Policy: pol})
		cl.OnDone = func(env actor.Env, r client.Result) {
			if r.Err == nil {
				res.MigOK++
				res.MigMaxLatency = max(res.MigMaxLatency, r.End-r.Start)
			}
			if !stop {
				cl.Submit(env, msg.Op{Kind: msg.OpDeposit, Account: acct, Amount: 1})
			}
		}
		clients = append(clients, cl)
		cl.Submit(s.EnvOf(name), msg.Op{Kind: msg.OpDeposit, Account: acct, Amount: 1})
	}
	s.RunFor(300 * time.Millisecond)
	admin := addClient(s, "运维", &client.Client{Map: m, Policy: pol})
	admin.Submit(s.EnvOf("运维"), msg.Op{Kind: msg.OpMoveSlot, Slot: slot, Target: res.ToGroup})
	var phases []string
	var watch func()
	watch = func() {
		if l := c.leader(shard.MetaGroup); l != "" {
			_, mf := c.srv[l].Group(shard.MetaGroup)
			for _, x := range mf.Migrations {
				if len(phases) == 0 || phases[len(phases)-1] != x.Phase {
					phases = append(phases, x.Phase)
				}
			}
		}
		s.After(time.Millisecond, watch)
	}
	watch()
	s.RunFor(2 * time.Second)
	stop = true
	s.RunUntil(s.Now()+20*time.Second, func() bool {
		for _, cl := range clients {
			if !cl.Idle() {
				return false
			}
		}
		return true
	})
	s.RunFor(500 * time.Millisecond)
	_, mf := c.srv[c.leader(shard.MetaGroup)].Group(shard.MetaGroup)
	res.MapVersion = mf.Map.Version
	_, tf := c.srv[c.leader(res.ToGroup)].Group(res.ToGroup)
	_, sf := c.srv[c.leader(res.FromGroup)].Group(res.FromGroup)
	res.SourceStillHas = sf.Ledger.Has("张三")
	res.MigWant = int64(len(accts))*100 + int64(res.MigOK)
	for _, a := range accts {
		b, _ := tf.Ledger.Balance(a)
		res.MigBalance += b
	}
	phaseNames := map[string]string{"freezing": "冻结", "importing": "导入", "dropping": "切换路由并删除旧数据", "done": "完成"}
	var ph []string
	for _, p := range phases {
		ph = append(ph, phaseNames[p])
	}
	o.f("槽 %d（%s）从组 %d 搬到组 %d。元数据组驱动的步骤：%s。", slot, plural(accts), res.FromGroup, res.ToGroup, strings.Join(ph, " → "))
	o.f("每一步都写进相关组的 raft 日志，可以重发、不怕 leader 宕机。分片表版本 1 → %d。", res.MapVersion)
	o.f("迁移期间 %d 笔存款全部成功，最慢一笔 %v（冻结期间收到 locked，旧组之后回 wrong_group，", res.MigOK, res.MigMaxLatency.Round(time.Millisecond))
	o.f("客户端去元数据组取新分片表再重试）。新组上这 %d 个账户合计 %d = %d×100 + %d；旧组已没有这些账户：%v。",
		len(accts), res.MigBalance, len(accts), res.MigOK, !res.SourceStillHas)
	o.f("会话表随账户一起搬：迁移前执行过、答复丢失的请求，到新组重试也不会再执行一次。")

	// D. Configuration.
	o.section("D. 配置也要校验")
	bad := `{"tick":"10ms","election_ticks":3,"heartbeat_ticks":1,"max_drift":0.05,
"max_latency":"5ms","client_timeout":"100ms","client_budget":"10s","session_ttl":"10s",
"group_size":4,"capacity":2,"max_queue":200}`
	_, err := config.Load([]byte(bad))
	o.f("一份看起来正常的配置：%s", strings.ReplaceAll(bad, "\n", ""))
	if err != nil {
		for _, l := range strings.Split(err.Error(), "\n") {
			res.ConfigErrors++
			o.f("  ✗ %s", l)
		}
	}
	o.f("每条都对应前面某一步的假设：选举超时（第 3 步）、会话保留时间（第 1 步）、组大小（第 3 步）、队列长度（第 8 步）。")

	o.conclude(
		"系统不会停下来等你升级：新旧版本要能互相读写，不认识的字段要原样保留。",
		"换机器、加机器用成员变更，一次一台，保证新旧多数派有交集。",
		"数据搬家要分步：冻结、复制、切换路由、删除；每步可重试、可恢复，客户端靠版本号发现变化。",
		"配置是不经过评审的代码：类型化、校验相互关系、拒绝未知字段。",
	)
	switch {
	case res.NaiveMemo != "" || res.CodecMemo != "房租":
		return res, fmt.Errorf("step 10: memo naive %q codec %q", res.NaiveMemo, res.CodecMemo)
	case strings.Join(res.Members, ",") != "n1,n2,n4":
		return res, fmt.Errorf("step 10: members %v", res.Members)
	case res.MemberBalance != res.MemberWant:
		return res, fmt.Errorf("step 10: balance after membership change %d, want %d", res.MemberBalance, res.MemberWant)
	case res.MapVersion != 2 || res.SourceStillHas || res.MigBalance != res.MigWant:
		return res, fmt.Errorf("step 10: map v%d, source still has %v, balance %d want %d", res.MapVersion, res.SourceStillHas, res.MigBalance, res.MigWant)
	case res.ConfigErrors < 3:
		return res, fmt.Errorf("step 10: config errors %d", res.ConfigErrors)
	}
	return res, nil
}
