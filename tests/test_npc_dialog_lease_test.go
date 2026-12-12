package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-npc-dialog-lease"
)

func dialogPolicy() impl.DialogPolicy {
	return impl.DialogPolicy{
		MaxNpcs:       8,
		MaxLeases:     8,
		MaxHung:       16,
		LeaseTTL:      8,
		CompareBudget: 4,
	}
}

func admitDialog(t *testing.T, w *impl.NpcDialogLeaseWindow, npc, player string, turn uint64) impl.DialogLease {
	t.Helper()
	lease, err := w.Admit(npc, player, turn)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d): %v", npc, player, turn, err)
	}
	return lease
}

func TestApplyPolicyAdoptsLeaseBounds(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	want := impl.DialogPolicy{
		MaxNpcs:       12,
		MaxLeases:     12,
		MaxHung:       64,
		LeaseTTL:      16,
		CompareBudget: 8,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	bad := want
	bad.CompareBudget = 0
	if err := w.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after a rejected ApplyPolicy = %+v, want the previous bounds %+v", got, want)
	}
	if list := w.ListNpcs(); len(list) != 0 {
		t.Fatalf("ListNpcs() = %+v, want none", list)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitIssuesSingleNpcLease(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	lease := admitDialog(t, w, "npc-1", "player-1", 1)
	want := impl.DialogLease{
		LeaseID:    "lease-npc-1-1",
		NpcID:      "npc-1",
		PlayerID:   "player-1",
		Round:      1,
		Generation: 1,
		ExpiresAt:  9,
		State:      impl.LeaseActive,
	}
	if lease != want {
		t.Fatalf("Admit = %+v, want %+v", lease, want)
	}
	stored, ok := w.LeaseInfo("lease-npc-1-1")
	if !ok || stored != want {
		t.Fatalf("LeaseInfo = %+v/%v, want the admitted lease", stored, ok)
	}
	wantView := impl.NpcView{
		NpcID:      "npc-1",
		LeaseID:    "lease-npc-1-1",
		PlayerID:   "player-1",
		Round:      1,
		Generation: 1,
	}
	view, ok := w.NpcInfo("npc-1")
	if !ok || view != wantView {
		t.Fatalf("NpcInfo = %+v/%v, want %+v", view, ok, wantView)
	}
	if list := w.ListNpcs(); len(list) != 1 || list[0] != wantView {
		t.Fatalf("ListNpcs() = %+v, want the admitted NPC", list)
	}
}

func TestAdmitRejectsSecondLeaseForBusyNpc(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	first := admitDialog(t, w, "npc-1", "player-1", 1)
	if _, err := w.Admit("npc-1", "player-2", 2); !errors.Is(err, impl.ErrLeaseBusy) {
		t.Fatalf("second Admit on the same NPC = %v, want ErrLeaseBusy", err)
	}
	if _, err := w.Settle(first.LeaseID, "completed", 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	second := admitDialog(t, w, "npc-1", "player-2", 3)
	if second.LeaseID == first.LeaseID || second.Round != 1 {
		t.Fatalf("Admit after settle = %+v, want a fresh lease", second)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Settled != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two admissions and one rejection", stats)
	}
}

func TestNpcInfoTracksLeaseAndGeneration(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	admitDialog(t, w, "npc-1", "player-1", 1)
	admitDialog(t, w, "npc-2", "player-2", 1)
	first, ok := w.NpcInfo("npc-1")
	if !ok || first.LeaseID == "" || first.Round != 1 || first.Frozen {
		t.Fatalf("NpcInfo(npc-1) = %+v/%v, want an active lease", first, ok)
	}
	second, ok := w.NpcInfo("npc-2")
	if !ok || second.PlayerID != "player-2" || second.Generation != 1 {
		t.Fatalf("NpcInfo(npc-2) = %+v/%v, want player two on generation one", second, ok)
	}
	if _, ok := w.NpcInfo("npc-ghost"); ok {
		t.Fatal("NpcInfo(npc-ghost) reported an unknown NPC")
	}
	list := w.ListNpcs()
	if len(list) != 2 || list[0].NpcID != "npc-1" || list[1].NpcID != "npc-2" {
		t.Fatalf("ListNpcs() = %+v, want two NPCs ordered by identifier", list)
	}
	if stats := w.Stats(); stats.Npcs != 2 || stats.Active != 2 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want two active NPCs", stats)
	}
}

func TestRenewExtendsLeaseByRound(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	lease := admitDialog(t, w, "npc-1", "player-1", 1)
	renewed, err := w.Renew(lease.LeaseID, 2)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Round != 2 || renewed.ExpiresAt != 17 || renewed.State != impl.LeaseActive {
		t.Fatalf("Renew = %+v, want round two expiring at seventeen", renewed)
	}
	round, err := w.Round(lease.LeaseID)
	if err != nil || round != 2 {
		t.Fatalf("Round = %d/%v, want 2", round, err)
	}
	budget := w.Budget()
	if budget.CompareUsed <= 0 || budget.CompareUsed > budget.CompareLimit {
		t.Fatalf("Budget() compared %d of %d leases, want a positive count inside the limit", budget.CompareUsed, budget.CompareLimit)
	}
	if stats := w.Stats(); stats.Renewed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want one renewal after one admission", stats)
	}
}

func TestRenewRejectsExpiredAndUnknownLease(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	if _, err := w.Renew("lease-ghost", 1); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("Renew on an unknown lease = %v, want ErrLeaseMissing", err)
	}
	lease := admitDialog(t, w, "npc-1", "player-1", 1)
	if _, err := w.Expire(9); err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if _, err := w.Renew(lease.LeaseID, 10); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("Renew after expiry = %v, want ErrLeaseExpired", err)
	}
	if stats := w.Stats(); stats.Expired != 1 || stats.Renewed != 0 {
		t.Fatalf("Stats() = %+v, want one expired lease and no renewal", stats)
	}
}

func TestSettleEndsLeaseOnce(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	lease := admitDialog(t, w, "npc-1", "player-1", 1)
	receipt, err := w.Settle(lease.LeaseID, "completed", 5)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want := impl.SettleReceipt{
		LeaseID:    "lease-npc-1-1",
		NpcID:      "npc-1",
		Outcome:    "completed",
		Round:      1,
		Generation: 1,
		Pending:    0,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if _, err := w.Settle(lease.LeaseID, "completed", 5); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("second Settle = %v, want ErrLeaseSettled", err)
	}
	stored, ok := w.LeaseInfo(lease.LeaseID)
	if !ok || stored.State != impl.LeaseSettled {
		t.Fatalf("LeaseInfo after settle = %+v/%v, want a settled lease", stored, ok)
	}
	view, ok := w.NpcInfo("npc-1")
	if !ok || view.LeaseID != "" || view.Round != 0 {
		t.Fatalf("NpcInfo after settle = %+v/%v, want an idle NPC", view, ok)
	}
}

func TestSettleRejectsUnknownAndSecondSettlement(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	if _, err := w.Settle("lease-ghost", "completed", 1); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("Settle on an unknown lease = %v, want ErrLeaseMissing", err)
	}
	lease := admitDialog(t, w, "npc-1", "player-1", 1)
	if _, err := w.Settle(lease.LeaseID, "completed", 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.Settle(lease.LeaseID, "abandoned", 3); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("second Settle = %v, want ErrLeaseSettled", err)
	}
	if got, ok := w.SettlementOf(lease.LeaseID); !ok || got.Outcome != "completed" {
		t.Fatalf("SettlementOf = %+v/%v, want the first settlement", got, ok)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one settlement and one rejection", stats)
	}
}

func TestExpireEndsDueLeases(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	first := admitDialog(t, w, "npc-1", "player-1", 1)
	second := admitDialog(t, w, "npc-2", "player-2", 5)
	report, err := w.Expire(9)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 1 || report.Active != 1 || report.Npcs != 2 {
		t.Fatalf("Expire = %+v, want the first lease expired and one active", report)
	}
	if _, ok := w.LeaseInfo(first.LeaseID); ok {
		t.Fatalf("LeaseInfo(%s) still reports the expired lease", first.LeaseID)
	}
	kept, ok := w.LeaseInfo(second.LeaseID)
	if !ok || kept.State != impl.LeaseActive {
		t.Fatalf("LeaseInfo(%s) = %+v/%v, want the second lease kept", second.LeaseID, kept, ok)
	}
	again, err := w.Expire(30)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 1 || again.Active != 0 {
		t.Fatalf("second Expire = %+v, want the remaining lease expired", again)
	}
	third, err := w.Expire(30)
	if err != nil {
		t.Fatalf("third Expire: %v", err)
	}
	if third.Expired != 0 {
		t.Fatalf("third Expire dropped %d leases, want 0", third.Expired)
	}
	if stats := w.Stats(); stats.Expired != 2 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v, want two expired leases", stats)
	}
}

func TestFreezeStateParksNewDialogs(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	lease := admitDialog(t, w, "npc-1", "player-1", 1)
	if _, err := w.Settle(lease.LeaseID, "completed", 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := w.FreezeState("npc-1")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Hung != 0 {
		t.Fatalf("FreezeState = %+v, want a frozen NPC with no parked request", view)
	}
	if _, err := w.Admit("npc-1", "player-2", 3); !errors.Is(err, impl.ErrNpcFrozen) {
		t.Fatalf("Admit on a frozen NPC = %v, want ErrNpcFrozen", err)
	}
	hung, err := w.Hung("npc-1")
	if err != nil || len(hung) != 1 || hung[0].PlayerID != "player-2" {
		t.Fatalf("Hung = %+v/%v, want one parked request from player two", hung, err)
	}
	stored, ok := w.NpcInfo("npc-1")
	if !ok || !stored.Frozen || stored.Hung != 1 {
		t.Fatalf("NpcInfo after freeze = %+v/%v, want the frozen NPC with one parked request", stored, ok)
	}
	if _, err := w.FreezeState("npc-ghost"); !errors.Is(err, impl.ErrNpcMissing) {
		t.Fatalf("FreezeState on an unknown NPC = %v, want ErrNpcMissing", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Hung != 1 {
		t.Fatalf("Stats() = %+v, want one frozen NPC and one parked request", stats)
	}
}

func TestThawStateReleasesParkedDialogs(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	if _, err := w.FreezeState("npc-1"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := w.Admit("npc-1", "player-2", 1); !errors.Is(err, impl.ErrNpcFrozen) {
		t.Fatalf("Admit on a frozen NPC = %v, want ErrNpcFrozen", err)
	}
	view, err := w.ThawState("npc-1")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || view.LeaseID == "" || view.PlayerID != "player-2" {
		t.Fatalf("ThawState = %+v, want the parked request released as a lease", view)
	}
	hung, err := w.Hung("npc-1")
	if err != nil || len(hung) != 0 {
		t.Fatalf("Hung after thaw = %+v/%v, want an empty queue", hung, err)
	}
	if _, err := w.ThawState("npc-1"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen NPC = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want one thaw and one released lease", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	first := admitDialog(t, w, "npc-1", "player-1", 1)
	if _, err := w.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if got := w.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, ok := w.LeaseInfo(first.LeaseID); ok {
		t.Fatalf("LeaseInfo(%s) still reports a lease from the previous generation", first.LeaseID)
	}
	if _, err := w.Renew(first.LeaseID, 2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Renew across generations = %v, want ErrGenerationStale", err)
	}
	if _, err := w.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := w.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	lease := admitDialog(t, w, "npc-1", "player-2", 3)
	if lease.Generation != 2 || lease.Round != 1 {
		t.Fatalf("Admit after rotate = %+v, want round one of generation two", lease)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Active != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one active lease", stats)
	}
}

func TestConcurrentLeasesOnDistinctNpcs(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("npc-%d", n), fmt.Sprintf("player-%d", n), 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		view, ok := w.NpcInfo(fmt.Sprintf("npc-%d", i))
		if !ok || view.LeaseID == "" || view.Round != 1 {
			t.Fatalf("NpcInfo(npc-%d) after the race = %+v/%v, want one active lease", i, view, ok)
		}
	}
	if stats := w.Stats(); stats.Npcs != writers || stats.Active != writers {
		t.Fatalf("Stats() = %+v, want %d active NPCs", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsLeases(t *testing.T) {
	src := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	first := admitDialog(t, src, "npc-1", "player-1", 1)
	admitDialog(t, src, "npc-2", "player-2", 1)
	if _, err := src.Renew(first.LeaseID, 2); err != nil {
		t.Fatalf("Renew: %v", err)
	}
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewNpcDialogLeaseWindow(impl.DialogPolicy{MaxNpcs: 1, MaxLeases: 1, MaxHung: 1, LeaseTTL: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	restored, ok := target.LeaseInfo(first.LeaseID)
	if !ok || restored.Round != 2 || restored.State != impl.LeaseActive {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want round two active", restored, ok)
	}
	if stats := target.Stats(); stats.Npcs != 2 || stats.Admitted != 2 || stats.Renewed != 1 {
		t.Fatalf("Stats after restore = %+v, want both NPCs and both counters", stats)
	}
	lease := admitDialog(t, target, "npc-3", "player-3", 3)
	if lease.Generation != 1 || lease.Round != 1 {
		t.Fatalf("Admit after restore = %+v, want round one of generation one", lease)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewNpcDialogLeaseWindow(dialogPolicy())
	lease := admitDialog(t, w, "keep", "player-1", 1)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-dialog-lease"),
		[]byte("{"),
		[]byte(`{"npcs":[],"leases":[]}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		stored, ok := w.LeaseInfo(lease.LeaseID)
		if !ok || stored.State != impl.LeaseActive || stored.Round != 1 {
			t.Fatalf("LeaseInfo after payload %d = %+v/%v, want the untouched lease", i, stored, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Active != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleRenewMeetsCompareBudget(t *testing.T) {
	policy := impl.DialogPolicy{
		MaxNpcs:       4000,
		MaxLeases:     4000,
		MaxHung:       4000,
		LeaseTTL:      64,
		CompareBudget: 4,
	}
	w := impl.NewNpcDialogLeaseWindow(policy)
	const npcs = 4000
	const renewals = 3

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	durations := make([]time.Duration, 0, npcs*renewals)
	for n := 0; n < npcs; n++ {
		npc := fmt.Sprintf("npc-%d", n)
		lease := admitDialog(t, w, npc, fmt.Sprintf("player-%d", n), 1)
		for round := 2; round <= renewals+1; round++ {
			start := time.Now()
			renewed, err := w.Renew(lease.LeaseID, uint64(round))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s round %d: Renew: %v", npc, round, err)
			}
			if renewed.Round != uint64(round) {
				t.Fatalf("%s round %d: lease round = %d, want %d", npc, round, renewed.Round, round)
			}
			budget := w.Budget()
			if budget.CompareUsed <= 0 || budget.CompareUsed > policy.CompareBudget {
				t.Fatalf("%s round %d: renewal compared %d leases, want 1..%d", npc, round, budget.CompareUsed, policy.CompareBudget)
			}
			durations = append(durations, elapsed)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
		t.Fatalf("%d leases use %d bytes, want at most 48 MiB", npcs, used)
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 60*time.Microsecond {
		t.Fatalf("p99 renewal = %v, want at most 60us", p99)
	}
	if stats := w.Stats(); stats.Admitted != npcs || stats.Renewed != npcs*renewals || stats.Active != npcs {
		t.Fatalf("Stats() = %+v, want %d active NPCs with %d renewals", stats, npcs, npcs*renewals)
	}
	if count := w.CompareCount(); count <= 0 {
		t.Fatalf("CompareCount() = %d, want a positive count", count)
	}
}
