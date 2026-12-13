// Package config is the last part of step 10: configuration is code that
// skips review. Most large outages start with a configuration change, so
// the system checks its configuration before using it: types (durations,
// not bare numbers of unknown unit), ranges, and above all the relations
// between settings that the earlier steps depend on.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Duration is a time.Duration written as "150ms" in JSON. A bare number
// is refused: is 30 seconds or milliseconds?
type Duration time.Duration

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("时长必须是带单位的字符串，比如 \"150ms\"，而不是 %s", b)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// D returns the duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// Cluster is the configuration of a deployment.
type Cluster struct {
	Tick           Duration `json:"tick"`
	ElectionTicks  int      `json:"election_ticks"`
	HeartbeatTicks int      `json:"heartbeat_ticks"`
	MaxDrift       float64  `json:"max_drift"`      // clock rate error bound (step 4)
	MaxLatency     Duration `json:"max_latency"`    // worst one-way network delay expected
	ClientTimeout  Duration `json:"client_timeout"` // per attempt
	ClientBudget   Duration `json:"client_budget"`  // whole operation, retries included
	SessionTTL     Duration `json:"session_ttl"`    // how long a client's last answer is kept
	GroupSize      int      `json:"group_size"`     // replicas per raft group
	Capacity       int      `json:"capacity"`       // requests per tick per node
	MaxQueue       int      `json:"max_queue"`      // requests waiting per node
}

// Load parses and validates a configuration.
func Load(data []byte) (Cluster, error) {
	var c Cluster
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // a typo must not silently become a default
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	return c, c.Validate()
}

// Validate returns every problem found, not just the first.
func (c Cluster) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if c.Tick <= 0 {
		bad("tick 必须大于 0")
	}
	if c.HeartbeatTicks <= 0 || c.ElectionTicks < 5*c.HeartbeatTicks {
		bad("election_ticks（%d）至少要是心跳间隔（%d）的 5 倍，否则丢几个心跳就会触发选举", c.ElectionTicks, c.HeartbeatTicks)
	}
	election := time.Duration(c.ElectionTicks) * c.Tick.D()
	if election < 10*c.MaxLatency.D() {
		bad("选举超时（%v）要远大于网络延迟（%v），否则 leader 会被无故换掉", election, c.MaxLatency.D())
	}
	if c.MaxDrift < 0 || c.MaxDrift >= 0.5 {
		bad("max_drift %.2f 必须在 [0, 0.5) 之间：租约按它缩短（第 4 步）", c.MaxDrift)
	}
	if c.ClientTimeout.D() < 4*c.MaxLatency.D() {
		bad("client_timeout（%v）要够一次往返加一次提交（约 4 × %v）", c.ClientTimeout.D(), c.MaxLatency.D())
	}
	if c.ClientBudget < c.ClientTimeout {
		bad("client_budget（%v）比一次尝试（%v）还短", c.ClientBudget.D(), c.ClientTimeout.D())
	}
	if c.SessionTTL.D() < 2*c.ClientBudget.D()+2*election {
		// Step 1: a retry is recognised only while the server remembers the
		// first attempt. A client retries for up to its budget; the server
		// may only forget after that, with margin for clock drift and
		// failover.
		bad("session_ttl（%v）要超过客户端总时限（%v）的两倍再加上故障切换时间，否则重试会被执行两次（第 1 步）", c.SessionTTL.D(), c.ClientBudget.D())
	}
	if c.GroupSize < 3 || c.GroupSize%2 == 0 {
		bad("group_size %d：应为不小于 3 的奇数（偶数台并不能多容忍一台故障，第 3 步）", c.GroupSize)
	}
	if c.Capacity < 0 || c.MaxQueue < 0 {
		bad("capacity 和 max_queue 不能为负")
	}
	if c.Capacity > 0 && c.MaxQueue > 0 {
		wait := time.Duration(c.MaxQueue/c.Capacity) * c.Tick.D()
		if wait > c.ClientTimeout.D() {
			bad("队列排满要等 %v，超过 client_timeout %v：排在后面的请求全会超时（第 8 步）", wait, c.ClientTimeout.D())
		}
	}
	return errors.Join(errs...)
}
