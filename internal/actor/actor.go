// Package actor defines how node logic talks to the outside world.
//
// Every node (server or client) is an Actor: it reacts to messages and to
// clock ticks, and only reaches the world through its Env. The same actor
// code then runs inside the deterministic simulator (step 9), where time,
// network and failures are all simulated, and on a real network.
package actor

import (
	"math/rand"
	"time"

	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// Actor is a node's logic.
type Actor interface {
	// Receive handles one message.
	Receive(env Env, m msg.Message)
	// Tick is called at a fixed interval of the node's own clock.
	Tick(env Env)
}

// Env is what an actor can do and see.
type Env interface {
	// ID is this node's name.
	ID() string
	// Now is this node's monotonic clock: it only moves forward, but may
	// run a little fast or slow compared with other nodes (step 4). Use
	// it for timeouts and leases, never to order events across nodes.
	Now() time.Duration
	// Wall is this node's wall clock: what a person would call the time.
	// It can be off, drift, and jump backwards when it is corrected
	// (step 4).
	Wall() time.Time
	// Send sends a message. It may be delayed, duplicated, reordered or
	// lost (step 1); Send never reports which.
	Send(m msg.Message)
	// Rand is a source of randomness (seeded in the simulator).
	Rand() *rand.Rand
	// Logf logs a line, prefixed with the node and its time.
	Logf(format string, args ...any)
}
