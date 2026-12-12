package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-impersonation-lease"
)

func delegationPolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxLeases:      8,
		MaxApprovals:   16,
		MaxPerLease:    1,
		ApprovalBudget: 1000,
		MaxLevel:       10,
		MaxTTL:         600,
		MaxCompares:    64,
	}
}

func delegate(t *testing.T, l *impl.ImpersonationLease, operatorID, targetID string, level, units, ttl int) impl.ApprovalView {
	t.Helper()
	approval, err := l.Admit(operatorID, targetID, level, units, ttl)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", operatorID, targetID, level, units, ttl, err)
	}
	return approval
}

// Policy scenarios replace the bounds of a delegation lease set and keep the
// previous bounds when a replacement is rejected.
func TestLeasePolicySwapAndRejectionKeepOldBounds(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	next := impl.LeasePolicy{
		MaxLeases:      12,
		MaxApprovals:   24,
		MaxPerLease:    2,
		ApprovalBudget: 1500,
		MaxLevel:       12,
		MaxTTL:         900,
		MaxCompares:    96,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	rejected := []impl.LeasePolicy{
		{MaxLeases: 0, MaxApprovals: 24, MaxPerLease: 2, ApprovalBudget: 1500, MaxLevel: 12, MaxTTL: 900, MaxCompares: 96},
		{MaxLeases: 12, MaxApprovals: 0, MaxPerLease: 2, ApprovalBudget: 1500, MaxLevel: 12, MaxTTL: 900, MaxCompares: 96},
		{MaxLeases: 12, MaxApprovals: 24, MaxPerLease: 0, ApprovalBudget: 1500, MaxLevel: 12, MaxTTL: 900, MaxCompares: 96},
		{MaxLeases: 12, MaxApprovals: 24, MaxPerLease: 2, ApprovalBudget: 0, MaxLevel: 12, MaxTTL: 900, MaxCompares: 96},
		{MaxLeases: 12, MaxApprovals: 24, MaxPerLease: 2, ApprovalBudget: 1500, MaxLevel: 12, MaxTTL: 900, MaxCompares: 0},
	}
	for i, policy := range rejected {
		if err := l.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

// Admission scenarios issue an approval ticket under a delegation lease and
// reserve its duration from the shared budget.
func TestAdmitIssuesApprovalTicketAndReservesUnits(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	approval := delegate(t, l, "operator-ops", "service-billing", 5, 120, 90)
	if approval.ApprovalID == "" || approval.LeaseID == "" || approval.Units != 120 || approval.Generation != 1 || approval.Settled {
		t.Fatalf("Admit = %+v, want a live generation-one approval", approval)
	}
	if approval.Consumed != 0 || approval.Expiry != 90 {
		t.Fatalf("Admit = %+v, want a fresh approval with the requested expiry", approval)
	}
	lease, ok := l.LeaseInfo(approval.LeaseID)
	if !ok || lease.OperatorID != "operator-ops" || lease.TargetID != "service-billing" || lease.Approvals != 1 || lease.Generation != 1 {
		t.Fatalf("LeaseInfo = %+v/%v, want one live approval at generation one", lease, ok)
	}
	if budget := l.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 1 || budget.Approvals != 1 {
		t.Fatalf("Budget = %+v, want the untouched delegation budget", budget)
	}
	if info := l.DelegationInfo(); info.Generation != 1 || info.Leases != 1 || info.Approvals != 1 || info.Frozen {
		t.Fatalf("DelegationInfo = %+v, want one live approval", info)
	}
	if stats := l.Stats(); stats.Admitted != 1 || stats.Leases != 1 || stats.Approvals != 1 {
		t.Fatalf("Stats = %+v, want one admitted approval", stats)
	}
}

func TestAdmitRejectsSecondApprovalAndBadRanges(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	delegate(t, l, "operator-db", "service-db", 3, 80, 60)
	if _, err := l.Admit("operator-db", "service-db", 3, 40, 60); !errors.Is(err, impl.ErrApprovalCap) {
		t.Fatalf("second approval on the same lease = %v, want ErrApprovalCap", err)
	}
	if _, err := l.Admit("operator-db", "service-db", 99, 40, 60); !errors.Is(err, impl.ErrLevelRange) {
		t.Fatalf("level over the policy range = %v, want ErrLevelRange", err)
	}
	if _, err := l.Admit("operator-db", "service-db", 4, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero duration = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("operator-db", "service-db", 4, 40, 0); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("expiry at point zero = %v, want ErrTTLRange", err)
	}
	if _, err := l.Admit("operator-db", "service-db", 4, 40, 601); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("expiry past the policy window = %v, want ErrTTLRange", err)
	}
	if _, err := l.Admit("", "service-db", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty operator = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("operator-db", "", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty target = %v, want ErrInvalidArgument", err)
	}
	if lease, ok := l.LeaseInfo("operator-db"); ok || lease.Approvals != 0 {
		t.Fatalf("LeaseInfo after rejected admissions = %+v/%v, want no lease", lease, ok)
	}
	if stats := l.Stats(); stats.Rejected != 7 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want seven rejections and one admission", stats)
	}
}

func TestAdmitChainHonoursPerLeaseCeiling(t *testing.T) {
	policy := delegationPolicy()
	policy.MaxLeases = 4
	policy.MaxApprovals = 8
	policy.MaxPerLease = 3
	l := impl.NewImpersonationLease(policy)
	chain, err := l.AdmitChain("operator-batch", "service-batch", 3, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitChain: %v", err)
	}
	if len(chain) != 3 {
		t.Fatalf("AdmitChain returned %d approvals, want 3", len(chain))
	}
	for i, approval := range chain {
		if approval.LeaseID != chain[0].LeaseID || approval.Units != 50 || approval.Settled {
			t.Fatalf("AdmitChain approval %d = %+v, want a live batch approval", i, approval)
		}
	}
	if _, err := l.AdmitChain("operator-batch", "service-batch", 1, 4, 50, 120); !errors.Is(err, impl.ErrApprovalCap) {
		t.Fatalf("chain over the per-lease ceiling = %v, want ErrApprovalCap", err)
	}
	if _, err := l.AdmitChain("operator-batch", "service-batch", 0, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty chain = %v, want ErrInvalidArgument", err)
	}
	if lease, ok := l.LeaseInfo(chain[0].LeaseID); !ok || lease.Approvals != 3 {
		t.Fatalf("LeaseInfo = %+v/%v, want three live approvals", lease, ok)
	}
	if stats := l.Stats(); stats.Admitted != 3 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want three admissions and two rejections", stats)
	}
}

func TestRaiseMovesApprovalLevelInsidePolicy(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	approval := delegate(t, l, "operator-raise", "service-raise", 3, 100, 90)
	raised, err := l.Raise(approval.ApprovalID, 9)
	if err != nil {
		t.Fatalf("Raise: %v", err)
	}
	if raised.ApprovalID != approval.ApprovalID || raised.Consumed != 0 || raised.Expiry != 90 {
		t.Fatalf("Raise = %+v, want the same ticket with unchanged duration and expiry", raised)
	}
	lease, ok := l.LeaseInfo(approval.LeaseID)
	if !ok || lease.Level != 9 {
		t.Fatalf("LeaseInfo after raise = %+v/%v, want level nine", lease, ok)
	}
	if _, err := l.Raise(approval.ApprovalID, 11); !errors.Is(err, impl.ErrLevelRange) {
		t.Fatalf("raise past the policy range = %v, want ErrLevelRange", err)
	}
	if _, err := l.Raise("ghost#1", 5); !errors.Is(err, impl.ErrApprovalMissing) {
		t.Fatalf("raise of an unknown approval = %v, want ErrApprovalMissing", err)
	}
	if stats := l.Stats(); stats.Raised != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one raise and two rejections", stats)
	}
}

// Settlement scenarios consume approved duration and charge the shared budget;
// replays and overdrafts leave the budget alone.
func TestSettleChargesSharedDelegationBudget(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	approval := delegate(t, l, "operator-settle", "service-settle", 5, 100, 90)
	first, err := l.Settle(approval.ApprovalID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Approval.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := l.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := l.Settle(approval.ApprovalID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Approval.Settled {
		t.Fatalf("second Settle = %+v, want the approval settled", second)
	}
	if budget := l.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if l.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unsettled approval", l.Pending())
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled approval and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftReplayAndDrainedBudget(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	approval := delegate(t, l, "operator-over", "service-over", 2, 50, 60)
	if _, err := l.Settle(approval.ApprovalID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the approved duration = %v, want ErrOverdraft", err)
	}
	if _, err := l.Settle("ghost#1", 10); !errors.Is(err, impl.ErrApprovalMissing) {
		t.Fatalf("settlement of an unknown approval = %v, want ErrApprovalMissing", err)
	}
	if _, err := l.Settle(approval.ApprovalID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Settle(approval.ApprovalID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := l.Settle(approval.ApprovalID, 10); !errors.Is(err, impl.ErrApprovalSettled) {
		t.Fatalf("replayed settlement = %v, want ErrApprovalSettled", err)
	}
	if budget := l.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := delegationPolicy()
	tight.ApprovalBudget = 30
	tightLease := impl.NewImpersonationLease(tight)
	tightApproval := delegate(t, tightLease, "operator-tight", "service-tight", 2, 50, 60)
	if _, err := tightLease.Settle(tightApproval.ApprovalID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := tightLease.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := tightLease.Settle(tightApproval.ApprovalID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := tightLease.Settle(tightApproval.ApprovalID, 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := tightLease.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestSettleChainSettlesLeaseApprovalsInOrder(t *testing.T) {
	policy := delegationPolicy()
	policy.MaxPerLease = 4
	l := impl.NewImpersonationLease(policy)
	chain, err := l.AdmitChain("operator-chain", "service-chain", 3, 5, 40, 90)
	if err != nil {
		t.Fatalf("AdmitChain: %v", err)
	}
	leaseID := chain[0].LeaseID
	views, err := l.SettleChain(leaseID, 10)
	if err != nil {
		t.Fatalf("SettleChain: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleChain returned %d settlements, want 3", len(views))
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
		if i > 0 && views[i-1].Approval.ApprovalID >= view.Approval.ApprovalID {
			t.Fatalf("SettleChain order = %q then %q, want identifier order", views[i-1].Approval.ApprovalID, view.Approval.ApprovalID)
		}
	}
	if budget := l.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := l.SettleChain(leaseID, 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("chain over the approval remainder = %v, want ErrOverdraft", err)
	}
	if budget := l.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected chain = %+v, want no partial charge", budget)
	}
	if _, err := l.SettleChain("ghost", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("chain on an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := l.SettleChain(leaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero chain settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := l.SettleChain(leaseID, 30)
	if err != nil {
		t.Fatalf("final SettleChain: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 {
		t.Fatalf("final SettleChain = %+v, want every approval settled", final)
	}
	if budget := l.Budget(); budget.Used != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if l.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every approval settled", l.Pending())
	}
}

func TestRenewAndReleaseApproval(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	approval := delegate(t, l, "operator-renew", "service-renew", 3, 45, 60)
	renewed, err := l.Renew(approval.ApprovalID, 120)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Expiry != 120 || renewed.ApprovalID != approval.ApprovalID {
		t.Fatalf("Renew = %+v, want the expiry moved to 120", renewed)
	}
	if _, err := l.Renew(approval.ApprovalID, 601); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrTTLRange", err)
	}
	if _, err := l.Renew("ghost#1", 120); !errors.Is(err, impl.ErrApprovalMissing) {
		t.Fatalf("renewal of an unknown approval = %v, want ErrApprovalMissing", err)
	}
	released, err := l.Release(approval.ApprovalID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.ApprovalID != approval.ApprovalID || released.Units != 45 {
		t.Fatalf("Release = %+v, want the released approval", released)
	}
	if _, ok := l.ApprovalInfo(approval.ApprovalID); ok {
		t.Fatalf("ApprovalInfo(%q) still reports the released approval", approval.ApprovalID)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return all duration", budget)
	}
	if _, err := l.Release(approval.ApprovalID); !errors.Is(err, impl.ErrApprovalMissing) {
		t.Fatalf("released approval repeated = %v, want ErrApprovalMissing", err)
	}
}

// Expiry, rotation and revocation scenarios drop approvals at the deadline, on
// a new generation and when a delegation is withdrawn.
func TestExpireReturnsDelegationMinutes(t *testing.T) {
	policy := delegationPolicy()
	policy.MaxPerLease = 2
	l := impl.NewImpersonationLease(policy)
	short := delegate(t, l, "operator-old", "service-old", 1, 30, 40)
	delegate(t, l, "operator-new", "service-new", 1, 70, 90)
	view, err := l.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Approvals != 1 || view.Leases != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one approval and thirty minutes released", view)
	}
	if _, ok := l.ApprovalInfo(short.ApprovalID); ok {
		t.Fatalf("ApprovalInfo(%q) still reports the expired approval", short.ApprovalID)
	}
	leases := l.ListLeases()
	if len(leases) != 1 || leases[0].OperatorID != "operator-new" {
		t.Fatalf("ListLeases = %+v, want the lease with a live approval", leases)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Approvals != 1 {
		t.Fatalf("Budget = %+v, want the released duration back", budget)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired approval", stats)
	}
}

func TestRotateRetiresOldGenerationLeases(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	old := delegate(t, l, "operator-rot", "service-rot", 4, 80, 120)
	view, err := l.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released approval", view)
	}
	if l.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", l.Generation())
	}
	if _, err := l.Settle(old.ApprovalID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation approval = %v, want ErrStaleGeneration", err)
	}
	if budget := l.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := delegate(t, l, "operator-rot", "service-rot", 4, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := l.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
}

func TestRevokeDropsLeaseAndApprovals(t *testing.T) {
	policy := delegationPolicy()
	policy.MaxPerLease = 2
	l := impl.NewImpersonationLease(policy)
	chain, err := l.AdmitChain("operator-revoke", "service-revoke", 2, 5, 40, 90)
	if err != nil {
		t.Fatalf("AdmitChain: %v", err)
	}
	leaseID := chain[0].LeaseID
	if _, err := l.Settle(chain[0].ApprovalID, 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	revoked, err := l.Revoke(leaseID, "policy-withdrawn")
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if revoked.LeaseID != leaseID || revoked.OperatorID != "operator-revoke" || revoked.Approvals != 0 {
		t.Fatalf("Revoke = %+v, want the withdrawn lease with no approvals", revoked)
	}
	if leases := l.ListLeases(); len(leases) != 0 {
		t.Fatalf("ListLeases = %+v, want every lease withdrawn", leases)
	}
	if approvals := l.ListApprovals(leaseID); len(approvals) != 0 {
		t.Fatalf("ListApprovals = %+v, want every approval withdrawn", approvals)
	}
	if budget := l.Budget(); budget.Used != 10 || budget.Remaining != 990 {
		t.Fatalf("Budget = %+v, want the settled ten kept and the rest returned", budget)
	}
	if l.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no pending approval after revocation", l.Pending())
	}
	if _, err := l.Settle(chain[1].ApprovalID, 10); !errors.Is(err, impl.ErrApprovalMissing) {
		t.Fatalf("settlement after revocation = %v, want ErrApprovalMissing", err)
	}
	if stats := l.Stats(); stats.Revoked != 1 {
		t.Fatalf("Stats = %+v, want one revoked lease", stats)
	}
}

// Freeze scenarios stop delegation, settlement, expiry and rotation together.
func TestFreezeThawSuspendsDelegation(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	approval := delegate(t, l, "operator-frz", "service-frz", 5, 100, 90)
	frozen, err := l.FreezeState("access-review")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "access-review" || frozen.Generation != 1 || frozen.Approvals != 1 {
		t.Fatalf("FreezeState = %+v, want the live approval kept under a frozen lease set", frozen)
	}
	if _, err := l.Admit("operator-late", "service-late", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("delegation on a frozen lease set = %v, want ErrFrozen", err)
	}
	if _, err := l.Settle(approval.ApprovalID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen lease set = %v, want ErrFrozen", err)
	}
	if _, err := l.Expire(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen lease set = %v, want ErrFrozen", err)
	}
	if _, err := l.Rotate(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen lease set = %v, want ErrFrozen", err)
	}
	if _, err := l.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := l.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running lease set at generation one", thawed)
	}
	if _, err := l.Settle(approval.ApprovalID, 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := delegate(t, l, "operator-late", "service-late", 3, 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := l.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := l.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios resume from an opaque snapshot and reject bad payloads
// without leaving half a lease set behind.
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	policy := delegationPolicy()
	policy.MaxPerLease = 2
	l := impl.NewImpersonationLease(policy)
	first := delegate(t, l, "operator-snap", "service-a", 4, 100, 90)
	second := delegate(t, l, "operator-snap", "service-b", 2, 60, 120)
	if _, err := l.Settle(first.ApprovalID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewImpersonationLease(impl.LeasePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if approval, ok := target.ApprovalInfo(first.ApprovalID); !ok || approval.Consumed != 40 || approval.Settled {
		t.Fatalf("ApprovalInfo after restore = %+v/%v, want forty consumed and still live", approval, ok)
	}
	if _, err := target.Settle(second.ApprovalID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	l := impl.NewImpersonationLease(delegationPolicy())
	approval := delegate(t, l, "operator-bad", "service-bad", 4, 100, 90)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewImpersonationLease(delegationPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-an-impersonation-lease"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Approvals != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous lease set", i, budget)
		}
		if restored, ok := target.ApprovalInfo(approval.ApprovalID); !ok || restored.Settled {
			t.Fatalf("ApprovalInfo after rejected payload %d = %+v/%v, want the live approval", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct operator keys and distinct approval
// tickets; the same lease is exercised only by the sequential tests.
func TestConcurrentDistinctOperatorsDelegateAndSettle(t *testing.T) {
	policy := delegationPolicy()
	policy.MaxLeases = 8
	policy.MaxApprovals = 8
	l := impl.NewImpersonationLease(policy)
	const workers = 8
	var wg sync.WaitGroup
	approvals := make([]impl.ApprovalView, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			approvals[n], errs[n] = l.Admit(fmt.Sprintf("operator-%02d", n), fmt.Sprintf("service-%02d", n), 3, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int, approvalID string) {
			defer settleWG.Done()
			_, settleErrs[n] = l.Settle(approvalID, 10)
		}(i, approvals[i].ApprovalID)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if leases := l.ListLeases(); len(leases) != workers {
		t.Fatalf("ListLeases = %+v, want %d leases", leases, workers)
	}
	if budget := l.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := l.Stats(); stats.Admitted != workers || stats.Settled != workers {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideImpersonationLeaseMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 16
	for _, total := range []int{30000, 60000} {
		policy := impl.LeasePolicy{
			MaxLeases:      total,
			MaxApprovals:   total,
			MaxPerLease:    1,
			ApprovalBudget: total * 4,
			MaxLevel:       10,
			MaxTTL:         1 << 30,
			MaxCompares:    maxCompare,
		}
		l := impl.NewImpersonationLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		approvalIDs := make([]string, 0, total)
		for i := 0; i < total; i++ {
			operatorID := fmt.Sprintf("operator-%07d", i)
			approval, err := l.Admit(operatorID, "service-core", i%10, 2, 1000)
			if err != nil {
				t.Fatalf("%d approvals: Admit(%q): %v", total, operatorID, err)
			}
			approvalIDs = append(approvalIDs, approval.ApprovalID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d approvals use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := l.Settle(approvalIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d approvals: Settle(%q): %v", total, approvalIDs[i%total], err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d approvals: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 320*time.Microsecond {
			t.Fatalf("%d approvals p99 settle = %v, want at most 320us", total, p99)
		}
		if stats := l.Stats(); stats.Approvals != total || stats.Admitted != int64(total) {
			t.Fatalf("%d approvals: Stats = %+v, want every approval counted", total, stats)
		}
	}
}
