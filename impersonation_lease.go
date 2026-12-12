package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the impersonation lease.
var (
	ErrInvalidPolicy   = errors.New("invalid delegation policy")
	ErrInvalidArgument = errors.New("invalid delegation argument")
	ErrLeaseCap        = errors.New("delegation lease capacity exhausted")
	ErrLeaseMissing    = errors.New("delegation lease not found")
	ErrApprovalCap     = errors.New("approval ticket capacity exhausted")
	ErrApprovalMissing = errors.New("approval ticket not found")
	ErrApprovalSettled = errors.New("approval ticket already settled")
	ErrBudgetExhausted = errors.New("delegation budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the approved duration")
	ErrStaleGeneration = errors.New("approval ticket belongs to an older generation")
	ErrLevelRange      = errors.New("delegation level outside the policy range")
	ErrTTLRange        = errors.New("approval lifetime outside the policy window")
	ErrFrozen          = errors.New("impersonation lease is frozen")
	ErrNotFrozen       = errors.New("impersonation lease is not frozen")
	ErrBadSnapshot     = errors.New("malformed impersonation lease snapshot")
)

// LeasePolicy bounds one impersonation lease.
type LeasePolicy struct {
	MaxLeases      int
	MaxApprovals   int
	MaxPerLease    int
	ApprovalBudget int
	MaxLevel       int
	MaxTTL         int
	MaxCompares    int
}

// LeaseView is the externally visible state of one delegation lease.
type LeaseView struct {
	LeaseID    string
	OperatorID string
	TargetID   string
	Level      int
	Approvals  int
	Settled    int
	Generation uint64
}

// ApprovalView is the externally visible state of one approval ticket.
type ApprovalView struct {
	ApprovalID string
	LeaseID    string
	Units      int
	Consumed   int
	Expiry     int
	Generation uint64
	Settled    bool
}

// SettleView reports one settlement against an approval ticket.
type SettleView struct {
	Approval  ApprovalView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the approvals and leases released by one expiry pass.
type ExpireView struct {
	Now        int
	Approvals  int
	Leases     int
	Released   int
	Generation uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	Now        int
	Generation uint64
	Released   int
	Budget     int
}

// FreezeView reports the frozen state of the lease set.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Approvals  int
}

// BudgetView reports the shared delegation budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Leases     int
	Approvals  int
}

// UsageView reports the budget consumption of one delegation lease.
type UsageView struct {
	LeaseID    string
	Approvals  int
	Reserved   int
	Settled    int
	Remaining  int
	Generation uint64
}

// DelegationView reports the aggregate state of the current generation.
type DelegationView struct {
	Generation uint64
	Leases     int
	Approvals  int
	Admitted   int
	Settled    int
	Frozen     bool
}

// LeaseStats counts the activity of one impersonation lease set.
type LeaseStats struct {
	Leases    int
	Approvals int
	Admitted  int64
	Settled   int64
	Expired   int64
	Rotated   int64
	Frozen    int64
	Thawed    int64
	Raised    int64
	Revoked   int64
	Rejected  int64
	Compared  int64
}

// leaseEntry keeps one delegation lease and its live approval tickets.
type leaseEntry struct {
	view      LeaseView
	approvals map[string]bool
}

// approvalEntry keeps one approval ticket and its remaining authorized
// duration.
type approvalEntry struct {
	view ApprovalView
}

// ImpersonationLease admits approval tickets for delegated operations and
// settles their duration against one shared budget.
type ImpersonationLease struct {
	policy LeasePolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	leases     map[string]*leaseEntry
	approvals  map[string]*approvalEntry
	retired    map[string]ApprovalView
	used       int
	stats      LeaseStats
}

// NewImpersonationLease builds an empty lease set with the given policy.
func NewImpersonationLease(policy LeasePolicy) *ImpersonationLease {
	return &ImpersonationLease{
		policy:    policy,
		leases:    make(map[string]*leaseEntry),
		approvals: make(map[string]*approvalEntry),
		retired:   make(map[string]ApprovalView),
	}
}

// ApplyPolicy replaces the bounds of the lease set. A rejected replacement
// leaves the previous bounds in force.
func (l *ImpersonationLease) ApplyPolicy(policy LeasePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease set was built with.
func (l *ImpersonationLease) Policy() LeasePolicy {
	return LeasePolicy{}
}

// FreezeState stops delegation, settlement, expiry and rotation. A frozen
// lease set keeps every approval ticket and the used budget untouched.
func (l *ImpersonationLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen lease set from the state captured at freeze time.
func (l *ImpersonationLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease set.
func (l *ImpersonationLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the lease set currently accepts changes.
func (l *ImpersonationLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease set.
func (l *ImpersonationLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared delegation budget of the current generation.
func (l *ImpersonationLease) Budget() BudgetView {
	return BudgetView{}
}
