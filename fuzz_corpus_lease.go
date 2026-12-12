package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the fuzz corpus lease.
var (
	ErrInvalidPolicy       = errors.New("invalid corpus policy")
	ErrInvalidArgument     = errors.New("invalid corpus argument")
	ErrCorpusCap           = errors.New("corpus capacity exhausted")
	ErrCorpusMissing       = errors.New("corpus not found")
	ErrCorpusBusy          = errors.New("corpus already has a live lease")
	ErrLeaseCap            = errors.New("corpus lease capacity exhausted")
	ErrLeaseExists         = errors.New("corpus lease already lent")
	ErrLeaseMissing        = errors.New("corpus lease not found")
	ErrLeaseExhausted      = errors.New("corpus lease already executed")
	ErrLeaseReturned       = errors.New("corpus lease already returned")
	ErrPriorityRange       = errors.New("lease priority outside the policy range")
	ErrRunsRange           = errors.New("lease run quota outside the policy range")
	ErrDeadlineRange       = errors.New("lease deadline outside the policy window")
	ErrLoanBudgetExhausted = errors.New("loan budget exhausted")
	ErrOverdraft           = errors.New("settlement exceeds the lease run quota")
	ErrStaleGeneration     = errors.New("corpus lease belongs to an older generation")
	ErrFrozen              = errors.New("corpus lease pool is frozen")
	ErrNotFrozen           = errors.New("corpus lease pool is not frozen")
	ErrOutstanding         = errors.New("corpus lease still has unexecuted runs")
	ErrBadSnapshot         = errors.New("malformed corpus lease snapshot")
)

// CorpusPolicy bounds one fuzz corpus lease pool. MaxCompares is the number of
// lease records one settlement may inspect.
type CorpusPolicy struct {
	MaxCorpus          int
	MaxLeases          int
	MaxLeasesPerCorpus int
	LoanBudget         int
	MaxPriority        int
	MaxRuns            int
	MaxDeadline        int
	MaxCompares        int
}

// CorpusView is the externally visible state of one corpus key.
type CorpusView struct {
	CorpusID   string
	Leases     int
	Executed   int
	Reserved   int
	Generation uint64
}

// LeaseView is the externally visible state of one corpus lease.
type LeaseView struct {
	LeaseID    string
	CorpusID   string
	Priority   int
	Runs       int
	Executed   int
	Deadline   int
	Generation uint64
	Returned   bool
}

// SettleView reports one settlement against a corpus lease.
type SettleView struct {
	Lease     LeaseView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the corpus keys and leases returned by one expiry pass.
type ExpireView struct {
	Now        int
	Corpus     int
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

// FreezeView reports the frozen state of the pool.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Leases     int
}

// BudgetView reports the shared loan budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Corpus     int
	Leases     int
}

// UsageView reports the budget consumption of one corpus key.
type UsageView struct {
	CorpusID   string
	Leases     int
	Reserved   int
	Executed   int
	Remaining  int
	Generation uint64
}

// WindowView reports the aggregate state of the current lease window.
type WindowView struct {
	Generation uint64
	Corpus     int
	Leases     int
	Borrowed   int
	Executed   int
	Frozen     bool
}

// LeaseStats counts the activity of one corpus lease pool.
type LeaseStats struct {
	Corpus   int
	Leases   int
	Admitted int64
	Settled  int64
	Expired  int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Renewed  int64
	Rejected int64
	Compared int64
}

// corpusEntry keeps one corpus key and the leases lent under it.
type corpusEntry struct {
	view   CorpusView
	leases map[string]bool
}

// leaseEntry keeps one corpus lease and its running execution.
type leaseEntry struct {
	view LeaseView
}

// FuzzCorpusLease lends one corpus lease per corpus key and settles executed
// runs against one shared loan budget.
type FuzzCorpusLease struct {
	policy CorpusPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	corpus     map[string]*corpusEntry
	leases     map[string]*leaseEntry
	used       int
	stats      LeaseStats
}

// NewFuzzCorpusLease builds an empty pool with the given policy.
func NewFuzzCorpusLease(policy CorpusPolicy) *FuzzCorpusLease {
	return &FuzzCorpusLease{
		policy: policy,
		corpus: make(map[string]*corpusEntry),
		leases: make(map[string]*leaseEntry),
	}
}

// ApplyPolicy replaces the bounds of the pool. A rejected replacement leaves
// the previous bounds in force.
func (p *FuzzCorpusLease) ApplyPolicy(policy CorpusPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the pool was built with.
func (p *FuzzCorpusLease) Policy() CorpusPolicy {
	return CorpusPolicy{}
}

// FreezeState stops lending, settlement, renewal, return, expiry and rotation.
// A frozen pool keeps every lease and the used loan budget untouched.
func (p *FuzzCorpusLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen pool from the state captured at freeze time.
func (p *FuzzCorpusLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the pool.
func (p *FuzzCorpusLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the pool currently accepts changes.
func (p *FuzzCorpusLease) Frozen() bool {
	return false
}

// Stats reports the counters of the pool.
func (p *FuzzCorpusLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared loan budget of the current generation.
func (p *FuzzCorpusLease) Budget() BudgetView {
	return BudgetView{}
}

// Snapshot exports corpus keys, leases, generation, frozen state and budget as
// an opaque byte string. The encoding is not part of the API contract.
func (p *FuzzCorpusLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pool with an opaque snapshot after validating the
// complete payload. A malformed payload leaves the pool untouched.
func (p *FuzzCorpusLease) Restore(data []byte) error {
	return errNotImplemented
}
