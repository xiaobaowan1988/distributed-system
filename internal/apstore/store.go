package apstore

import (
	"encoding/json"
	"sort"

	"github.com/xiaobaowan1988/distributed-system/internal/actor"
	"github.com/xiaobaowan1988/distributed-system/internal/clock"
	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// State is everything one replica knows.
type State struct {
	Counters map[string]*PNCounter   `json:"counters"`
	MV       map[string]*MVRegister  `json:"mv"`
	LWW      map[string]*LWWRegister `json:"lww"`
}

func newState() State {
	return State{Counters: map[string]*PNCounter{}, MV: map[string]*MVRegister{}, LWW: map[string]*LWWRegister{}}
}

// Merge merges another replica's state into s.
func (s *State) Merge(o State) {
	for k, c := range o.Counters {
		if s.Counters[k] == nil {
			s.Counters[k] = NewPNCounter()
		}
		s.Counters[k].Merge(c)
	}
	for k, r := range o.MV {
		if s.MV[k] == nil {
			s.MV[k] = &MVRegister{}
		}
		s.MV[k].Merge(r)
	}
	for k, r := range o.LWW {
		if s.LWW[k] == nil {
			s.LWW[k] = &LWWRegister{}
		}
		s.LWW[k].Merge(r)
	}
}

// Node is an AP replica. Every node accepts every request at once, from
// its own state; every GossipTicks it sends its whole state to one random
// peer (anti-entropy), so updates spread whenever the network lets them.
type Node struct {
	ID          string
	Peers       []string
	GossipTicks int // default 5
	// LWW makes ap_set use a last-writer-wins register instead of a
	// multi-value one.
	LWW bool

	st    State
	hlc   clock.HLC
	ticks int
}

// Value returns the counter value and register values of a key.
func (n *Node) Value(key string) (int64, []string) {
	n.init()
	var c int64
	if x := n.st.Counters[key]; x != nil {
		c = x.Value()
	}
	if n.LWW {
		if r := n.st.LWW[key]; r != nil {
			return c, []string{r.Value}
		}
		return c, nil
	}
	if r := n.st.MV[key]; r != nil {
		return c, r.Values()
	}
	return c, nil
}

func (n *Node) init() {
	if n.st.Counters == nil {
		n.st = newState()
	}
	if n.GossipTicks == 0 {
		n.GossipTicks = 5
	}
}

// Receive serves requests and merges gossip.
func (n *Node) Receive(env actor.Env, m msg.Message) {
	n.init()
	switch m.Kind {
	case msg.KBody:
		if m.Topic != "gossip" {
			return
		}
		var o State
		if json.Unmarshal(m.Body, &o) == nil {
			n.st.Merge(o)
			for _, r := range o.LWW {
				n.hlc.Update(env.Wall(), r.TS)
			}
		}
	case msg.KRequest:
		req := m.Req
		resp := &msg.Response{Client: req.Client, Seq: req.Seq}
		op := req.Op
		switch op.Kind {
		case msg.OpAPIncr:
			if n.st.Counters[op.Key] == nil {
				n.st.Counters[op.Key] = NewPNCounter()
			}
			n.st.Counters[op.Key].Add(n.ID, op.Amount)
			resp.Balance = n.st.Counters[op.Key].Value()
		case msg.OpAPSet:
			if n.LWW {
				if n.st.LWW[op.Key] == nil {
					n.st.LWW[op.Key] = &LWWRegister{}
				}
				n.st.LWW[op.Key].Set(op.Value, n.hlc.Now(env.Wall()), n.ID)
			} else {
				if n.st.MV[op.Key] == nil {
					n.st.MV[op.Key] = &MVRegister{}
				}
				n.st.MV[op.Key].Set(n.ID, op.Value)
			}
		case msg.OpAPGet:
			resp.Balance, resp.Values = n.Value(op.Key)
		default:
			resp.Err = msg.ErrBadRequest
		}
		env.Send(msg.Message{Kind: msg.KResponse, To: m.From, Resp: resp})
	}
}

// Tick gossips.
func (n *Node) Tick(env actor.Env) {
	n.init()
	n.ticks++
	if n.ticks%n.GossipTicks != 0 || len(n.Peers) < 2 {
		return
	}
	peers := append([]string(nil), n.Peers...)
	sort.Strings(peers)
	to := peers[env.Rand().Intn(len(peers))]
	if to == n.ID {
		return
	}
	body, _ := json.Marshal(n.st)
	env.Send(msg.Message{Kind: msg.KBody, To: to, Topic: "gossip", Body: body})
}
