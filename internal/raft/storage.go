package raft

import "github.com/xiaobaowan1988/distributed-system/internal/msg"

// Storage holds what a node must not forget across a crash: its term, its
// vote (so it never votes twice in one term) and its log. A real node
// writes these to disk and fsyncs before answering; the simulator keeps a
// MemoryStorage outside the actor so it survives Crash/Restart.
type Storage interface {
	HardState() (term uint64, vote string)
	SetHardState(term uint64, vote string)
	LastIndex() uint64
	// Entry returns entry i (1-based, i <= LastIndex()).
	Entry(i uint64) msg.Entry
	Append(entries []msg.Entry)
	// TruncateFrom removes entry i and everything after it.
	TruncateFrom(i uint64)
}

// MemoryStorage is a Storage in memory.
type MemoryStorage struct {
	term uint64
	vote string
	log  []msg.Entry
}

// NewMemoryStorage returns an empty storage.
func NewMemoryStorage() *MemoryStorage { return &MemoryStorage{} }

func (s *MemoryStorage) HardState() (uint64, string)        { return s.term, s.vote }
func (s *MemoryStorage) SetHardState(term uint64, v string) { s.term, s.vote = term, v }
func (s *MemoryStorage) LastIndex() uint64                  { return uint64(len(s.log)) }
func (s *MemoryStorage) Entry(i uint64) msg.Entry           { return s.log[i-1] }
func (s *MemoryStorage) Append(es []msg.Entry)              { s.log = append(s.log, es...) }
func (s *MemoryStorage) TruncateFrom(i uint64)              { s.log = s.log[:i-1] }
