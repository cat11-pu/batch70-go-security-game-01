package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-rpc-deadline-gate"
)

func deadlinePolicy() impl.DeadlinePolicy {
	return impl.DeadlinePolicy{
		MaxCallers:    8,
		MaxCalls:      16,
		MaxPerCaller:  2,
		ForwardBudget: 1000,
		MinDeadline:   10,
		MaxDeadline:   600,
		MaxCompares:   64,
	}
}

func forward(t *testing.T, g *impl.RpcDeadlineGate, caller, route string, cost, deadline int) impl.CallView {
	t.Helper()
	view, err := g.Admit(caller, route, cost, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", caller, route, cost, deadline, err)
	}
	return view
}

func settleCall(t *testing.T, g *impl.RpcDeadlineGate, callID string, amount int) impl.SettleView {
	t.Helper()
	view, err := g.Settle(callID, amount)
	if err != nil {
		t.Fatalf("Settle(%q,%d): %v", callID, amount, err)
	}
	return view
}

// Admission scenarios: policy replacement, call issuance, deadline range
// rejection and grouped caller ceilings.
func TestApplyPolicyReplacesDeadlineBounds(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	next := impl.DeadlinePolicy{
		MaxCallers:    12,
		MaxCalls:      24,
		MaxPerCaller:  4,
		ForwardBudget: 1500,
		MinDeadline:   5,
		MaxDeadline:   900,
		MaxCompares:   96,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidPolicyValues(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	cases := []impl.DeadlinePolicy{
		{MaxCallers: 0, MaxCalls: 16, MaxPerCaller: 2, ForwardBudget: 1000, MinDeadline: 10, MaxDeadline: 600, MaxCompares: 64},
		{MaxCallers: 8, MaxCalls: 0, MaxPerCaller: 2, ForwardBudget: 1000, MinDeadline: 10, MaxDeadline: 600, MaxCompares: 64},
		{MaxCallers: 8, MaxCalls: 16, MaxPerCaller: 0, ForwardBudget: 1000, MinDeadline: 10, MaxDeadline: 600, MaxCompares: 64},
		{MaxCallers: 8, MaxCalls: 16, MaxPerCaller: 2, ForwardBudget: 0, MinDeadline: 10, MaxDeadline: 600, MaxCompares: 64},
		{MaxCallers: 8, MaxCalls: 16, MaxPerCaller: 2, ForwardBudget: 1000, MinDeadline: 0, MaxDeadline: 600, MaxCompares: 64},
		{MaxCallers: 8, MaxCalls: 16, MaxPerCaller: 2, ForwardBudget: 1000, MinDeadline: 10, MaxDeadline: 0, MaxCompares: 64},
		{MaxCallers: 8, MaxCalls: 16, MaxPerCaller: 2, ForwardBudget: 1000, MinDeadline: 10, MaxDeadline: 600, MaxCompares: 0},
		{MaxCallers: 8, MaxCalls: 16, MaxPerCaller: 2, ForwardBudget: 1000, MinDeadline: 100, MaxDeadline: 50, MaxCompares: 64},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != deadlinePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitForwardsCallInsideDeadline(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	call := forward(t, g, "edge", "GetOrder", 120, 90)
	if call.CallID == "" || call.CallerID != "edge" || call.Route != "GetOrder" {
		t.Fatalf("Admit = %+v, want a call bound to edge/GetOrder", call)
	}
	if call.Cost != 120 || call.Consumed != 0 || call.Deadline != 90 || call.Generation != 1 || call.Settled {
		t.Fatalf("Admit = %+v, want a fresh call at generation one", call)
	}
	pending, err := g.PendingCalls("edge")
	if err != nil {
		t.Fatalf("PendingCalls: %v", err)
	}
	if len(pending) != 1 || pending[0].CallID != call.CallID {
		t.Fatalf("PendingCalls = %+v, want the forwarded call", pending)
	}
	if deadline, ok := g.RemainingDeadline(call.CallID); !ok || deadline != 90 {
		t.Fatalf("RemainingDeadline = %d/%v, want 90/true", deadline, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Held != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty held and nothing spent", budget)
	}
	if budget.Calls != 1 || budget.Callers != 1 {
		t.Fatalf("Budget = %+v, want one call from one caller", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Calls != 1 || stats.Callers != 1 {
		t.Fatalf("Stats = %+v, want one admitted call", stats)
	}
}

func TestAdmitRejectsExpiredDeadlineAndBadRanges(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	forward(t, g, "edge", "GetOrder", 80, 60)
	if _, err := g.Admit("edge", "GetOrder", 40, 60); !errors.Is(err, impl.ErrCallExists) {
		t.Fatalf("second call on the same route = %v, want ErrCallExists", err)
	}
	if _, err := g.Admit("edge", "GetUser", 40, 5); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline below the policy floor = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("edge", "GetUser", 40, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy ceiling = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("edge", "GetUser", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero call cost = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("edge", "", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty route = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("", "GetUser", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty caller = %v, want ErrInvalidArgument", err)
	}
	if stats := g.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
	if calls, err := g.PendingCalls("edge"); err != nil || len(calls) != 1 {
		t.Fatalf("PendingCalls of the admitted caller = %+v/%v, want one call", calls, err)
	}
	if calls := g.ListCalls(); len(calls) != 1 || calls[0].Route != "GetOrder" {
		t.Fatalf("ListCalls = %+v, want the surviving call only", calls)
	}
}

func TestAdmitBatchHonoursCallerCeiling(t *testing.T) {
	policy := deadlinePolicy()
	policy.MaxCallers = 4
	policy.MaxCalls = 8
	policy.MaxPerCaller = 3
	g := impl.NewRpcDeadlineGate(policy)
	batch, err := g.AdmitBatch("edge", []string{"GetA", "GetB", "GetC"}, 10, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d calls, want 3", len(batch))
	}
	for i, call := range batch {
		if call.CallerID != "edge" || call.Cost != 10 || call.Settled {
			t.Fatalf("AdmitBatch call %d = %+v, want a live edge call", i, call)
		}
	}
	if _, err := g.AdmitBatch("edge", []string{"GetD"}, 10, 120); !errors.Is(err, impl.ErrCallerCap) {
		t.Fatalf("batch over the caller ceiling = %v, want ErrCallerCap", err)
	}
	fresh := impl.NewRpcDeadlineGate(policy)
	if _, err := fresh.AdmitBatch("edge", nil, 10, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := fresh.AdmitBatch("edge", []string{"GetE", "GetE"}, 10, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("duplicate route in one batch = %v, want ErrInvalidArgument", err)
	}
	if calls := fresh.ListCalls(); len(calls) != 0 {
		t.Fatalf("ListCalls after rejected batches = %+v, want no calls", calls)
	}
	if calls := g.ListCalls(); len(calls) != 3 {
		t.Fatalf("ListCalls = %+v, want the three accepted calls only", calls)
	}
	if budget := g.Budget(); budget.Held != 30 || budget.Calls != 3 {
		t.Fatalf("Budget = %+v, want three calls worth thirty", budget)
	}
}

// Settlement scenarios: partial consumption accumulates, replay and overdraft
// leave the shared budget alone.
func TestSettleChargesForwardBudget(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	call := forward(t, g, "edge", "GetOrder", 100, 90)
	first := settleCall(t, g, call.CallID, 40)
	if first.Consumed != 40 || first.Remaining != 60 || first.Call.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d calls, want 0..64", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Held != 60 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want forty used and sixty still held", budget)
	}
	second := settleCall(t, g, call.CallID, 60)
	if second.Remaining != 0 || !second.Call.Settled {
		t.Fatalf("second Settle = %+v, want the call settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Held != 0 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used and nothing held", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled call and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	call := forward(t, g, "edge", "GetOrder", 50, 60)
	if _, err := g.Settle(call.CallID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the call cost = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost#1", 10); !errors.Is(err, impl.ErrCallMissing) {
		t.Fatalf("settlement of an unknown call = %v, want ErrCallMissing", err)
	}
	if _, err := g.Settle(call.CallID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	settleCall(t, g, call.CallID, 50)
	if _, err := g.Settle(call.CallID, 10); !errors.Is(err, impl.ErrCallSettled) {
		t.Fatalf("replayed settlement = %v, want ErrCallSettled", err)
	}
	if budget := g.Budget(); budget.Used != 50 || budget.Held != 0 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Expiry and rotation scenarios: overdue calls release their cost, and a new
// generation invalidates every old call.
func TestExpireShortCircuitsOverdueCalls(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	short := forward(t, g, "short", "GetA", 30, 40)
	long := forward(t, g, "long", "GetB", 70, 90)
	settleCall(t, g, short.CallID, 10)
	view := g.Expire(60)
	if view.Now != 60 || view.Calls != 1 || view.Callers != 1 || view.Released != 20 {
		t.Fatalf("Expire = %+v, want one call and twenty cost released", view)
	}
	if _, ok := g.CallInfo(short.CallID); ok {
		t.Fatalf("CallInfo(%q) still reports the expired call", short.CallID)
	}
	if _, ok := g.CallInfo(long.CallID); !ok {
		t.Fatalf("CallInfo(%q) lost a call inside its deadline", long.CallID)
	}
	if budget := g.Budget(); budget.Used != 10 || budget.Held != 70 || budget.Remaining != 920 || budget.Calls != 1 {
		t.Fatalf("Budget = %+v, want ten used and seventy still held", budget)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired call", stats)
	}
}

func TestRotateDropsPreviousGenerationCalls(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	call := forward(t, g, "edge", "GetOrder", 80, 120)
	view := g.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released call", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(call.CallID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation call = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Held != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := forward(t, g, "edge", "GetOrder", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

// Freeze and call window scenarios: a frozen gate short-circuits every entry,
// and renewal or cancellation moves the deadline without leaking budget.
func TestFreezeShortCircuitsAdmission(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	call := forward(t, g, "edge", "GetOrder", 40, 60)
	frozen, err := g.FreezeState("upstream-cut")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "upstream-cut" || frozen.Generation != 1 || frozen.Calls != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate holding one call", frozen)
	}
	if _, err := g.Admit("edge", "GetUser", 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(call.CallID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.RenewDeadline(call.CallID, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running gate", thawed)
	}
	settleCall(t, g, call.CallID, 40)
	fresh := forward(t, g, "edge", "GetUser", 10, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 || stats.Settled != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw, two admissions and one settlement", stats)
	}
}

func TestRenewAndCancelCall(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	call := forward(t, g, "edge", "GetOrder", 45, 60)
	renewed, err := g.RenewDeadline(call.CallID, 120)
	if err != nil {
		t.Fatalf("RenewDeadline: %v", err)
	}
	if renewed.Deadline != 120 || renewed.CallID != call.CallID {
		t.Fatalf("RenewDeadline = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := g.RenewDeadline(call.CallID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.RenewDeadline("ghost#1", 120); !errors.Is(err, impl.ErrCallMissing) {
		t.Fatalf("renewal of an unknown call = %v, want ErrCallMissing", err)
	}
	cancelled, err := g.CancelCall(call.CallID)
	if err != nil {
		t.Fatalf("CancelCall: %v", err)
	}
	if cancelled.CallID != call.CallID || cancelled.Cost != 45 {
		t.Fatalf("CancelCall = %+v, want the cancelled call", cancelled)
	}
	if _, ok := g.CallInfo(call.CallID); ok {
		t.Fatalf("CallInfo(%q) still reports the cancelled call", call.CallID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Held != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the cancellation to return all cost", budget)
	}
	if _, err := g.CancelCall(call.CallID); !errors.Is(err, impl.ErrCallMissing) {
		t.Fatalf("cancelled call repeated = %v, want ErrCallMissing", err)
	}
	settled := forward(t, g, "edge", "GetUser", 10, 60)
	settleCall(t, g, settled.CallID, 10)
	if _, err := g.CancelCall(settled.CallID); !errors.Is(err, impl.ErrCallSettled) {
		t.Fatalf("cancellation of a settled call = %v, want ErrCallSettled", err)
	}
}

func TestPendingAndListCallsOrder(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	first := forward(t, g, "edge", "GetB", 10, 60)
	forward(t, g, "edge", "GetA", 20, 90)
	forward(t, g, "batch", "GetC", 10, 120)
	pending, err := g.PendingCalls("edge")
	if err != nil {
		t.Fatalf("PendingCalls: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("PendingCalls returned %d calls, want 2", len(pending))
	}
	if pending[0].CallID > pending[1].CallID {
		t.Fatalf("PendingCalls order = %q,%q, want call identifiers ascending", pending[0].CallID, pending[1].CallID)
	}
	if pending[0].CallID != first.CallID || pending[0].Route != "GetB" {
		t.Fatalf("PendingCalls first = %+v, want the earlier GetB call", pending[0])
	}
	if _, err := g.PendingCalls("missing"); !errors.Is(err, impl.ErrCallerMissing) {
		t.Fatalf("PendingCalls of an unknown caller = %v, want ErrCallerMissing", err)
	}
	calls := g.ListCalls()
	if len(calls) != 3 {
		t.Fatalf("ListCalls returned %d calls, want 3", len(calls))
	}
	for i := 1; i < len(calls); i++ {
		if calls[i-1].CallID > calls[i].CallID {
			t.Fatalf("ListCalls order = %+v, want call identifiers ascending", calls)
		}
	}
	if g.CallCount() != 3 {
		t.Fatalf("CallCount() = %d, want 3", g.CallCount())
	}
	if view, ok := g.CallInfo("ghost#1"); ok || view.Cost != 0 {
		t.Fatalf("CallInfo of an unknown call = %+v/%v, want no call", view, ok)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous budget untouched.
func TestSnapshotRestoreKeepsDeadlineState(t *testing.T) {
	policy := deadlinePolicy()
	policy.MaxPerCaller = 2
	g := impl.NewRpcDeadlineGate(policy)
	first := forward(t, g, "edge", "GetOrder", 100, 90)
	second := forward(t, g, "batch", "GetUser", 60, 120)
	settleCall(t, g, first.CallID, 40)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewRpcDeadlineGate(impl.DeadlinePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Limit != 1000 || budget.Used != 40 || budget.Held != 120 || budget.Remaining != 840 {
		t.Fatalf("Budget after restore = %+v, want forty used and one hundred twenty held", budget)
	}
	if call, ok := target.CallInfo(first.CallID); !ok || call.Consumed != 40 || call.Settled {
		t.Fatalf("CallInfo after restore = %+v/%v, want forty consumed and still live", call, ok)
	}
	if _, err := target.Settle(second.CallID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Held != 60 || budget.Remaining != 840 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	call := forward(t, g, "edge", "GetOrder", 100, 90)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewRpcDeadlineGate(deadlinePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-deadline-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Held != 100 || budget.Calls != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous budget", i, budget)
		}
		if restored, ok := target.CallInfo(call.CallID); !ok || restored.Settled {
			t.Fatalf("CallInfo after rejected payload %d = %+v/%v, want the live call", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different caller keys; the same route is exercised
// only by sequential admission tests.
func TestConcurrentDistinctCallersAdmitIndependently(t *testing.T) {
	g := impl.NewRpcDeadlineGate(deadlinePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("caller-%02d", n), "rpc", 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if calls := g.ListCalls(); len(calls) != writers {
		t.Fatalf("ListCalls = %+v, want %d calls", calls, writers)
	}
	if budget := g.Budget(); budget.Held != 80 || budget.Used != 0 || budget.Calls != writers {
		t.Fatalf("Budget = %+v, want eight held calls and no settlement", budget)
	}
}

// Wide scale: admission and settlement must stay inside the memory, latency
// and comparison budgets at both target sizes.
func TestWideDeadlineGateMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 20
	for _, total := range []int{40000, 80000} {
		policy := impl.DeadlinePolicy{
			MaxCallers:    total,
			MaxCalls:      total,
			MaxPerCaller:  1,
			ForwardBudget: total * 2,
			MinDeadline:   1,
			MaxDeadline:   1 << 30,
			MaxCompares:   maxCompare,
		}
		g := impl.NewRpcDeadlineGate(policy)
		ids := make([]string, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			call := forward(t, g, fmt.Sprintf("caller-%07d", i), "rpc", 2, 1000)
			ids[i] = call.CallID
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 40<<20 {
			t.Fatalf("%d calls use %d bytes, want at most 40 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := g.Settle(ids[i], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d calls: Settle(%q): %v", total, ids[i], err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d calls: Settle compared %d calls, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 200*time.Microsecond {
			t.Fatalf("%d calls p99 settle = %v, want at most 200us", total, p99)
		}
		if stats := g.Stats(); stats.Calls != total || stats.Admitted != int64(total) {
			t.Fatalf("%d calls: Stats = %+v, want every call counted", total, stats)
		}
	}
}
