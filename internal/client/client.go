// Package client is the client library, as an actor.
//
// A client runs one operation at a time. It finds the right group (step 7)
// and its leader (step 3), and retries on timeouts the way its Policy says:
// with the same request id, so the server can drop duplicates (step 1),
// with backoff, a retry budget and circuit breakers (step 8), and with
// read-your-writes (step 2).
package client

import (
	"errors"
	"fmt"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/obs"
	"github.com/xiaobaowan1988/distributed-system/internal/resilience"
	"github.com/xiaobaowan1988/distributed-system/internal/shard"
)

// ErrTimeout means no answer came back: the operation may or may not have
// been executed (step 1).
var ErrTimeout = errors.New("timeout: outcome unknown")

// ErrRejected means the client itself gave up before sending anything
// (circuit breaker open, or no retry budget left): nothing was executed.
var ErrRejected = errors.New("rejected by the client")

// RetryMode says how the client retries after a timeout.
type RetryMode int

const (
	// RetrySameID resends the request with the same (Client, Seq): the
	// server recognises retries and executes the request at most once.
	RetrySameID RetryMode = iota
	// RetryNewID resends it as a new request (a new Seq): what a client
	// without request ids does. A request whose answer was lost runs
	// twice.
	RetryNewID
	// NoRetry gives up after the first timeout.
	NoRetry
)

// Policy is how a client sends and retries.
type Policy struct {
	Timeout     time.Duration // per attempt (default 300ms)
	Retry       RetryMode
	MaxAttempts int           // 0 = no limit
	Budget      time.Duration // whole operation; 0 = no limit
	// SendBudget puts the remaining budget into each request, so servers
	// can drop requests nobody waits for (step 8).
	SendBudget  bool
	Backoff     resilience.Backoff
	RetryBudget *resilience.RetryBudget
	// Breaker, if set, makes one circuit breaker per server.
	Breaker func() *resilience.Breaker

	Read           msg.ReadLevel
	ReadYourWrites bool // send ReadAtLeast with the last index seen (step 2)
}

// Result is the outcome of one operation.
type Result struct {
	Op       msg.Op
	Seq      uint64
	Resp     *msg.Response // the answer, if any
	Err      error         // nil, a msg.Error, ErrTimeout or ErrRejected
	Start    time.Duration // the client's clock
	End      time.Duration
	Attempts int
}

// Unknown reports whether the operation may or may not have happened.
func (r Result) Unknown() bool { return errors.Is(r.Err, ErrTimeout) }

// Client is a client actor.
type Client struct {
	Name    string
	Servers []string      // servers to use when there is no shard map
	Map     *msg.ShardMap // shard map (step 7); nil = Servers is one group
	Policy  Policy
	// OnDone is called when an operation finishes.
	OnDone func(env actor.Env, r Result)
	// Tracer and Metrics, if set, record what the client does (step 9).
	Tracer  *obs.Tracer
	Metrics *obs.Metrics

	queue     []msg.Op
	cur       *call
	seq       uint64
	rr        int
	leaders   map[int]string
	lastIndex map[int]uint64
	breakers  map[string]*resilience.Breaker

	needMap   bool
	mapFlight bool
	mapSent   time.Duration
	mapTarget string
}

type call struct {
	op        msg.Op
	seq       uint64
	group     int
	start     time.Duration
	attempts  int
	sentAny   bool
	unknown   bool // an attempt timed out: it may have been executed
	inFlight  bool
	sentAt    time.Duration
	target    string
	waitUntil time.Duration
	trace     string
}

// Submit queues an operation. It starts at once if the client is idle.
func (c *Client) Submit(env actor.Env, op msg.Op) {
	c.queue = append(c.queue, op)
	if c.cur == nil {
		c.next(env)
	}
}

// Idle reports whether the client has nothing to do.
func (c *Client) Idle() bool { return c.cur == nil && len(c.queue) == 0 }

func (c *Client) timeout() time.Duration {
	if c.Policy.Timeout == 0 {
		return 300 * time.Millisecond
	}
	return c.Policy.Timeout
}

func (c *Client) next(env actor.Env) {
	if c.cur != nil || len(c.queue) == 0 {
		return
	}
	op := c.queue[0]
	c.queue = c.queue[1:]
	c.seq++
	c.cur = &call{op: op, seq: c.seq, group: c.groupOf(op), start: env.Now(), trace: fmt.Sprintf("%s#%d", c.Name, c.seq)}
	c.Tracer.Record(c.Name, c.cur.trace, "开始 %s", describe(op))
	if b := c.Policy.RetryBudget; b != nil {
		b.Request(env.Now())
	}
	c.attempt(env)
}

func (c *Client) groupOf(op msg.Op) int {
	if c.Map == nil {
		return 0
	}
	switch op.Kind {
	case msg.OpGetMap, msg.OpMoveSlot:
		return shard.MetaGroup
	case msg.OpAPIncr, msg.OpAPGet, msg.OpAPSet:
		return -1 // any server
	}
	return shard.GroupOf(c.Map, op.Account)
}

func (c *Client) members(group int) []string {
	if c.Map == nil {
		return c.Servers
	}
	if group < 0 {
		var all []string
		seen := map[string]bool{}
		for g := 0; g <= len(c.Map.Groups); g++ {
			for _, m := range c.Map.Groups[g] {
				if !seen[m] {
					seen[m] = true
					all = append(all, m)
				}
			}
		}
		return all
	}
	return c.Map.Groups[group]
}

func (c *Client) breaker(server string) *resilience.Breaker {
	if c.Policy.Breaker == nil {
		return nil
	}
	if c.breakers == nil {
		c.breakers = map[string]*resilience.Breaker{}
	}
	b := c.breakers[server]
	if b == nil {
		b = c.Policy.Breaker()
		c.breakers[server] = b
	}
	return b
}

func (c *Client) allowed(server string, now time.Duration) bool {
	b := c.breaker(server)
	return b == nil || b.Allow(now)
}

// pick chooses the server for the next attempt: the known leader, or the
// next member round-robin. Stale reads go to any member.
func (c *Client) pick(group int, now time.Duration) string {
	ms := c.members(group)
	if len(ms) == 0 {
		return ""
	}
	anyMember := group < 0 || (c.cur != nil && c.cur.op.Kind.IsRead() && (c.Policy.Read == msg.ReadStale || c.Policy.Read == msg.ReadAtLeast))
	if c.leaders == nil {
		c.leaders = map[int]string{}
	}
	if l := c.leaders[group]; l != "" && !anyMember && c.allowed(l, now) {
		return l
	}
	for i := 0; i < len(ms); i++ {
		c.rr++
		s := ms[c.rr%len(ms)]
		if c.allowed(s, now) {
			return s
		}
	}
	return ""
}

func (c *Client) attempt(env actor.Env) {
	cl := c.cur
	now := env.Now()
	if c.Policy.Budget > 0 && now-cl.start >= c.Policy.Budget {
		c.giveUp(env, msg.ErrDeadline)
		return
	}
	if c.Policy.MaxAttempts > 0 && cl.attempts >= c.Policy.MaxAttempts {
		c.giveUp(env, ErrTimeout)
		return
	}
	if c.needMap {
		c.fetchMap(env)
		return
	}
	target := c.pick(cl.group, now)
	if target == "" {
		// Every breaker is open: try again a little later.
		cl.inFlight, cl.waitUntil = false, now+50*time.Millisecond
		return
	}
	if cl.attempts > 0 && c.Policy.Retry == RetryNewID {
		c.seq++
		cl.seq = c.seq
	}
	req := &msg.Request{Client: c.Name, Seq: cl.seq, Op: cl.op, Read: c.Policy.Read}
	if cl.attempts > 0 && c.Policy.Retry == RetrySameID {
		req.Age = now - cl.start
	}
	if c.Policy.SendBudget && c.Policy.Budget > 0 {
		req.Budget = c.Policy.Budget - (now - cl.start)
	}
	if cl.op.Kind.IsRead() && c.Policy.ReadYourWrites {
		req.Read, req.MinIndex = msg.ReadAtLeast, c.lastIndex[cl.group]
	}
	cl.attempts++
	cl.sentAny = true
	cl.inFlight, cl.sentAt, cl.target = true, now, target
	c.Tracer.Record(c.Name, cl.trace, "发给 %s（第 %d 次）", target, cl.attempts)
	if cl.attempts > 1 {
		c.Metrics.Inc("client.retries")
	}
	env.Send(msg.Message{Kind: msg.KRequest, To: target, Group: max(cl.group, 0), Req: req, Trace: cl.trace})
}

func (c *Client) fetchMap(env actor.Env) {
	if c.mapFlight {
		return
	}
	ms := c.Map.Groups[shard.MetaGroup]
	target := c.leaders[shard.MetaGroup]
	if target == "" {
		c.rr++
		target = ms[c.rr%len(ms)]
	}
	c.mapFlight, c.mapSent, c.mapTarget = true, env.Now(), target
	env.Send(msg.Message{Kind: msg.KRequest, To: target, Group: shard.MetaGroup,
		Req: &msg.Request{Client: c.Name, Op: msg.Op{Kind: msg.OpGetMap}}})
}

// Tick drives timeouts and backoff.
func (c *Client) Tick(env actor.Env) {
	now := env.Now()
	if c.mapFlight && now-c.mapSent > c.timeout() {
		c.mapFlight = false
		delete(c.leaders, shard.MetaGroup)
		if c.cur != nil {
			c.attempt(env)
		}
	}
	cl := c.cur
	if cl == nil {
		c.next(env)
		return
	}
	if cl.inFlight && now-cl.sentAt > c.timeout() {
		if b := c.breaker(cl.target); b != nil {
			b.Record(now, true)
		}
		// The leader may be gone: ask someone else next time.
		if c.leaders[cl.group] == cl.target {
			delete(c.leaders, cl.group)
		}
		cl.unknown = true
		c.Tracer.Record(c.Name, cl.trace, "等 %s 超时", cl.target)
		c.Metrics.Inc("client.timeouts")
		c.retry(env, ErrTimeout)
		return
	}
	if !cl.inFlight && !c.mapFlight && now >= cl.waitUntil {
		c.attempt(env)
	}
}

// Receive handles answers.
func (c *Client) Receive(env actor.Env, m msg.Message) {
	if m.Kind != msg.KResponse || m.Resp == nil {
		return
	}
	r := m.Resp
	now := env.Now()
	if r.Seq == 0 {
		// Shard map fetch.
		if !c.mapFlight {
			return
		}
		c.mapFlight = false
		if r.Err == msg.ErrNotLeader {
			if c.leaders == nil {
				c.leaders = map[int]string{}
			}
			c.leaders[shard.MetaGroup] = r.Leader
		} else if r.Map != nil {
			if r.Map.Version > c.Map.Version {
				c.Map = r.Map
				c.leaders = map[int]string{}
			}
			c.needMap = false
		}
		if c.cur != nil {
			c.cur.group = c.groupOf(c.cur.op)
			c.attempt(env)
		}
		return
	}
	cl := c.cur
	if cl == nil || !cl.inFlight || r.Seq != cl.seq {
		return // an answer to an earlier attempt or operation
	}
	cl.inFlight = false
	if r.Err != "" {
		hint := ""
		if r.Leader != "" {
			hint = "，leader 是 " + r.Leader
		}
		c.Tracer.Record(c.Name, cl.trace, "%s 回复 %s%s", m.From, r.Err, hint)
		c.Metrics.Inc("client.err." + string(r.Err))
	}
	if b := c.breaker(m.From); b != nil {
		b.Record(now, r.Err == msg.ErrBusy || r.Err == msg.ErrDeadline)
	}
	switch {
	case r.Err == "":
		if c.lastIndex == nil {
			c.lastIndex = map[int]uint64{}
		}
		if r.Index > c.lastIndex[cl.group] {
			c.lastIndex[cl.group] = r.Index
		}
		c.finish(env, r, nil)
	case r.Err == msg.ErrNotLeader:
		if c.leaders == nil {
			c.leaders = map[int]string{}
		}
		if r.Leader != "" && r.Leader != m.From {
			c.leaders[cl.group] = r.Leader
			c.attempt(env) // redirect at once
			return
		}
		delete(c.leaders, cl.group)
		c.retry(env, r.Err)
	case r.Err == msg.ErrWrongGroup:
		c.needMap = true
		c.attempt(env)
	case r.Err.Retryable():
		c.retry(env, r.Err)
	default:
		c.finish(env, r, r.Err)
	}
}

func (c *Client) retry(env actor.Env, cause error) {
	cl := c.cur
	cl.inFlight = false
	now := env.Now()
	if c.Policy.Retry == NoRetry {
		c.giveUp(env, cause)
		return
	}
	if b := c.Policy.RetryBudget; b != nil && !b.TryRetry(now) {
		c.giveUp(env, cause)
		return
	}
	wait := c.Policy.Backoff.Wait(cl.attempts, env.Rand())
	if wait == 0 {
		c.attempt(env)
		return
	}
	cl.waitUntil = now + wait
}

// giveUp ends the operation without an answer. If a request went out, the
// outcome is unknown.
func (c *Client) giveUp(env actor.Env, cause error) {
	err := cause
	switch {
	case c.cur.unknown:
		err = ErrTimeout
	case !c.cur.sentAny:
		err = ErrRejected
	}
	c.finish(env, nil, err)
}

func (c *Client) finish(env actor.Env, r *msg.Response, err error) {
	cl := c.cur
	c.cur = nil
	if err == nil {
		c.Tracer.Record(c.Name, cl.trace, "完成")
		c.Metrics.Inc("client.ok")
		c.Metrics.Observe("client.latency", env.Now()-cl.start)
	} else {
		c.Tracer.Record(c.Name, cl.trace, "失败：%v", err)
		c.Metrics.Inc("client.failed")
	}
	if c.OnDone != nil {
		c.OnDone(env, Result{Op: cl.op, Seq: cl.seq, Resp: r, Err: err, Start: cl.start, End: env.Now(), Attempts: cl.attempts})
	}
	c.next(env)
}

func describe(op msg.Op) string {
	switch op.Kind {
	case msg.OpTransfer:
		return fmt.Sprintf("transfer %s→%s %d", op.Account, op.To, op.Amount)
	case msg.OpBalance:
		return fmt.Sprintf("balance %s", op.Account)
	}
	return fmt.Sprintf("%s %s %d", op.Kind, op.Account, op.Amount)
}
