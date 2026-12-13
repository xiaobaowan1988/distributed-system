// Package obs is the observability half of step 9: when a request is slow
// or fails, which node, which hop, which retry?
//
//   - Every client operation gets a trace id that travels in every message
//     it causes (msg.Message.Trace); every node records events under it,
//     so one request can be followed across the system.
//   - Metrics count what happens and measure latencies as distributions:
//     an average hides the slow requests users notice, a p99 does not.
package obs

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// Event is one thing that happened to a traced request.
type Event struct {
	At    time.Duration // true time (the simulator's clock)
	Node  string
	Trace string
	What  string
}

// Tracer collects events.
type Tracer struct {
	Now    func() time.Duration
	events map[string][]Event
}

// NewTracer returns a tracer reading time from now.
func NewTracer(now func() time.Duration) *Tracer {
	return &Tracer{Now: now, events: map[string][]Event{}}
}

// Record records an event. A nil tracer records nothing.
func (t *Tracer) Record(node, trace, format string, args ...any) {
	if t == nil || trace == "" {
		return
	}
	t.events[trace] = append(t.events[trace], Event{At: t.Now(), Node: node, Trace: trace, What: fmt.Sprintf(format, args...)})
}

// Trace returns the events of one trace in time order.
func (t *Tracer) Trace(id string) []Event {
	ev := append([]Event(nil), t.events[id]...)
	sort.SliceStable(ev, func(i, j int) bool { return ev[i].At < ev[j].At })
	return ev
}

// Print writes a trace as a timeline relative to its first event.
func (t *Tracer) Print(w io.Writer, id string) {
	ev := t.Trace(id)
	if len(ev) == 0 {
		return
	}
	t0 := ev[0].At
	for _, e := range ev {
		fmt.Fprintf(w, "  +%6.1fms  %-6s %s\n", float64(e.At-t0)/float64(time.Millisecond), e.Node, e.What)
	}
}

// Metrics holds counters and latency histograms.
type Metrics struct {
	counters map[string]int
	samples  map[string][]time.Duration
}

// NewMetrics returns empty metrics.
func NewMetrics() *Metrics {
	return &Metrics{counters: map[string]int{}, samples: map[string][]time.Duration{}}
}

// Inc adds one to a counter. A nil Metrics records nothing.
func (m *Metrics) Inc(name string) {
	if m != nil {
		m.counters[name]++
	}
}

// Observe records a latency.
func (m *Metrics) Observe(name string, d time.Duration) {
	if m != nil {
		m.samples[name] = append(m.samples[name], d)
	}
}

// Count returns a counter.
func (m *Metrics) Count(name string) int { return m.counters[name] }

// Quantile returns the q-quantile (0..1) of a latency.
func (m *Metrics) Quantile(name string, q float64) time.Duration {
	s := append([]time.Duration(nil), m.samples[name]...)
	if len(s) == 0 {
		return 0
	}
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := int(q * float64(len(s)-1))
	return s[i]
}

// Mean returns the average of a latency.
func (m *Metrics) Mean(name string) time.Duration {
	s := m.samples[name]
	if len(s) == 0 {
		return 0
	}
	var t time.Duration
	for _, d := range s {
		t += d
	}
	return t / time.Duration(len(s))
}

// String lists the counters and latency summaries.
func (m *Metrics) String() string {
	var b strings.Builder
	var names []string
	for n := range m.counters {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "  %-24s %d\n", n, m.counters[n])
	}
	names = names[:0]
	for n := range m.samples {
		names = append(names, n)
	}
	sort.Strings(names)
	r := func(d time.Duration) time.Duration { return d.Round(100 * time.Microsecond) }
	for _, n := range names {
		fmt.Fprintf(&b, "  %-24s 平均 %v  p50 %v  p99 %v  最大 %v\n", n,
			r(m.Mean(n)), r(m.Quantile(n, 0.5)), r(m.Quantile(n, 0.99)), r(m.Quantile(n, 1)))
	}
	return b.String()
}
