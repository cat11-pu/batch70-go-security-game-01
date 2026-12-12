// Package task provides a block read lease table for a shared storage volume.
// Readers of the same block share one lease, writers wait until every reader
// has gone, and every read ticket holds a slot of one read budget shared by
// the whole generation.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the block read lease table.
var (
	ErrInvalidPolicy   = errors.New("invalid lease policy")
	ErrInvalidArgument = errors.New("invalid lease argument")
	ErrBlockCap        = errors.New("block capacity exhausted")
	ErrBlockMissing    = errors.New("block not found")
	ErrTicketCap       = errors.New("read ticket capacity exhausted")
	ErrTicketExists    = errors.New("read ticket already held")
	ErrTicketMissing   = errors.New("read ticket not found")
	ErrTicketSettled   = errors.New("read ticket already settled")
	ErrDeadlineRange   = errors.New("lease deadline outside the window")
	ErrBudgetExhausted = errors.New("read slot budget exhausted")
	ErrWriterPending   = errors.New("a writer holds or awaits the block")
	ErrWaiterCap       = errors.New("writer queue is full")
	ErrNotWriting      = errors.New("block is not in a write hold")
	ErrStaleGeneration = errors.New("read ticket belongs to an older generation")
	ErrFrozen          = errors.New("lease table is frozen")
	ErrNotFrozen       = errors.New("lease table is not frozen")
	ErrBadSnapshot     = errors.New("malformed lease table snapshot")
)

// LeasePolicy bounds one block read lease table.
type LeasePolicy struct {
	MaxBlocks      int
	MaxTickets     int
	MaxReaders     int
	MaxWaiters     int
	MaxLeaseFrames int
	MaxCompares    int
}

// BlockView is the externally visible state of one block.
type BlockView struct {
	BlockID    string
	Readers    int
	Waiters    int
	WriteHold  bool
	Tickets    int
	Settled    int
	Generation uint64
}

// LeaseTicket is the admission record of one block read.
type LeaseTicket struct {
	TicketID   string
	BlockID    string
	HolderID   string
	Deadline   int
	Generation uint64
	Settled    bool
}

// SettleView reports one completed read and the writer slot it may release.
type SettleView struct {
	Ticket   LeaseTicket
	Readers  int
	Waiters  int
	Granted  bool
	Compared int
}

// ExpireView reports the tickets, blocks and writer grants of one expiry pass.
type ExpireView struct {
	Now        int
	Blocks     int
	Tickets    int
	Released   int
	Granted    int
	Generation uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	Now        int
	Generation uint64
	Blocks     int
	Tickets    int
	Budget     int
}

// FreezeView reports the frozen state of the lease table.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Blocks     int
	Tickets    int
	Readers    int
}

// BudgetView reports the shared read slot budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Blocks     int
	Tickets    int
}

// LeaseStats counts the activity of one lease table.
type LeaseStats struct {
	Blocks   int
	Tickets  int
	Admitted int64
	Settled  int64
	Expired  int64
	Released int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Granted  int64
	Rejected int64
	Compares int64
}

// blockEntry keeps one block, its live read tickets and its writer queue.
type blockEntry struct {
	view          BlockView
	live          map[string]bool
	writeDeadline int
	seq           int
}

// ticketEntry keeps one read ticket.
type ticketEntry struct {
	view LeaseTicket
}

// BlockReadLease admits shared block reads, drains readers before a writer
// takes the block, and settles every read against one budget shared by the
// generation.
type BlockReadLease struct {
	policy LeasePolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	reason     string
	blocks     map[string]*blockEntry
	tickets    map[string]*ticketEntry
	used       int
	compares   int
	stats      LeaseStats
}

// NewBlockReadLease builds an empty lease table with the given policy.
func NewBlockReadLease(policy LeasePolicy) *BlockReadLease {
	return &BlockReadLease{
		policy:  policy,
		blocks:  make(map[string]*blockEntry),
		tickets: make(map[string]*ticketEntry),
	}
}

// ApplyPolicy replaces the bounds of the lease table. A rejected replacement
// leaves the previous bounds in force.
func (l *BlockReadLease) ApplyPolicy(policy LeasePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease table was built with.
func (l *BlockReadLease) Policy() LeasePolicy {
	return LeasePolicy{}
}

// FreezeState stops new leases, renewals and writer waits. Readers already
// holding a ticket may still finish, release or expire.
func (l *BlockReadLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen lease table from the blocks it held at freeze
// time.
func (l *BlockReadLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease table.
func (l *BlockReadLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the table currently accepts new leases.
func (l *BlockReadLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease table.
func (l *BlockReadLease) Stats() LeaseStats {
	return LeaseStats{}
}

// ReadBudget reports the shared read slot budget of the current generation.
func (l *BlockReadLease) ReadBudget() BudgetView {
	return BudgetView{}
}

// Snapshot exports blocks, tickets, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (l *BlockReadLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease table with an opaque snapshot after
// validating the complete payload. A malformed payload leaves the table
// untouched.
func (l *BlockReadLease) Restore(data []byte) error {
	return errNotImplemented
}

// BlockInfo returns the public view of one block.
func (l *BlockReadLease) BlockInfo(blockID string) (BlockView, bool) {
	return BlockView{}, false
}

// ListBlocks returns every block in identifier order.
func (l *BlockReadLease) ListBlocks() []BlockView {
	return nil
}
