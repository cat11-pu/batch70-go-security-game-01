package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-cache-fill-lease"
)

func fillPolicy() impl.CacheFillPolicy {
	return impl.CacheFillPolicy{
		MaxKeys:         16,
		MaxLeases:       32,
		MaxLeasesPerKey: 1,
		FillBudget:      1000,
		MaxFillBytes:    400,
		MaxDeadline:     600,
		MaxCompares:     20,
	}
}

func acquireFill(t *testing.T, f *impl.CacheFillLease, keyID, owner string, bytes, deadline int) impl.LeaseView {
	t.Helper()
	lease, err := f.Admit(keyID, owner, bytes, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", keyID, owner, bytes, deadline, err)
	}
	return lease
}

// Admission scenarios cover policy replacement, one lease per key, batch
// admission, renewal, hand-off and early release.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	next := impl.CacheFillPolicy{
		MaxKeys:         24,
		MaxLeases:       48,
		MaxLeasesPerKey: 1,
		FillBudget:      2000,
		MaxFillBytes:    500,
		MaxDeadline:     900,
		MaxCompares:     24,
	}
	if err := f.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := f.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.CacheFillPolicy{
		{MaxKeys: 0, MaxLeases: 48, MaxLeasesPerKey: 1, FillBudget: 2000, MaxFillBytes: 500, MaxDeadline: 900, MaxCompares: 24},
		{MaxKeys: 24, MaxLeases: 0, MaxLeasesPerKey: 1, FillBudget: 2000, MaxFillBytes: 500, MaxDeadline: 900, MaxCompares: 24},
		{MaxKeys: 24, MaxLeases: 48, MaxLeasesPerKey: 0, FillBudget: 2000, MaxFillBytes: 500, MaxDeadline: 900, MaxCompares: 24},
		{MaxKeys: 24, MaxLeases: 48, MaxLeasesPerKey: 1, FillBudget: 0, MaxFillBytes: 500, MaxDeadline: 900, MaxCompares: 24},
		{MaxKeys: 24, MaxLeases: 48, MaxLeasesPerKey: 1, FillBudget: 2000, MaxFillBytes: 0, MaxDeadline: 900, MaxCompares: 24},
		{MaxKeys: 24, MaxLeases: 48, MaxLeasesPerKey: 1, FillBudget: 2000, MaxFillBytes: 500, MaxDeadline: 0, MaxCompares: 24},
		{MaxKeys: 24, MaxLeases: 48, MaxLeasesPerKey: 1, FillBudget: 2000, MaxFillBytes: 500, MaxDeadline: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := f.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := f.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitIssuesOneLeasePerCacheKey(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 120, 90)
	if lease.LeaseID == "" || lease.KeyID != "catalog" || lease.Owner != "filler-a" {
		t.Fatalf("Admit = %+v, want a catalog lease held by filler-a", lease)
	}
	if lease.Bytes != 120 || lease.Filled != 0 || lease.Deadline != 90 || lease.Generation != 1 || lease.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one lease at deadline 90", lease)
	}
	if lease.Transfers != 0 {
		t.Fatalf("Admit = %+v, want no hand-off yet", lease)
	}
	key, ok := f.KeyInfo("catalog")
	if !ok || key.Leases != 1 || key.Reserved != 120 || key.Settled != 0 || key.Generation != 1 {
		t.Fatalf("KeyInfo = %+v/%v, want one reserved lease", key, ok)
	}
	if budget := f.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 1 || budget.Keys != 1 {
		t.Fatalf("Budget = %+v, want an untouched shared fill budget", budget)
	}
	count, err := f.Outstanding("catalog")
	if err != nil || count != 1 {
		t.Fatalf("Outstanding(catalog) = %d/%v, want 1", count, err)
	}
	if count, err := f.Outstanding("other"); err != nil || count != 0 {
		t.Fatalf("Outstanding(other) = %d/%v, want 0", count, err)
	}
	if stats := f.Stats(); stats.Admitted != 1 || stats.Keys != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsSecondLeaseAndBadRanges(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	acquireFill(t, f, "catalog", "filler-a", 100, 60)
	if _, err := f.Admit("catalog", "filler-b", 40, 60); !errors.Is(err, impl.ErrKeyBusy) {
		t.Fatalf("second lease on the same key = %v, want ErrKeyBusy", err)
	}
	cases := []struct {
		keyID    string
		owner    string
		bytes    int
		deadline int
		want     error
	}{
		{"", "filler-b", 40, 60, impl.ErrInvalidArgument},
		{"video", "", 40, 60, impl.ErrInvalidArgument},
		{"video", "filler-b", 0, 60, impl.ErrInvalidArgument},
		{"video", "filler-b", 401, 60, impl.ErrFillRange},
		{"video", "filler-b", 40, 0, impl.ErrDeadlineRange},
		{"video", "filler-b", 40, 601, impl.ErrDeadlineRange},
	}
	for i, c := range cases {
		if _, err := f.Admit(c.keyID, c.owner, c.bytes, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d) = %v, want %v", i, c.keyID, c.owner, c.bytes, c.deadline, err, c.want)
		}
	}
	if key, ok := f.KeyInfo("video"); ok || key.Leases != 0 {
		t.Fatalf("KeyInfo(video) = %+v/%v, want no key after every rejection", key, ok)
	}
	if stats := f.Stats(); stats.Rejected != 7 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want seven rejections and one admission", stats)
	}
}

func TestAdmitBatchIsAllOrNothing(t *testing.T) {
	policy := fillPolicy()
	policy.MaxKeys = 8
	policy.MaxLeases = 5
	f := impl.NewCacheFillLease(policy)
	batch, err := f.AdmitBatch([]string{"a", "b", "c", "d"}, "warmer", 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 4 {
		t.Fatalf("AdmitBatch returned %d leases, want 4", len(batch))
	}
	for i, lease := range batch {
		if lease.KeyID == "" || lease.Owner != "warmer" || lease.Bytes != 50 || lease.Generation != 1 {
			t.Fatalf("batch lease %d = %+v, want a generation-one warmer lease", i, lease)
		}
		if count, err := f.Outstanding(lease.KeyID); err != nil || count != 1 {
			t.Fatalf("Outstanding(%q) = %d/%v, want 1", lease.KeyID, count, err)
		}
	}
	if budget := f.Budget(); budget.Leases != 4 || budget.Keys != 4 {
		t.Fatalf("Budget = %+v, want four live leases", budget)
	}
	if _, err := f.AdmitBatch([]string{"a", "e"}, "warmer", 50, 120); !errors.Is(err, impl.ErrKeyBusy) {
		t.Fatalf("batch with a busy key = %v, want ErrKeyBusy", err)
	}
	if key, ok := f.KeyInfo("e"); ok || key.Leases != 0 {
		t.Fatalf("KeyInfo(e) = %+v/%v, want the batch rejected as a whole", key, ok)
	}
	if _, err := f.AdmitBatch([]string{"e", "f"}, "warmer", 50, 120); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("batch over the lease ceiling = %v, want ErrLeaseCap", err)
	}
	if _, err := f.AdmitBatch(nil, "warmer", 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.AdmitBatch([]string{"x", "x"}, "warmer", 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated key = %v, want ErrInvalidArgument", err)
	}
	if budget := f.Budget(); budget.Leases != 4 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want four leases and no charge", budget)
	}
}

func TestRenewAndTransferLease(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 100, 60)
	renewed, err := f.RenewLease(lease.LeaseID, 180)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.Deadline != 180 || renewed.Owner != "filler-a" || renewed.Bytes != 100 {
		t.Fatalf("RenewLease = %+v, want deadline 180 and the original reservation", renewed)
	}
	if _, err := f.RenewLease(lease.LeaseID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := f.RenewLease("ghost#1", 180); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	moved, err := f.TransferLease(lease.LeaseID, "filler-b")
	if err != nil {
		t.Fatalf("TransferLease: %v", err)
	}
	if moved.Owner != "filler-b" || moved.Transfers != 1 || moved.Deadline != 180 {
		t.Fatalf("TransferLease = %+v, want filler-b after one hand-off", moved)
	}
	if _, err := f.TransferLease(lease.LeaseID, ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("hand-off without an owner = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.TransferLease(lease.LeaseID, "filler-c"); err != nil {
		t.Fatalf("second TransferLease: %v", err)
	}
	if _, err := f.TransferLease("ghost#1", "filler-c"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("hand-off of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	current, ok := f.LeaseInfo(lease.LeaseID)
	if !ok || current.Owner != "filler-c" || current.Transfers != 2 {
		t.Fatalf("LeaseInfo = %+v/%v, want filler-c after two hand-offs", current, ok)
	}
	if stats := f.Stats(); stats.Transfers != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want two hand-offs and two rejections", stats)
	}
}

func TestReleaseLeaseReturnsReservation(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 80, 60)
	released, err := f.ReleaseLease(lease.LeaseID)
	if err != nil {
		t.Fatalf("ReleaseLease: %v", err)
	}
	if released.LeaseID != lease.LeaseID || released.KeyID != "catalog" || released.Bytes != 80 {
		t.Fatalf("ReleaseLease = %+v, want the released catalog reservation", released)
	}
	if _, ok := f.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the released lease", lease.LeaseID)
	}
	if count, err := f.Outstanding("catalog"); err != nil || count != 0 {
		t.Fatalf("Outstanding(catalog) = %d/%v, want 0", count, err)
	}
	if key, ok := f.KeyInfo("catalog"); ok || key.Leases != 0 {
		t.Fatalf("KeyInfo(catalog) = %+v/%v, want the key gone", key, ok)
	}
	if budget := f.Budget(); budget.Leases != 0 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the reservation returned untouched", budget)
	}
	if _, err := f.ReleaseLease(lease.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("release of the same lease twice = %v, want ErrLeaseMissing", err)
	}
	if stats := f.Stats(); stats.Released != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats = %+v, want one release and one rejection", stats)
	}
}

// Settlement scenarios charge filled bytes to the shared budget, keep receipt
// records and replay neither charge nor receipt.
func TestSettleChargesFillBudget(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 100, 90)
	first, err := f.Settle(lease.LeaseID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Receipt.Bytes != 40 {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Receipt.ReceiptID == "" || first.Receipt.LeaseID != lease.LeaseID || first.Receipt.KeyID != "catalog" || first.Receipt.Generation != 1 {
		t.Fatalf("Settle receipt = %+v, want a receipt bound to the lease", first.Receipt)
	}
	if first.Compared < 1 || first.Compared > 20 {
		t.Fatalf("Settle compared %d records, want 1..20", first.Compared)
	}
	if budget := f.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	if receipt, ok := f.ReceiptInfo(first.Receipt.ReceiptID); !ok || receipt.Bytes != 40 || receipt.Owner != "filler-a" {
		t.Fatalf("ReceiptInfo = %+v/%v, want the first chunk", receipt, ok)
	}
	if receipts := f.ListReceipts(lease.LeaseID); len(receipts) != 1 || receipts[0].Bytes != 40 {
		t.Fatalf("ListReceipts = %+v, want one forty-byte receipt", receipts)
	}
	second, err := f.Settle(lease.LeaseID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || second.Receipt.ReceiptID == first.Receipt.ReceiptID {
		t.Fatalf("second Settle = %+v, want a full settlement with its own receipt", second)
	}
	current, ok := f.LeaseInfo(lease.LeaseID)
	if !ok || current.Filled != 100 || !current.Settled {
		t.Fatalf("LeaseInfo = %+v/%v, want a fully settled lease", current, ok)
	}
	if receipts := f.ListReceipts(lease.LeaseID); len(receipts) != 2 {
		t.Fatalf("ListReceipts = %+v, want two chunks", receipts)
	}
	if budget := f.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := f.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled lease and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 50, 60)
	if _, err := f.Settle(lease.LeaseID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the reserved bytes = %v, want ErrOverdraft", err)
	}
	if _, err := f.Settle("ghost#1", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := f.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.Settle(lease.LeaseID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := f.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if budget := f.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
	if receipts := f.ListReceipts(lease.LeaseID); len(receipts) != 1 {
		t.Fatalf("ListReceipts = %+v, want one receipt from the accepted settlement", receipts)
	}

	tight := fillPolicy()
	tight.FillBudget = 30
	g := impl.NewCacheFillLease(tight)
	wide := acquireFill(t, g, "catalog", "filler-a", 50, 60)
	if _, err := g.Settle(wide.LeaseID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want the budget untouched", budget)
	}
	if _, err := g.Settle(wide.LeaseID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := g.Settle(wide.LeaseID, 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestSettleBatchSettlesAllReceipts(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 100, 90)
	views, err := f.SettleBatch(lease.LeaseID, []int{20, 30})
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 2 {
		t.Fatalf("SettleBatch returned %d settlements, want 2", len(views))
	}
	if views[0].Consumed != 20 || views[1].Consumed != 30 || views[1].Remaining != 50 {
		t.Fatalf("SettleBatch = %+v, want 20+30 with 50 left", views)
	}
	if budget := f.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used", budget)
	}
	if receipts := f.ListReceipts(lease.LeaseID); len(receipts) != 2 {
		t.Fatalf("ListReceipts = %+v, want two receipts", receipts)
	}
	if _, err := f.SettleBatch(lease.LeaseID, []int{40, 20}); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch with a chunk over the remainder = %v, want ErrOverdraft", err)
	}
	if budget := f.Budget(); budget.Used != 50 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if receipts := f.ListReceipts(lease.LeaseID); len(receipts) != 2 {
		t.Fatalf("ListReceipts after a rejected batch = %+v, want no partial receipt", receipts)
	}
	if _, err := f.SettleBatch(lease.LeaseID, nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.SettleBatch(lease.LeaseID, []int{10, 0}); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a zero chunk = %v, want ErrInvalidArgument", err)
	}
	if _, err := f.SettleBatch("ghost#1", []int{10}); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("batch on an unknown lease = %v, want ErrLeaseMissing", err)
	}
	final, err := f.SettleBatch(lease.LeaseID, []int{50})
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 1 || final[0].Remaining != 0 {
		t.Fatalf("final SettleBatch = %+v, want the lease settled", final)
	}
	if current, ok := f.LeaseInfo(lease.LeaseID); !ok || !current.Settled || current.Filled != 100 {
		t.Fatalf("LeaseInfo = %+v/%v, want a fully settled lease", current, ok)
	}
}

func TestFreezeThawStopsFillAdmission(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 100, 90)
	frozen, err := f.FreezeState("origin-cutover")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "origin-cutover" || frozen.Generation != 1 || frozen.Leases != 1 {
		t.Fatalf("FreezeState = %+v, want the existing lease kept under the frozen table", frozen)
	}
	if _, err := f.Admit("video", "filler-b", 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := f.AdmitBatch([]string{"video", "audio"}, "filler-b", 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := f.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := f.RenewLease(lease.LeaseID, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := f.ReleaseLease(lease.LeaseID); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("release on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := f.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := f.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running table at generation one", thawed)
	}
	if _, err := f.Settle(lease.LeaseID, 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := acquireFill(t, f, "video", "filler-b", 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := f.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := f.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Expiry and rotation scenarios release reservations and retire whole
// generations.
func TestExpireReleasesOverdueLeases(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	short := acquireFill(t, f, "short", "filler-a", 30, 40)
	long := acquireFill(t, f, "long", "filler-b", 70, 90)
	view := f.Expire(60)
	if view.Now != 60 || view.Leases != 1 || view.Keys != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one lease and thirty bytes released", view)
	}
	if _, ok := f.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := f.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its deadline", long.LeaseID)
	}
	if key, ok := f.KeyInfo("short"); ok || key.Leases != 0 {
		t.Fatalf("KeyInfo(short) = %+v/%v, want the key released", key, ok)
	}
	if keys := f.ListKeys(); len(keys) != 1 || keys[0] != "long" {
		t.Fatalf("ListKeys = %+v, want the key with a live lease", keys)
	}
	if budget := f.Budget(); budget.Leases != 1 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the expired reservation released", budget)
	}
	if _, err := f.Settle(long.LeaseID, 70); err != nil {
		t.Fatalf("settlement of the live lease: %v", err)
	}
	if stats := f.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
	if again := f.Expire(60); again.Leases != 0 || again.Released != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to release", again)
	}
}

func TestRotateInvalidatesOldGeneration(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 80, 120)
	view := f.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and one retired lease", view)
	}
	if f.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", f.Generation())
	}
	if _, err := f.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired lease = %v, want ErrStaleGeneration", err)
	}
	if _, ok := f.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the retired lease", lease.LeaseID)
	}
	if keys := f.ListKeys(); len(keys) != 0 {
		t.Fatalf("ListKeys = %+v, want every key retired with the old generation", keys)
	}
	if budget := f.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := acquireFill(t, f, "catalog", "filler-b", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := f.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next := f.Rotate(300); next.Generation != 3 {
		t.Fatalf("second Rotate = %+v, want generation three", next)
	}
}

// Recovery scenarios resume a snapshot on another table and reject malformed
// payloads without a partial state.
func TestSnapshotRestoreKeepsFillState(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	alpha := acquireFill(t, f, "alpha", "filler-a", 100, 90)
	acquireFill(t, f, "beta", "filler-b", 60, 120)
	if _, err := f.Settle(alpha.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewCacheFillLease(impl.CacheFillPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != f.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, f.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 || budget.Leases != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two leases", budget)
	}
	restored, ok := target.LeaseInfo(alpha.LeaseID)
	if !ok || restored.Filled != 40 || restored.Settled || restored.Owner != "filler-a" || restored.Deadline != 90 {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want the partially filled lease", restored, ok)
	}
	if receipts := target.ListReceipts(alpha.LeaseID); len(receipts) != 1 || receipts[0].Bytes != 40 {
		t.Fatalf("ListReceipts after restore = %+v, want the recorded chunk", receipts)
	}
	beta, ok := target.KeyInfo("beta")
	if !ok || beta.Reserved != 60 || beta.Leases != 1 {
		t.Fatalf("KeyInfo(beta) after restore = %+v/%v, want the untouched reservation", beta, ok)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	f := impl.NewCacheFillLease(fillPolicy())
	lease := acquireFill(t, f, "catalog", "filler-a", 100, 90)
	if _, err := f.Settle(lease.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewCacheFillLease(fillPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-cache-fill-lease"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.LeaseInfo(lease.LeaseID); !ok || restored.Filled != 40 {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct cache keys and distinct leases; the same
// key is exercised only by the sequential admission tests.
func TestConcurrentDistinctKeysAdmitIndependently(t *testing.T) {
	policy := fillPolicy()
	policy.MaxKeys = 8
	policy.MaxLeases = 8
	f := impl.NewCacheFillLease(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = f.Admit(fmt.Sprintf("key-%02d", n), "warmer", 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if keys := f.ListKeys(); len(keys) != writers {
		t.Fatalf("ListKeys = %+v, want %d keys", keys, writers)
	}
	if budget := f.Budget(); budget.Leases != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no charge", budget, writers)
	}
	if stats := f.Stats(); stats.Admitted != int64(writers) {
		t.Fatalf("Stats = %+v, want every admission counted", stats)
	}
}

func TestConcurrentDistinctLeasesSettleOnce(t *testing.T) {
	policy := fillPolicy()
	policy.MaxKeys = 8
	policy.MaxLeases = 8
	f := impl.NewCacheFillLease(policy)
	keys := make([]string, 8)
	for i := range keys {
		keys[i] = fmt.Sprintf("key-%02d", i)
	}
	batch, err := f.AdmitBatch(keys, "flusher", 10, 90)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(batch))
	for i, lease := range batch {
		wg.Add(1)
		go func(n int, leaseID string) {
			defer wg.Done()
			_, errs[n] = f.Settle(leaseID, 5)
		}(i, lease.LeaseID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := f.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	if stats := f.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled leases", stats)
	}
	for i, lease := range batch {
		if receipts := f.ListReceipts(lease.LeaseID); len(receipts) != 1 {
			t.Fatalf("lease %d receipts = %+v, want exactly one", i, receipts)
		}
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideCacheFillLeaseMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 20
	for _, total := range []int{30000, 70000} {
		policy := impl.CacheFillPolicy{
			MaxKeys:         total,
			MaxLeases:       total,
			MaxLeasesPerKey: 1,
			FillBudget:      total * 4,
			MaxFillBytes:    8,
			MaxDeadline:     1 << 30,
			MaxCompares:     maxCompare,
		}
		f := impl.NewCacheFillLease(policy)
		leaseIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			lease := acquireFill(t, f, fmt.Sprintf("key-%07d", i), "warmer", 2, 1000)
			leaseIDs = append(leaseIDs, lease.LeaseID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 56 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := f.Settle(leaseIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, leaseIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 260*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 260us", total, p99)
		}
		if stats := f.Stats(); stats.Leases != total || stats.Admitted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
