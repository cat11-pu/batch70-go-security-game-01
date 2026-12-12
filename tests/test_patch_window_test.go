package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-patch-window"
)

func patchPolicy() impl.PatchPolicy {
	return impl.PatchPolicy{
		MaxPatches:          8,
		MaxRequests:         16,
		MaxRequestsPerPatch: 2,
		ReleaseBudget:       1000,
		MaxSeverity:         10,
		MaxRegression:       200,
		MaxDeadline:         600,
		MaxCompares:         36,
	}
}

func admitPatch(t *testing.T, w *impl.PatchWindow, requestID, patchID string, severity, regression, deadline int) impl.RequestView {
	t.Helper()
	request, err := w.Admit(requestID, patchID, severity, regression, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", requestID, patchID, severity, regression, deadline, err)
	}
	return request
}

// Admission scenarios: policy replacement, one unpublished request per patch
// key, batch reservation and severity changes.
func TestApplyPolicySwapsPatchBounds(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	next := impl.PatchPolicy{
		MaxPatches:          16,
		MaxRequests:         32,
		MaxRequestsPerPatch: 4,
		ReleaseBudget:       2000,
		MaxSeverity:         12,
		MaxRegression:       300,
		MaxDeadline:         900,
		MaxCompares:         48,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsBadPatchBounds(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	cases := []impl.PatchPolicy{
		{MaxPatches: 0, MaxRequests: 16, MaxRequestsPerPatch: 2, ReleaseBudget: 1000, MaxSeverity: 10, MaxRegression: 200, MaxDeadline: 600, MaxCompares: 36},
		{MaxPatches: 8, MaxRequests: 0, MaxRequestsPerPatch: 2, ReleaseBudget: 1000, MaxSeverity: 10, MaxRegression: 200, MaxDeadline: 600, MaxCompares: 36},
		{MaxPatches: 8, MaxRequests: 16, MaxRequestsPerPatch: 0, ReleaseBudget: 1000, MaxSeverity: 10, MaxRegression: 200, MaxDeadline: 600, MaxCompares: 36},
		{MaxPatches: 8, MaxRequests: 16, MaxRequestsPerPatch: 2, ReleaseBudget: 0, MaxSeverity: 10, MaxRegression: 200, MaxDeadline: 600, MaxCompares: 36},
		{MaxPatches: 8, MaxRequests: 16, MaxRequestsPerPatch: 2, ReleaseBudget: 1000, MaxSeverity: 10, MaxRegression: 200, MaxDeadline: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != patchPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitRegistersVerificationRequest(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	request := admitPatch(t, w, "req-1", "patch-alpha", 5, 120, 90)
	if request.RequestID != "req-1" || request.PatchID != "patch-alpha" || request.Severity != 5 {
		t.Fatalf("Admit = %+v, want req-1 for patch-alpha at severity five", request)
	}
	if request.Regression != 120 || request.Verified != 0 || request.Deadline != 90 || request.Generation != 1 || request.Published {
		t.Fatalf("Admit = %+v, want a fresh generation-one request at regression 120", request)
	}
	patch, ok := w.PatchInfo("patch-alpha")
	if !ok || patch.Requests != 1 || patch.Reserved != 120 || patch.Verified != 0 || patch.Generation != 1 {
		t.Fatalf("PatchInfo = %+v/%v, want one reserved request", patch, ok)
	}
	if budget := w.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Patches != 1 || budget.Requests != 1 {
		t.Fatalf("Budget = %+v, want an untouched shared release budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Patches != 1 || stats.Requests != 1 {
		t.Fatalf("Stats = %+v, want one admitted request", stats)
	}
}

func TestAdmitRejectsDuplicatePatchAndBadRanges(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	admitPatch(t, w, "req-1", "patch-alpha", 5, 100, 90)
	if _, err := w.Admit("req-2", "patch-alpha", 5, 40, 60); !errors.Is(err, impl.ErrPatchBusy) {
		t.Fatalf("second request on the same patch = %v, want ErrPatchBusy", err)
	}
	if _, err := w.Admit("req-1", "patch-beta", 5, 40, 60); !errors.Is(err, impl.ErrRequestExists) {
		t.Fatalf("repeated request identifier = %v, want ErrRequestExists", err)
	}
	cases := []struct {
		requestID  string
		patchID    string
		severity   int
		regression int
		deadline   int
		want       error
	}{
		{"", "patch-beta", 5, 40, 60, impl.ErrInvalidArgument},
		{"req-2", "", 5, 40, 60, impl.ErrInvalidArgument},
		{"req-2", "patch-beta", 11, 40, 60, impl.ErrSeverityRange},
		{"req-2", "patch-beta", 5, 0, 60, impl.ErrInvalidArgument},
		{"req-2", "patch-beta", 5, 201, 60, impl.ErrRegressionRange},
		{"req-2", "patch-beta", 5, 40, 0, impl.ErrDeadlineRange},
		{"req-2", "patch-beta", 5, 40, 601, impl.ErrDeadlineRange},
	}
	for i, c := range cases {
		if _, err := w.Admit(c.requestID, c.patchID, c.severity, c.regression, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d) = %v, want %v", i, c.requestID, c.patchID, c.severity, c.regression, c.deadline, err, c.want)
		}
	}
	if _, ok := w.PatchInfo("patch-beta"); ok {
		t.Fatalf("PatchInfo(patch-beta) reported a patch after every rejection")
	}
	if stats := w.Stats(); stats.Rejected != 9 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want nine rejections and one admission", stats)
	}
}

func TestAdmitBatchReservesWholePatch(t *testing.T) {
	policy := patchPolicy()
	policy.MaxPatches = 4
	policy.MaxRequests = 8
	policy.MaxRequestsPerPatch = 3
	w := impl.NewPatchWindow(policy)
	batch, err := w.AdmitBatch("patch-a", []string{"r-1", "r-2", "r-3"}, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d requests, want 3", len(batch))
	}
	for i, request := range batch {
		if request.PatchID != "patch-a" || request.Severity != 4 || request.Regression != 50 || request.Generation != 1 {
			t.Fatalf("batch request %d = %+v, want a generation-one patch-a request", i, request)
		}
	}
	if _, err := w.AdmitBatch("patch-b", []string{"r-4", "r-5", "r-6"}, 4, 50, 120); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	if _, err := w.AdmitBatch("patch-c", []string{"r-7", "r-8", "r-9"}, 4, 50, 120); !errors.Is(err, impl.ErrRequestCap) {
		t.Fatalf("batch over the request ceiling = %v, want ErrRequestCap", err)
	}
	if _, err := w.AdmitBatch("patch-a", []string{"r-10"}, 4, 50, 120); !errors.Is(err, impl.ErrRequestCap) {
		t.Fatalf("batch over the per-patch ceiling = %v, want ErrRequestCap", err)
	}
	if _, err := w.AdmitBatch("patch-a", []string{"r-10", "r-10"}, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated request = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.AdmitBatch("patch-a", nil, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if budget := w.Budget(); budget.Requests != 6 || budget.Patches != 2 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want six requests under two patches", budget)
	}
}

func TestReprioritizeChangesSeverityOnly(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	admitPatch(t, w, "req-1", "patch-alpha", 3, 100, 90)
	moved, err := w.Reprioritize("req-1", 9)
	if err != nil {
		t.Fatalf("Reprioritize: %v", err)
	}
	if moved.Severity != 9 || moved.Regression != 100 || moved.Deadline != 90 || moved.PatchID != "patch-alpha" {
		t.Fatalf("Reprioritize = %+v, want severity nine with unchanged regression and deadline", moved)
	}
	if _, err := w.Reprioritize("req-1", 11); !errors.Is(err, impl.ErrSeverityRange) {
		t.Fatalf("severity past the policy range = %v, want ErrSeverityRange", err)
	}
	if _, err := w.Reprioritize("ghost-1", 5); !errors.Is(err, impl.ErrRequestMissing) {
		t.Fatalf("reprioritising an unknown request = %v, want ErrRequestMissing", err)
	}
	current, ok := w.RequestInfo("req-1")
	if !ok || current.Severity != 9 || current.Verified != 0 {
		t.Fatalf("RequestInfo = %+v/%v, want the moved live request", current, ok)
	}
	if stats := w.Stats(); stats.Reprioritized != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one move and two rejections", stats)
	}
}

// Settlement scenarios charge verified regression to the shared release
// budget and publish a request only when its regression is complete.
func TestSettleChargesReleaseBudget(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	request := admitPatch(t, w, "req-1", "patch-alpha", 5, 100, 90)
	first, err := w.Settle(request.RequestID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Request.Verified != 40 || first.Request.Published {
		t.Fatalf("Settle = %+v, want forty verified and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 36 {
		t.Fatalf("Settle compared %d records, want 1..36", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	usage, err := w.Usage("patch-alpha")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Requests != 1 || usage.Reserved != 100 || usage.Verified != 40 || usage.Remaining != 60 {
		t.Fatalf("Usage = %+v, want forty of one hundred verified", usage)
	}
	second, err := w.Settle(request.RequestID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Request.Published || second.Request.Verified != 100 {
		t.Fatalf("second Settle = %+v, want the request published", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if w.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unpublished request", w.Pending())
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one published request and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	request := admitPatch(t, w, "req-1", "patch-alpha", 2, 50, 60)
	if _, err := w.Settle(request.RequestID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the regression amount = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost-1", 10); !errors.Is(err, impl.ErrRequestMissing) {
		t.Fatalf("settlement of an unknown request = %v, want ErrRequestMissing", err)
	}
	if _, err := w.Settle(request.RequestID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle(request.RequestID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle(request.RequestID, 10); !errors.Is(err, impl.ErrRequestPublished) {
		t.Fatalf("replayed settlement = %v, want ErrRequestPublished", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := patchPolicy()
	tight.ReleaseBudget = 30
	h := impl.NewPatchWindow(tight)
	limited := admitPatch(t, h, "req-1", "patch-alpha", 2, 50, 60)
	if _, err := h.Settle(limited.RequestID, 40); !errors.Is(err, impl.ErrReleaseBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrReleaseBudgetExhausted", err)
	}
	if budget := h.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := h.Settle(limited.RequestID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := h.Settle(limited.RequestID, 20); !errors.Is(err, impl.ErrReleaseBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrReleaseBudgetExhausted", err)
	}
	if budget := h.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestSettleBatchPublishesPatchInSeverityOrder(t *testing.T) {
	policy := patchPolicy()
	policy.MaxRequestsPerPatch = 4
	w := impl.NewPatchWindow(policy)
	admitPatch(t, w, "req-low", "patch-p", 1, 40, 90)
	admitPatch(t, w, "req-high", "patch-p", 9, 40, 90)
	admitPatch(t, w, "req-mid", "patch-p", 5, 40, 90)
	views, err := w.SettleBatch("patch-p", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Request.RequestID, views[1].Request.RequestID, views[2].Request.RequestID}
	if order[0] != "req-high" || order[1] != "req-mid" || order[2] != "req-low" {
		t.Fatalf("SettleBatch order = %v, want descending severity", order)
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := w.SettleBatch("patch-p", 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the regression remainder = %v, want ErrOverdraft", err)
	}
	if budget := w.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := w.SettleBatch("ghost-p", 10); !errors.Is(err, impl.ErrPatchMissing) {
		t.Fatalf("batch on an unknown patch = %v, want ErrPatchMissing", err)
	}
	if _, err := w.SettleBatch("patch-p", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-request settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := w.SettleBatch("patch-p", 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 || !final[0].Request.Published {
		t.Fatalf("final SettleBatch = %+v, want every request published", final)
	}
	if budget := w.Budget(); budget.Used != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if w.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every request published", w.Pending())
	}
	if stats := w.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three published requests", stats)
	}
}

func TestFreezeThawStopsVerificationWindow(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	admitPatch(t, w, "req-1", "patch-alpha", 5, 100, 90)
	frozen, err := w.FreezeState("regression-freeze")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "regression-freeze" || frozen.Generation != 1 || frozen.Requests != 1 {
		t.Fatalf("FreezeState = %+v, want one live request under the frozen window", frozen)
	}
	if _, err := w.Admit("req-2", "patch-beta", 5, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.AdmitBatch("patch-beta", []string{"req-2"}, 5, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Reprioritize("req-1", 6); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("reprioritising on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle("req-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.SettleBatch("patch-alpha", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.RenewRequest("req-1", 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.WithdrawRequest("req-1"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("withdrawal on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Expire(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Rotate(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running window at generation one", thawed)
	}
	if _, err := w.Settle("req-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := admitPatch(t, w, "req-2", "patch-beta", 5, 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Window scenarios withdraw expired requests, rotate a generation and resume
// from an opaque snapshot.
func TestExpireWithdrawsUnpublishedRequests(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	admitPatch(t, w, "r-1", "patch-a", 3, 30, 40)
	admitPatch(t, w, "r-2", "patch-a", 4, 40, 90)
	admitPatch(t, w, "r-3", "patch-b", 2, 20, 30)
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Requests != 2 || view.Patches != 1 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two requests withdrawn and patch-b dropped", view)
	}
	if _, ok := w.RequestInfo("r-1"); ok {
		t.Fatalf("RequestInfo(r-1) still reports the withdrawn request")
	}
	if _, ok := w.PatchInfo("patch-b"); ok {
		t.Fatalf("PatchInfo(patch-b) still reports the dropped patch")
	}
	if patches := w.ListPatches(); len(patches) != 1 || patches[0].PatchID != "patch-a" {
		t.Fatalf("ListPatches = %+v, want patch-a with a live request", patches)
	}
	if budget := w.Budget(); budget.Requests != 1 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the withdrawn regression returned", budget)
	}
	if stats := w.Stats(); stats.Expired != 2 {
		t.Fatalf("Stats = %+v, want two withdrawn requests", stats)
	}
	second, err := w.Expire(100)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Requests != 1 || second.Patches != 1 || second.Released != 40 {
		t.Fatalf("second Expire = %+v, want the last request withdrawn", second)
	}
	if patches := w.ListPatches(); len(patches) != 0 {
		t.Fatalf("ListPatches = %+v, want every patch dropped", patches)
	}
}

func TestRotateDropsPreviousPatchWindow(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	admitPatch(t, w, "r-1", "patch-a", 5, 80, 120)
	admitPatch(t, w, "r-2", "patch-b", 4, 50, 120)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two withdrawn requests", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle("r-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a stale request = %v, want ErrStaleGeneration", err)
	}
	if _, ok := w.RequestInfo("r-1"); ok {
		t.Fatalf("RequestInfo(r-1) still reports the stale request")
	}
	if patches := w.ListPatches(); len(patches) != 0 {
		t.Fatalf("ListPatches = %+v, want every patch dropped", patches)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Requests != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := admitPatch(t, w, "r-1", "patch-a", 5, 40, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := w.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := w.Rotate(300); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestSnapshotRestoreKeepsPatchState(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	admitPatch(t, w, "r-1", "patch-a", 5, 100, 90)
	admitPatch(t, w, "r-2", "patch-b", 2, 60, 120)
	if _, err := w.Settle("r-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewPatchWindow(impl.PatchPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != patchPolicy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, patchPolicy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 || budget.Requests != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two requests", budget)
	}
	restored, ok := target.RequestInfo("r-1")
	if !ok || restored.Verified != 40 || restored.Published || restored.Severity != 5 || restored.Deadline != 90 {
		t.Fatalf("RequestInfo after restore = %+v/%v, want the partially verified request", restored, ok)
	}
	patch, ok := target.PatchInfo("patch-a")
	if !ok || patch.Requests != 1 || patch.Reserved != 100 || patch.Verified != 40 {
		t.Fatalf("PatchInfo after restore = %+v/%v, want forty of one hundred verified", patch, ok)
	}
	usage, err := target.Usage("patch-b")
	if err != nil || usage.Remaining != 60 || usage.Verified != 0 {
		t.Fatalf("Usage(patch-b) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle("r-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPatchPayload(t *testing.T) {
	w := impl.NewPatchWindow(patchPolicy())
	admitPatch(t, w, "r-1", "patch-a", 5, 100, 90)
	admitPatch(t, w, "r-2", "patch-b", 2, 60, 120)
	if _, err := w.Settle("r-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewPatchWindow(patchPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-patch-window"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Requests != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.RequestInfo("r-1"); !ok || restored.Verified != 40 {
			t.Fatalf("RequestInfo after rejected payload %d = %+v/%v, want the live request", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct patch keys and distinct request
// identifiers; the same key is exercised only by the sequential tests.
func TestConcurrentDistinctPatchesVerifyIndependently(t *testing.T) {
	policy := patchPolicy()
	policy.MaxPatches = 8
	policy.MaxRequests = 8
	policy.MaxRequestsPerPatch = 1
	w := impl.NewPatchWindow(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("req-%02d", n), fmt.Sprintf("patch-%02d", n), 3, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if patches := w.ListPatches(); len(patches) != workers {
		t.Fatalf("ListPatches = %+v, want %d patches", patches, workers)
	}
	if budget := w.Budget(); budget.Requests != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live requests and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = w.Settle(fmt.Sprintf("req-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight publications", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWidePatchWindowMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 36
	for _, total := range []int{15000, 30000} {
		policy := impl.PatchPolicy{
			MaxPatches:          total,
			MaxRequests:         total,
			MaxRequestsPerPatch: 1,
			ReleaseBudget:       total * 4,
			MaxSeverity:         10,
			MaxRegression:       2,
			MaxDeadline:         1 << 30,
			MaxCompares:         maxCompare,
		}
		w := impl.NewPatchWindow(policy)
		requestIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			patchID := fmt.Sprintf("patch-%07d", i)
			requestID := fmt.Sprintf("req-%07d", i)
			admitPatch(t, w, requestID, patchID, i%10, 2, 1000)
			requestIDs = append(requestIDs, requestID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 80<<20 {
			t.Fatalf("%d requests use %d bytes, want at most 80 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := w.Settle(requestIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d requests: Settle(%q): %v", total, requestIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d requests: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 340*time.Microsecond {
			t.Fatalf("%d requests p99 settle = %v, want at most 340us", total, p99)
		}
		if stats := w.Stats(); stats.Requests != total || stats.Admitted != int64(total) {
			t.Fatalf("%d requests: Stats = %+v, want every request counted", total, stats)
		}
	}
}
