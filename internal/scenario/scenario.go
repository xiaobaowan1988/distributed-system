// Package scenario has one runnable demonstration per step: each sets up
// the simulator, shows the problem the step is about, then the fix, and
// prints what happened. cmd/sim runs them; the tests check their outcomes.
package scenario

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/client"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
	"github.com/xiaobaowan1988/distributed-system/internal/sim"
)

// Step is one demonstration.
type Step struct {
	N     int
	Title string
	Run   func(w io.Writer, seed int64) error
}

var steps []Step

func register(n int, title string, run func(w io.Writer, seed int64) error) {
	steps = append(steps, Step{N: n, Title: title, Run: run})
	sort.Slice(steps, func(i, j int) bool { return steps[i].N < steps[j].N })
}

// Steps returns all demonstrations, in order.
func Steps() []Step { return steps }

// out prints the narration of a scenario.
type out struct{ w io.Writer }

func (o out) title(n int, s string) {
	fmt.Fprintf(o.w, "\n==== 第 %d 步：%s ====\n", n, s)
}

func (o out) section(s string) { fmt.Fprintf(o.w, "\n-- %s --\n", s) }

func (o out) f(format string, args ...any) { fmt.Fprintf(o.w, format+"\n", args...) }

func (o out) conclude(lines ...string) {
	o.section("结论")
	for _, l := range lines {
		fmt.Fprintf(o.w, "  * %s\n", l)
	}
}

// recorder collects client results with true simulated times.
type recorder struct {
	s       *sim.Sim
	results []timed
}

type timed struct {
	client     string
	r          client.Result
	start, end time.Duration // true time
}

func (rc *recorder) done(name string) func(env actor.Env, r client.Result) {
	return func(env actor.Env, r client.Result) {
		d := r.End - r.Start
		rc.results = append(rc.results, timed{client: name, r: r, start: rc.s.Now() - d, end: rc.s.Now()})
	}
}

func (rc *recorder) count(pred func(client.Result) bool) int {
	n := 0
	for _, t := range rc.results {
		if pred(t.r) {
			n++
		}
	}
	return n
}

func ok(r client.Result) bool       { return r.Err == nil }
func unknown(r client.Result) bool  { return r.Unknown() }
func failedErr(e msg.Error) func(client.Result) bool {
	return func(r client.Result) bool { return r.Err == e }
}

// addClient adds a client node and returns it.
func addClient(s *sim.Sim, name string, c *client.Client) *client.Client {
	c.Name = name
	s.Add(name, func() actor.Actor { return c })
	return c
}

func plural(xs []string) string { return strings.Join(xs, "、") }
