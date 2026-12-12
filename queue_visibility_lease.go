package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the queue visibility lease.
var (
	ErrInvalidPolicy    = errors.New("invalid visibility policy")
	ErrInvalidArgument  = errors.New("invalid visibility argument")
	ErrQueueCap         = errors.New("queue capacity exhausted")
	ErrQueueMissing     = errors.New("queue not found")
	ErrLeaseCap         = errors.New("visibility lease capacity exhausted")
	ErrBatchRange       = errors.New("batch size outside the policy range")
	ErrMessageInflight  = errors.New("message already holds a visibility lease")
	ErrMessageConfirmed = errors.New("message already confirmed")
	ErrMessageMissing   = errors.New("message not found")
	ErrLeaseMissing     = errors.New("visibility lease not found")
	ErrLeaseSettled     = errors.New("visibility lease already confirmed")
	ErrLeaseExpired     = errors.New("visibility lease already expired")
	ErrVisibilityRange  = errors.New("visibility deadline outside the policy window")
	ErrVisibilityOrder  = errors.New("visibility deadline must move forward")
	ErrStaleGeneration  = errors.New("visibility lease belongs to an older generation")
	ErrFrozen           = errors.New("visibility lease table is frozen")
	ErrNotFrozen        = errors.New("visibility lease table is not frozen")
	ErrBadSnapshot      = errors.New("malformed queue visibility snapshot")
)

// Message states kept by the lease table.
const (
	MessageReady     = "ready"
	MessageInflight  = "inflight"
	MessageConfirmed = "confirmed"
)

// VisibilityPolicy bounds one queue visibility lease table. MaxCompares is the
// number of lease records one confirmation may inspect.
type VisibilityPolicy struct {
	MaxQueues     int
	MaxInflight   int
	MaxBatch      int
	MaxVisibility int
	MaxCompares   int
}

// QueueView is the externally visible state of one queue.
type QueueView struct {
	QueueID    string
	Ready      int
	Inflight   int
	Confirmed  int
	Generation uint64
}

// MessageView is the externally visible state of one queue message.
type MessageView struct {
	QueueID    string
	MessageID  string
	State      string
	Attempts   int
	LeaseID    string
	VisibleAt  int
	Generation uint64
}

// LeaseView is the externally visible state of one visibility lease.
type LeaseView struct {
	LeaseID    string
	QueueID    string
	MessageID  string
	Owner      string
	Deadline   int
	Attempts   int
	Generation uint64
	Confirmed  bool
}

// SettleView reports one confirmation of a visibility lease.
type SettleView struct {
	LeaseID   string
	QueueID   string
	MessageID string
	Owner     string
	Released  bool
	Remaining int
	Compared  int
}

// ExpireView reports the leases and messages redelivered by one expiry pass.
type ExpireView struct {
	Now         int
	Leases      int
	Queues      int
	Redelivered int
	Generation  uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	Now        int
	Generation uint64
	Released   int
	Budget     int
}

// FreezeView reports the frozen state of the lease table.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Leases     int
}

// BudgetView reports the shared in-flight budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Leases     int
	Queues     int
}

// QueueStats counts the activity of one visibility lease table.
type QueueStats struct {
	Queues   int
	Leases   int
	Messages int
	Admitted int64
	Settled  int64
	Expired  int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Rejected int64
	Compared int64
}

// messageEntry keeps one queue message and its delivery attempts.
type messageEntry struct {
	view    MessageView
	leaseID string
}

// leaseEntry keeps one visibility lease and its deadline.
type leaseEntry struct {
	view LeaseView
}

// QueueVisibilityLease hands one message at a time to one consumer and
// releases the in-flight budget on confirmation, expiry or rotation.
type QueueVisibilityLease struct {
	policy VisibilityPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	queues     map[string]int
	messages   map[string]*messageEntry
	leases     map[string]*leaseEntry
	retired    map[string]LeaseView
	stats      QueueStats
}

// NewQueueVisibilityLease builds an empty lease table with the given policy.
func NewQueueVisibilityLease(policy VisibilityPolicy) *QueueVisibilityLease {
	return &QueueVisibilityLease{
		policy:   policy,
		queues:   make(map[string]int),
		messages: make(map[string]*messageEntry),
		leases:   make(map[string]*leaseEntry),
		retired:  make(map[string]LeaseView),
	}
}

// ApplyPolicy replaces the bounds of the lease table. A rejected replacement
// leaves the previous bounds in force.
func (q *QueueVisibilityLease) ApplyPolicy(policy VisibilityPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease table was built with.
func (q *QueueVisibilityLease) Policy() VisibilityPolicy {
	return VisibilityPolicy{}
}

// FreezeState stops delivery and renewal. A frozen table keeps every lease,
// its deadline and the in-flight budget untouched.
func (q *QueueVisibilityLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen table from the state captured at freeze time.
func (q *QueueVisibilityLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease table.
func (q *QueueVisibilityLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the table currently accepts delivery.
func (q *QueueVisibilityLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease table.
func (q *QueueVisibilityLease) Stats() QueueStats {
	return QueueStats{}
}

// Budget reports the shared in-flight budget of the current generation.
func (q *QueueVisibilityLease) Budget() BudgetView {
	return BudgetView{}
}

// Snapshot exports queues, messages, leases, generation, frozen state and the
// in-flight budget as an opaque byte string. The encoding is not part of the
// API contract.
func (q *QueueVisibilityLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with an opaque snapshot after validating the
// complete payload. A malformed payload leaves the table untouched.
func (q *QueueVisibilityLease) Restore(data []byte) error {
	return errNotImplemented
}
