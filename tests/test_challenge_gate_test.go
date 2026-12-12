package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-security-challenge-admission"
)

func testGatePolicy() impl.GatePolicy {
	return impl.GatePolicy{
		MaxSubjects:          8,
		MaxPendingPerSubject: 4,
		MaxPending:           16,
		AttemptBudget:        5,
		MaxComparePerSettle:  6,
		ChallengeTTL:         30,
	}
}

func admitTestChallenge(t *testing.T, g *impl.ChallengeGate, subject, proof string, ttl int) impl.ChallengeView {
	t.Helper()
	view, err := g.Admit(subject, proof, ttl)
	if err != nil {
		t.Fatalf("Admit(%q, %q, %d) failed: %v", subject, proof, ttl, err)
	}
	return view
}

func settleTestChallenge(t *testing.T, g *impl.ChallengeGate, challengeID, response string) impl.GrantView {
	t.Helper()
	view, err := g.Settle(challengeID, response)
	if err != nil {
		t.Fatalf("Settle(%q) failed: %v", challengeID, err)
	}
	return view
}

func TestApplyPolicyReplacesGateBounds(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	if got := g.Policy(); got != testGatePolicy() {
		t.Fatalf("Policy() = %+v, want the constructor bounds", got)
	}
	next := impl.GatePolicy{
		MaxSubjects:          20,
		MaxPendingPerSubject: 8,
		MaxPending:           40,
		AttemptBudget:        10,
		MaxComparePerSettle:  8,
		ChallengeTTL:         60,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy failed: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	cases := []impl.GatePolicy{
		{MaxSubjects: 0, MaxPendingPerSubject: 4, MaxPending: 16, AttemptBudget: 5, MaxComparePerSettle: 6, ChallengeTTL: 30},
		{MaxSubjects: 8, MaxPendingPerSubject: 0, MaxPending: 16, AttemptBudget: 5, MaxComparePerSettle: 6, ChallengeTTL: 30},
		{MaxSubjects: 8, MaxPendingPerSubject: 4, MaxPending: 0, AttemptBudget: 5, MaxComparePerSettle: 6, ChallengeTTL: 30},
		{MaxSubjects: 8, MaxPendingPerSubject: 4, MaxPending: 16, AttemptBudget: 0, MaxComparePerSettle: 6, ChallengeTTL: 30},
		{MaxSubjects: 8, MaxPendingPerSubject: 4, MaxPending: 16, AttemptBudget: 5, MaxComparePerSettle: 0, ChallengeTTL: 30},
		{MaxSubjects: 8, MaxPendingPerSubject: 4, MaxPending: 16, AttemptBudget: 5, MaxComparePerSettle: 6, ChallengeTTL: 0},
	}
	for n, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyPolicy(%+v) error = %v, want ErrInvalidArgument", n, policy, err)
		}
	}
	if got := g.Policy(); got != testGatePolicy() {
		t.Fatalf("Policy() = %+v, want the original bounds", got)
	}
}

func TestAdmitIssuesChallengeAtGenerationOne(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	challenge := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	if challenge.ChallengeID == "" || challenge.Subject != "alice" || challenge.Generation != 1 {
		t.Fatalf("challenge = %+v, want an identified generation one challenge", challenge)
	}
	if challenge.State != impl.ChallengePending || challenge.ExpiresAt != 30 {
		t.Fatalf("challenge = %+v, want the pending state with a 30 tick lifetime", challenge)
	}
	subject, ok := g.SubjectOf("alice")
	if !ok || subject.Generation != 1 || subject.State != impl.SubjectActive {
		t.Fatalf("subject = %+v/%v, want an active generation one subject", subject, ok)
	}
	if subject.Pending != 1 || subject.Budget != 5 {
		t.Fatalf("subject = %+v, want one pending challenge and a full budget", subject)
	}
	if stored, ok := g.ChallengeOf(challenge.ChallengeID); !ok || stored.State != impl.ChallengePending {
		t.Fatalf("ChallengeOf = %+v/%v, want the pending challenge", stored, ok)
	}
	if list := g.ChallengesOf("alice"); len(list) != 1 || list[0].ChallengeID != challenge.ChallengeID {
		t.Fatalf("ChallengesOf = %+v, want the pending challenge", list)
	}
	if count := g.ChallengeCount(); count != 1 {
		t.Fatalf("ChallengeCount = %d, want 1", count)
	}
}

func TestAdmitRejectsEmptySubjectAndMissingProof(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	if _, err := g.Admit("", "proof", 30); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty subject error = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("alice", "", 30); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("missing proof error = %v, want ErrInvalidArgument", err)
	}
	if count := g.ChallengeCount(); count != 0 {
		t.Fatalf("ChallengeCount after rejected admissions = %d, want 0", count)
	}
}

func TestSettleAcceptsMatchingProofAndIssuesGrant(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	challenge := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	grant := settleTestChallenge(t, g, challenge.ChallengeID, "proof-alice")
	if grant.GrantID == "" || grant.ChallengeID != challenge.ChallengeID || grant.Subject != "alice" {
		t.Fatalf("grant = %+v, want a grant bound to the challenge and subject", grant)
	}
	if grant.Generation != 1 || grant.State != impl.GrantActive {
		t.Fatalf("grant = %+v, want generation one in the active state", grant)
	}
	if stored, ok := g.GrantOf(grant.GrantID); !ok || stored.State != impl.GrantActive {
		t.Fatalf("GrantOf = %+v/%v, want the active grant", stored, ok)
	}
	if stored, ok := g.ChallengeOf(challenge.ChallengeID); !ok || stored.State != impl.ChallengeSettled {
		t.Fatalf("ChallengeOf = %+v/%v, want the settled challenge", stored, ok)
	}
	if count := g.GrantCount(); count != 1 {
		t.Fatalf("GrantCount = %d, want 1", count)
	}
	if list := g.GrantsOf("alice"); len(list) != 1 || list[0].GrantID != grant.GrantID {
		t.Fatalf("GrantsOf = %+v, want the issued grant", list)
	}
}

func TestSettleRejectsMismatchedProof(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	challenge := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	if _, err := g.Settle(challenge.ChallengeID, "proof-other"); !errors.Is(err, impl.ErrProofMismatch) {
		t.Fatalf("mismatched proof error = %v, want ErrProofMismatch", err)
	}
	if stored, ok := g.ChallengeOf(challenge.ChallengeID); !ok || stored.State != impl.ChallengePending {
		t.Fatalf("challenge after mismatched proof = %+v/%v, want it still pending", stored, ok)
	}
	if count := g.GrantCount(); count != 0 {
		t.Fatalf("GrantCount after mismatched proof = %d, want 0", count)
	}
}

func TestSettleRejectsRepeatedAnswer(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	challenge := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	settleTestChallenge(t, g, challenge.ChallengeID, "proof-alice")
	if _, err := g.Settle(challenge.ChallengeID, "proof-alice"); !errors.Is(err, impl.ErrChallengeSettled) {
		t.Fatalf("repeated answer error = %v, want ErrChallengeSettled", err)
	}
	if count := g.GrantCount(); count != 1 {
		t.Fatalf("GrantCount after repeated answer = %d, want 1", count)
	}
}

func TestExpireClosesChallenge(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	challenge := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	expired, err := g.Expire(challenge.ChallengeID)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if expired.State != impl.ChallengeExpired {
		t.Fatalf("challenge = %+v, want the expired state", expired)
	}
	if _, err := g.Settle(challenge.ChallengeID, "proof-alice"); !errors.Is(err, impl.ErrChallengeExpired) {
		t.Fatalf("answer after expiry error = %v, want ErrChallengeExpired", err)
	}
}

func TestExpireDueSweepsExpiredChallenges(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	first := admitTestChallenge(t, g, "alice", "proof-alice", 10)
	second := admitTestChallenge(t, g, "bob", "proof-bob", 30)
	if removed := g.ExpireDue(20); removed != 1 {
		t.Fatalf("ExpireDue(20) = %d, want 1", removed)
	}
	if stored, ok := g.ChallengeOf(first.ChallengeID); !ok || stored.State != impl.ChallengeExpired {
		t.Fatalf("first challenge = %+v/%v, want the expired state", stored, ok)
	}
	if stored, ok := g.ChallengeOf(second.ChallengeID); !ok || stored.State != impl.ChallengePending {
		t.Fatalf("second challenge = %+v/%v, want the pending state", stored, ok)
	}
}

func TestRotateInvalidatesPendingChallenges(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	challenge := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	rotated, err := g.Rotate("alice")
	if err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if rotated.Generation != 2 || rotated.State != impl.SubjectActive {
		t.Fatalf("subject = %+v, want generation two in the active state", rotated)
	}
	if _, err := g.Settle(challenge.ChallengeID, "proof-alice"); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("answer after rotation error = %v, want ErrGenerationMismatch", err)
	}
}

func TestSettleConsumesBudgetOnce(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	challenge := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	settleTestChallenge(t, g, challenge.ChallengeID, "proof-alice")
	budget, ok := g.BudgetOf("alice")
	if !ok || budget.Remaining != 4 {
		t.Fatalf("BudgetOf = %+v/%v, want four attempts left", budget, ok)
	}
	if _, err := g.Settle(challenge.ChallengeID, "proof-alice"); !errors.Is(err, impl.ErrChallengeSettled) {
		t.Fatalf("repeated answer error = %v, want ErrChallengeSettled", err)
	}
	budget, ok = g.BudgetOf("alice")
	if !ok || budget.Remaining != 4 {
		t.Fatalf("BudgetOf after repeated answer = %+v/%v, want the budget charged once", budget, ok)
	}
}

func TestFreezeStateThawStateRoundTrip(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	first := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	second := admitTestChallenge(t, g, "alice", "proof-alice", 30)
	grant := settleTestChallenge(t, g, first.ChallengeID, "proof-alice")
	data, err := g.FreezeState()
	if err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	restored := impl.NewChallengeGate(testGatePolicy())
	if err := restored.ThawState(data); err != nil {
		t.Fatalf("ThawState failed: %v", err)
	}
	subject, ok := restored.SubjectOf("alice")
	if !ok || subject.Generation != 1 || subject.State != impl.SubjectActive {
		t.Fatalf("restored subject = %+v/%v, want the active generation one subject", subject, ok)
	}
	if subject.Pending != 1 || subject.Budget != 4 {
		t.Fatalf("restored subject = %+v, want one pending challenge and four attempts", subject)
	}
	if stored, ok := restored.ChallengeOf(first.ChallengeID); !ok || stored.State != impl.ChallengeSettled {
		t.Fatalf("restored settled challenge = %+v/%v, want the settled state", stored, ok)
	}
	if stored, ok := restored.ChallengeOf(second.ChallengeID); !ok || stored.State != impl.ChallengePending {
		t.Fatalf("restored pending challenge = %+v/%v, want the pending state", stored, ok)
	}
	if stored, ok := restored.GrantOf(grant.GrantID); !ok || stored.State != impl.GrantActive {
		t.Fatalf("restored grant = %+v/%v, want the active grant", stored, ok)
	}
	if budget, ok := restored.BudgetOf("alice"); !ok || budget.Remaining != 4 {
		t.Fatalf("restored budget = %+v/%v, want four attempts", budget, ok)
	}
	settleTestChallenge(t, restored, second.ChallengeID, "proof-alice")
	budget, ok := restored.BudgetOf("alice")
	if !ok || budget.Remaining != 3 {
		t.Fatalf("budget after restored settlement = %+v/%v, want three attempts", budget, ok)
	}
}

func TestThawStateRejectsMalformedState(t *testing.T) {
	g := impl.NewChallengeGate(testGatePolicy())
	admitTestChallenge(t, g, "alice", "proof-alice", 30)
	data, err := g.FreezeState()
	if err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if err := g.ThawState(nil); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("nil snapshot error = %v, want ErrBadState", err)
	}
	if err := g.ThawState(data[:len(data)/2]); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadState", err)
	}
	if err := g.ThawState([]byte("{not-a-gate")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadState", err)
	}
	if count := g.SubjectCount(); count != 1 {
		t.Fatalf("SubjectCount after rejected snapshots = %d, want 1", count)
	}
	if count := g.ChallengeCount(); count != 1 {
		t.Fatalf("ChallengeCount after rejected snapshots = %d, want 1", count)
	}
}

func TestConcurrentDistinctChallengesSettle(t *testing.T) {
	policy := testGatePolicy()
	policy.MaxSubjects = 16
	policy.MaxPending = 64
	g := impl.NewChallengeGate(policy)
	const workers = 8
	challenges := make([]string, workers)
	responses := make([]string, workers)
	for n := 0; n < workers; n++ {
		subject := fmt.Sprintf("user-%02d", n)
		proof := "proof-" + subject
		challenges[n] = admitTestChallenge(t, g, subject, proof, 30).ChallengeID
		responses[n] = proof
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for n := 0; n < workers; n++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Settle(challenges[n], responses[n])
		}(n)
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Fatalf("settle %d failed: %v", n, err)
		}
	}
	if count := g.GrantCount(); count != workers {
		t.Fatalf("GrantCount = %d, want %d", count, workers)
	}
	for n := 0; n < workers; n++ {
		subject := fmt.Sprintf("user-%02d", n)
		view, ok := g.SubjectOf(subject)
		if !ok || view.Generation != 1 || view.Pending != 0 || view.Budget != 4 {
			t.Fatalf("subject %d = %+v/%v, want one settled challenge and four attempts", n, view, ok)
		}
	}
}

func TestWideScaleChallengeAdmission(t *testing.T) {
	policy := testGatePolicy()
	policy.MaxSubjects = 2000
	policy.MaxPending = 2000
	g := impl.NewChallengeGate(policy)
	const subjects = 1500
	for n := 0; n < subjects; n++ {
		subject := fmt.Sprintf("user-%04d", n)
		proof := "proof-" + subject
		challenge := admitTestChallenge(t, g, subject, proof, 30)
		settleTestChallenge(t, g, challenge.ChallengeID, proof)
	}
	if count := g.SubjectCount(); count != subjects {
		t.Fatalf("SubjectCount = %d, want %d", count, subjects)
	}
	if count := g.GrantCount(); count != subjects {
		t.Fatalf("GrantCount = %d, want %d", count, subjects)
	}
	if stats := g.Stats(); stats.Subjects != subjects || stats.Pending != 0 {
		t.Fatalf("Stats = %+v, want %d subjects and no pending challenge", stats, subjects)
	}
}
