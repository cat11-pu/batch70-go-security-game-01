package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the challenge admission gate.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrSubjectCap         = errors.New("subject capacity exhausted")
	ErrSubjectSuspended   = errors.New("subject suspended")
	ErrSubjectState       = errors.New("subject state does not allow the operation")
	ErrChallengeUnknown   = errors.New("challenge not found")
	ErrChallengeCap       = errors.New("challenge capacity exhausted")
	ErrChallengeSettled   = errors.New("challenge already settled")
	ErrChallengeExpired   = errors.New("challenge expired")
	ErrProofMismatch      = errors.New("response does not match the admitted proof")
	ErrGenerationMismatch = errors.New("challenge generation does not match the subject")
	ErrBudgetExhausted    = errors.New("attempt budget exhausted")
	ErrGrantUnknown       = errors.New("grant not found")
	ErrGrantRevoked       = errors.New("grant already revoked")
	ErrBadState           = errors.New("malformed state")
)

// Subject, challenge and grant states.
const (
	SubjectActive    = "active"
	SubjectSuspended = "suspended"

	ChallengePending = "pending"
	ChallengeSettled = "settled"
	ChallengeExpired = "expired"

	GrantActive  = "active"
	GrantRevoked = "revoked"
)

// GatePolicy bounds one challenge admission gate. MaxSubjects is the number of
// enrolled subjects, MaxPendingPerSubject and MaxPending cap the outstanding
// challenges, AttemptBudget is the number of proofs one subject may spend,
// MaxComparePerSettle the records one settlement may inspect, and
// ChallengeTTL the default lifetime of a challenge.
type GatePolicy struct {
	MaxSubjects          int
	MaxPendingPerSubject int
	MaxPending           int
	AttemptBudget        int
	MaxComparePerSettle  int
	ChallengeTTL         int
}

// SubjectView is the externally visible state of one subject.
type SubjectView struct {
	Subject    string
	Generation int
	State      string
	Pending    int
	Budget     int
}

// ChallengeView is the externally visible state of one pending challenge.
type ChallengeView struct {
	ChallengeID string
	Subject     string
	Generation  int
	State       string
	ExpiresAt   int
}

// GrantView is the externally visible state of one admission grant.
type GrantView struct {
	GrantID     string
	ChallengeID string
	Subject     string
	Generation  int
	State       string
}

// BudgetView reports the attempts left on one subject.
type BudgetView struct {
	Subject   string
	Remaining int
}

// GateStats reports the counters kept by the gate.
type GateStats struct {
	Subjects int
	Pending  int
	Grants   int
}

// subjectEntry keeps one subject, its secret generation and its budget.
type subjectEntry struct {
	view   SubjectView
	budget int
}

// challengeEntry keeps one challenge and the digest of its admitted proof.
type challengeEntry struct {
	view   ChallengeView
	digest string
}

// ChallengeGate issues single-use challenges, settles a response against the
// proof admitted with the challenge, and accounts each settlement against the
// subject budget and secret generation.
type ChallengeGate struct {
	policy     GatePolicy
	mu         sync.Mutex
	seq        uint64
	subjects   map[string]*subjectEntry
	challenges map[string]*challengeEntry
	grants     map[string]*GrantView
	order      []string
}

// NewChallengeGate builds an empty gate with the given bounds.
func NewChallengeGate(policy GatePolicy) *ChallengeGate {
	return &ChallengeGate{
		policy:     policy,
		subjects:   make(map[string]*subjectEntry),
		challenges: make(map[string]*challengeEntry),
		grants:     make(map[string]*GrantView),
	}
}

// ApplyPolicy replaces the bounds of the gate. Every bound must be positive; a
// rejected update leaves the previous bounds in place.
func (g *ChallengeGate) ApplyPolicy(policy GatePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the gate was built with.
func (g *ChallengeGate) Policy() GatePolicy {
	return GatePolicy{}
}

// Admit enrolls a subject when needed and issues one challenge bound to the
// presented proof.
func (g *ChallengeGate) Admit(subject, proof string, ttl int) (ChallengeView, error) {
	return ChallengeView{}, errNotImplemented
}

// ChallengeOf returns the public view of one challenge.
func (g *ChallengeGate) ChallengeOf(challengeID string) (ChallengeView, bool) {
	return ChallengeView{}, false
}

// ChallengesOf lists the challenges of one subject in issue order.
func (g *ChallengeGate) ChallengesOf(subject string) []ChallengeView {
	return nil
}

// ChallengeCount reports how many challenges the gate has issued.
func (g *ChallengeGate) ChallengeCount() int {
	return 0
}

// Settle checks one response and, on success, issues a single admission grant.
func (g *ChallengeGate) Settle(challengeID, response string) (GrantView, error) {
	return GrantView{}, errNotImplemented
}

// Expire ends one pending challenge without issuing a grant.
func (g *ChallengeGate) Expire(challengeID string) (ChallengeView, error) {
	return ChallengeView{}, errNotImplemented
}

// ExpireDue ends every pending challenge whose lifetime ends at or before the
// given tick and reports how many challenges were ended.
func (g *ChallengeGate) ExpireDue(tick int) int {
	return 0
}

// GrantOf returns the public view of one admission grant.
func (g *ChallengeGate) GrantOf(grantID string) (GrantView, bool) {
	return GrantView{}, false
}

// GrantsOf lists the grants of one subject in issue order.
func (g *ChallengeGate) GrantsOf(subject string) []GrantView {
	return nil
}

// GrantCount reports how many admission grants the gate has issued.
func (g *ChallengeGate) GrantCount() int {
	return 0
}

// RevokeGrant withdraws one admission grant.
func (g *ChallengeGate) RevokeGrant(grantID string) (GrantView, error) {
	return GrantView{}, errNotImplemented
}

// Rotate advances the secret generation of one subject and invalidates the
// challenges issued under the previous generation.
func (g *ChallengeGate) Rotate(subject string) (SubjectView, error) {
	return SubjectView{}, errNotImplemented
}

// SubjectOf returns the public view of one enrolled subject.
func (g *ChallengeGate) SubjectOf(subject string) (SubjectView, bool) {
	return SubjectView{}, false
}

// Subjects lists every enrolled subject in enrollment order.
func (g *ChallengeGate) Subjects() []SubjectView {
	return nil
}

// SubjectCount reports how many subjects are enrolled.
func (g *ChallengeGate) SubjectCount() int {
	return 0
}

// BudgetOf reports the attempts left on one subject.
func (g *ChallengeGate) BudgetOf(subject string) (BudgetView, bool) {
	return BudgetView{}, false
}

// Replenish adds attempts to one subject's budget up to the policy ceiling.
func (g *ChallengeGate) Replenish(subject string, amount int) (SubjectView, error) {
	return SubjectView{}, errNotImplemented
}

// Suspend stops a subject from starting or settling challenges.
func (g *ChallengeGate) Suspend(subject string) (SubjectView, error) {
	return SubjectView{}, errNotImplemented
}

// Resume lets a suspended subject start and settle challenges again.
func (g *ChallengeGate) Resume(subject string) (SubjectView, error) {
	return SubjectView{}, errNotImplemented
}

// FreezeState returns an opaque snapshot of the gate. Only identifiers,
// counters, policy and statistics are part of the snapshot contract.
func (g *ChallengeGate) FreezeState() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawState restores a snapshot produced by FreezeState. A malformed snapshot
// is rejected without changing the current gate.
func (g *ChallengeGate) ThawState(data []byte) error {
	return errNotImplemented
}

// Stats returns the counters kept by the gate.
func (g *ChallengeGate) Stats() GateStats {
	return GateStats{}
}
