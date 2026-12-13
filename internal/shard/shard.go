// Package shard is the routing half of step 7: which group owns an account.
//
// Accounts are hashed into a fixed number of slots, and each slot belongs
// to one raft group. Hashing spreads accounts evenly; going through slots
// (instead of hash % groups) means adding a group moves only the slots
// given to it, not almost every account (step 10 moves slots online).
package shard

import (
	"hash/fnv"

	"github.com/xiaobaowan1988/distributed-system/internal/msg"
)

// Slots is the number of slots.
const Slots = 64

// MetaGroup is the raft group that holds the shard map.
const MetaGroup = 0

// Slot returns the slot of an account.
func Slot(account string) int {
	h := fnv.New32a()
	h.Write([]byte(account))
	return int(h.Sum32() % Slots)
}

// InitialMap spreads the slots round-robin over data groups 1..len(members).
// members[i] are the nodes of group i+1; meta are the nodes of the meta
// group.
func InitialMap(meta []string, members [][]string) *msg.ShardMap {
	m := &msg.ShardMap{Version: 1, Slots: make([]int, Slots), Groups: map[int][]string{MetaGroup: meta}}
	for i, ms := range members {
		m.Groups[i+1] = ms
	}
	for s := range m.Slots {
		m.Slots[s] = 1 + s%len(members)
	}
	return m
}

// GroupOf returns the group owning an account.
func GroupOf(m *msg.ShardMap, account string) int { return m.Slots[Slot(account)] }
