package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the capability lease table.
var (
	ErrInvalidPolicy   = errors.New("invalid capability policy")
	ErrInvalidArgument = errors.New("invalid capability argument")
	ErrSubjectCap      = errors.New("subject lease capacity exhausted")
	ErrLeaseCap        = errors.New("capability lease capacity exhausted")
	ErrLeaseExists     = errors.New("capability lease already granted")
	ErrLeaseMissing    = errors.New("capability lease not found")
	ErrLeaseExhausted  = errors.New("capability lease has no units left")
	ErrSubjectMissing  = errors.New("capability subject not found")
	ErrBudgetExhausted = errors.New("shared lease budget exhausted")
	ErrOverdraft       = errors.New("use event exceeds the lease units")
	ErrDeadlineRange   = errors.New("lease deadline outside the policy window")
	ErrStaleGeneration = errors.New("capability lease belongs to an older generation")
	ErrFrozen          = errors.New("capability lease table is frozen")
	ErrNotFrozen       = errors.New("capability lease table is not frozen")
	ErrBadSnapshot     = errors.New("malformed capability lease snapshot")
)

// CapabilityPolicy bounds one capability lease table. MaxCompares is the
// number of lease records one use event may inspect.
type CapabilityPolicy struct {
	MaxSubjects   int
	MaxLeases     int
	MaxPerSubject int
	LeaseBudget   int
	MaxUnits      int
	MaxTTL        int
	MaxBatch      int
	MaxCompares   int
}

// SubjectView is the externally visible state of one capability subject.
type SubjectView struct {
	SubjectID  string
	Leases     int
	Consumed   int
	Generation uint64
}

// LeaseView is the externally visible state of one capability lease.
type LeaseView struct {
	LeaseID    string
	SubjectID  string
	Capability string
	Units      int
	Consumed   int
	Deadline   int
	Generation uint64
	Exhausted  bool
}

// UseSettleView reports one use event against a capability lease.
type UseSettleView struct {
	Lease     LeaseView
	Consumed  int
	Remaining int
	Compared  int
}

// LeaseExpireView reports the subjects and leases revoked by one expiry pass.
type LeaseExpireView struct {
	Now        int
	Subjects   int
	Leases     int
	Released   int
	Generation uint64
}

// LeaseRotateView reports the new generation after a rotation.
type LeaseRotateView struct {
	Now        int
	Generation uint64
	Released   int
	Budget     int
}

// LeaseFreezeView reports the frozen state of the lease table.
type LeaseFreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Leases     int
}

// LeaseBudgetView reports the shared lease budget of the current generation.
type LeaseBudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Subjects   int
	Leases     int
}

// LeaseUsageView reports the budget consumption of one subject.
type LeaseUsageView struct {
	SubjectID  string
	Leases     int
	Consumed   int
	Remaining  int
	Generation uint64
}

// CapabilityWindowView reports the aggregate state of the lease table.
type CapabilityWindowView struct {
	Generation uint64
	Subjects   int
	Leases     int
	Granted    int
	Settled    int
	Frozen     bool
}

// CapabilityStats counts the activity of one capability lease table.
type CapabilityStats struct {
	Subjects int
	Leases   int
	Granted  int64
	Settled  int64
	Expired  int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Rejected int64
	Compares int64
}

// subjectEntry keeps one capability subject and the leases granted to it.
type subjectEntry struct {
	view   SubjectView
	leases map[string]bool
}

// leaseEntry keeps one capability lease and its running consumption.
type leaseEntry struct {
	view LeaseView
}

// CapabilityLease grants capability leases to subjects and settles their use
// events against one shared budget.
type CapabilityLease struct {
	policy CapabilityPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	subjects   map[string]*subjectEntry
	leases     map[string]*leaseEntry
	retired    map[string]LeaseView
	used       int
	stats      CapabilityStats
}

// NewCapabilityLease builds an empty lease table with the given policy.
func NewCapabilityLease(policy CapabilityPolicy) *CapabilityLease {
	return &CapabilityLease{
		policy:   policy,
		subjects: make(map[string]*subjectEntry),
		leases:   make(map[string]*leaseEntry),
		retired:  make(map[string]LeaseView),
	}
}

// ApplyPolicy replaces the bounds of the lease table. A rejected replacement
// leaves the previous bounds in force.
func (l *CapabilityLease) ApplyPolicy(policy CapabilityPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease table was built with.
func (l *CapabilityLease) Policy() CapabilityPolicy {
	return CapabilityPolicy{}
}

// Admit grants one capability lease to a subject on the current generation.
// The lease identifier is formed as subjectID+"#"+capability.
func (l *CapabilityLease) Admit(subjectID, capability string, units, ttl int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitBatch grants several capabilities to one subject as a single
// admission. The whole batch is accepted or refused without a partial grant.
func (l *CapabilityLease) AdmitBatch(subjectID string, capabilities []string, units, ttl int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// Settle charges one use event to a live lease and moves its deadline
// forward. A partially used lease keeps its remaining units.
func (l *CapabilityLease) Settle(leaseID string, amount, deadline int) (UseSettleView, error) {
	return UseSettleView{}, errNotImplemented
}

// SettleSubject charges the same use event to every live lease of one subject
// in lease identifier order. The whole batch is accepted or refused without a
// partial charge.
func (l *CapabilityLease) SettleSubject(subjectID string, amount, deadline int) ([]UseSettleView, error) {
	return nil, errNotImplemented
}

// Expire revokes every lease whose deadline is at or before the given point,
// returns its unused units to the shared budget and drops the subjects that
// become empty.
func (l *CapabilityLease) Expire(now int) (LeaseExpireView, error) {
	return LeaseExpireView{}, errNotImplemented
}

// Rotate starts a new generation, revokes every live lease of the old
// generation and clears the shared lease budget.
func (l *CapabilityLease) Rotate(now int) (LeaseRotateView, error) {
	return LeaseRotateView{}, errNotImplemented
}

// FreezeState stops granting, settlement, expiry and rotation. A frozen table
// keeps every lease and the used budget untouched.
func (l *CapabilityLease) FreezeState(reason string) (LeaseFreezeView, error) {
	return LeaseFreezeView{}, errNotImplemented
}

// ThawState resumes a frozen table from the state captured at freeze time.
func (l *CapabilityLease) ThawState(reason string) (LeaseFreezeView, error) {
	return LeaseFreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease table.
func (l *CapabilityLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the table currently accepts changes.
func (l *CapabilityLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease table.
func (l *CapabilityLease) Stats() CapabilityStats {
	return CapabilityStats{}
}

// Budget reports the shared lease budget of the current generation.
func (l *CapabilityLease) Budget() LeaseBudgetView {
	return LeaseBudgetView{}
}

// Snapshot exports subjects, leases, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (l *CapabilityLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the table untouched.
func (l *CapabilityLease) Restore(data []byte) error {
	return errNotImplemented
}

// LeaseInfo returns the public view of one capability lease.
func (l *CapabilityLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// SubjectInfo returns the public view of one capability subject.
func (l *CapabilityLease) SubjectInfo(subjectID string) (SubjectView, bool) {
	return SubjectView{}, false
}

// ListSubjects returns every live subject in identifier order.
func (l *CapabilityLease) ListSubjects() []SubjectView {
	return nil
}

// ListLeases returns every live lease of one subject in identifier order.
func (l *CapabilityLease) ListLeases(subjectID string) []LeaseView {
	return nil
}

// Usage reports the budget consumption of one capability subject.
func (l *CapabilityLease) Usage(subjectID string) (LeaseUsageView, error) {
	return LeaseUsageView{}, errNotImplemented
}

// Pending reports how many live leases still have unused units.
func (l *CapabilityLease) Pending() int {
	return 0
}

// LeaseCount reports how many live leases one subject holds.
func (l *CapabilityLease) LeaseCount(subjectID string) (int, error) {
	return 0, errNotImplemented
}

// WindowInfo reports the aggregate state of the lease table.
func (l *CapabilityLease) WindowInfo() CapabilityWindowView {
	return CapabilityWindowView{}
}
