# distributed-system：十步推导出来的分布式账户服务

这个仓库用 Go 实现了一个分布式账户服务（开户、存款、取款、转账、查余额）。
它的每一部分都对应《从零推导分布式系统的挑战》里的一步：先从一台机器开始，
每一步遇到一个新问题，再加上解决它的那一层。

配套电子书在 [`docs/ebook`](docs/ebook)：每一章先推导，再看这一步的代码和演示输出。
网页版：<https://xiaobaowan1988.github.io/distributed-system/>（由 `python3 scripts/build_site.py` 从电子书生成到 `docs/`）。

每一步都有一个可以运行的演示。演示先在模拟器里重现那个问题，再展示修复后的效果，
并打印出过程。

```sh
go run ./cmd/sim -list       # 列出十步
go run ./cmd/sim -step 5     # 运行第 5 步
go run ./cmd/sim             # 依次运行全部
go run ./cmd/sim -seed 42    # 换一个随机种子；同一个种子每次结果完全相同
go test ./...                # 单元测试 + 每一步在 20 个种子下的检查
```

## 十步与代码的对应

| 步 | 问题 | 解决办法 | 代码 | 演示里看到什么 |
|---|---|---|---|---|
| 0 | 一台机器上一切都是免费的 | 一个确定性的状态机 + 一把锁 | `internal/ledger` | 并发转账后总额不变 |
| 1 | 网络会丢消息，超时后不知道执行了没有 | 请求号去重，重试时带同一个号 | `internal/session`、`internal/client` | 不重试会丢操作；换新号重试会多扣钱；同号重试恰好一次 |
| 2 | 机器会坏，所以要存多份 | 主备复制：异步、同步、多数派 | `internal/replication` | 异步复制丢掉已确认的写；同步复制被一台坏备机卡死；多数派两样都不会 |
| 3 | 主机没响应了，换谁当主 | 多数派选举 + 纪元号（fencing） | `internal/replication` | 天真的切换会出现三个主、钱被取两次；加了纪元号就不会 |
| 4 | 每台机器的时间都不一样 | Lamport 时钟、向量时钟、HLC，租约按漂移上限缩短 | `internal/clock` | 墙上时钟让“最后写入者胜”选错；租约在时钟跳变或变慢时重叠 |
| 5 | 副本必须按同一个顺序执行 | Raft：选举、日志复制、多数派提交、ReadIndex、租约读 | `internal/raft`、`internal/server` | 不排序的副本会分叉；raft 在宕机、隔离、丢包下五个副本完全相同 |
| 6 | 网络断开时，要一致还是要可用 | AP 存储：CRDT（PN 计数器、多值寄存器、LWW）+ gossip | `internal/apstore` | CP 少数派一侧不可用；AP 两侧都可用，计数器合并后不丢；余额放进 AP 会透支 |
| 7 | 一组机器装不下 | 哈希分槽、元数据组保存分片表、跨组转账用 raft 组之间的两阶段提交 | `internal/shard`、`internal/server` | 吞吐随组数增长；跨组天真转账丢钱；2PC 在整组宕机下总额不变 |
| 8 | 一个慢节点拖垮整个系统 | 退避加抖动、重试预算、熔断、截止时间、有界队列、丢弃过期请求 | `internal/resilience`、`internal/server` | 1 秒的变慢让天真客户端永久瘫痪；加上防护后 1 秒内恢复 |
| 9 | 怎么知道它是对的 | 确定性模拟、线性一致性检查器、trace 与分布指标 | `internal/sim`、`internal/check`、`internal/obs` | 混沌历史通过检查；“leader 本地读”和“慢时钟下的租约读”被抓住；trace 解释最慢的请求 |
| 10 | 系统要一直改，而且不能停 | 保留未知字段的编解码、单节点成员变更、在线槽迁移、配置校验 | `internal/codec`、`internal/raft`、`internal/server`、`internal/config` | 旧节点写回不丢新字段；在线换机器；迁移时存款不断也不重复；坏配置被逐条指出 |

每一步的演示在 `internal/scenario/stepN.go`。它的开头说明这一步要说明什么，
结尾检查修复是否真的成立（`go test` 会用 20 个种子跑每一步）。

## 结构

```
cmd/sim              运行各步演示
internal/msg         所有网络消息（一处定义，模拟器和编解码共用）
internal/actor       节点接口：Receive(消息)、Tick(时钟)，只通过 Env 接触外界
internal/sim         确定性模拟器：事件堆、种子随机数、延迟/丢包/重复、分区、宕机重启、时钟快慢与跳变、处理开销
internal/ledger      第 0 步：余额状态机
internal/session     第 1 步：请求去重表（随日志复制，按日志里的时间过期）
internal/client      客户端：找组、找 leader、重试策略、读己之写、trace
internal/replication 第 2、3 步：主备复制与故障切换
internal/clock       第 4 步：各种时钟与租约
internal/raft        第 5、10 步：raft（纯状态机，Step/Tick 输入，Messages/Committed/Reads 输出）
internal/server      第 5、7、8、10 步：承载多个 raft 组的服务节点与状态机（FSM）
internal/apstore     第 6 步：CRDT 与 gossip
internal/shard       第 7 步：槽与分片表
internal/resilience  第 8 步：退避、重试预算、熔断器、令牌桶
internal/check       第 9 步：线性一致性检查器
internal/obs         第 9 步：trace 与指标
internal/codec       第 10 步：兼容演进的编解码
internal/config      第 10 步：类型化、带关系校验的配置
```

所有节点逻辑都写成 actor：它不直接读系统时间、不直接开网络连接，只通过 `Env` 收发消息、读两种时钟。
所以同一份代码可以放进确定性模拟器里，在任意故障组合下一模一样地重放（第 9 步的前提）。

### 一个请求的路径（第 5、7 步）

1. 客户端用分片表算出账户所在的组，发给它认为的 leader；收到 `not_leader` 就按提示换人，
   收到 `wrong_group` 就去元数据组取新分片表。
2. leader 把请求作为一条日志提议给本组；日志写到多数派后提交。
3. 每个副本按日志顺序把命令交给 FSM：先查会话表（重试直接返回上次的答复），再改余额。
4. 跨组转账：协调者组（转出方）扣款加锁并记下事务；参与者组（转入方）加锁投票；
   协调者把决定写进日志，再通知参与者入账解锁。每一步都在各自的 raft 日志里，
   任何一台机器宕机都不会让事务卡住或丢失。
5. 线性一致读走 ReadIndex：leader 先向多数派确认自己仍是 leader，等状态机追上再回答。

## 有意简化的地方

这是一个用来说明原理的系统，下面这些在生产系统里还需要补上：

- 只有模拟网络。actor 接口和消息格式已经为真实传输准备好，但还没有 TCP 传输层和守护进程。
- raft 的存储在内存里（模拟器把它放在 actor 之外，所以“宕机”后还在），没有落盘和 fsync，
  也没有日志压缩和快照，日志会一直增长。
- 成员变更用的是一次一台的方式（没有 joint consensus），也没有 learner 阶段，新节点追日志时就已计入多数派。
- 跨组事务只支持两个账户的转账；参与者组失去多数派时，协调者等到超时后中止。
- 会话表随日志复制，但每个客户端只记最后一个请求（客户端必须串行发请求，`internal/client` 就是这样做的）。
