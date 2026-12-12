package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-fuzz-corpus-lease"
)

func leasePolicy() impl.CorpusPolicy {
	return impl.CorpusPolicy{
		MaxCorpus:          8,
		MaxLeases:          16,
		MaxLeasesPerCorpus: 2,
		LoanBudget:         1000,
		MaxPriority:        10,
		MaxRuns:            200,
		MaxDeadline:        600,
		MaxCompares:        48,
	}
}

func borrowLease(t *testing.T, p *impl.FuzzCorpusLease, leaseID, corpusID string, priority, runs, deadline int) impl.LeaseView {
	t.Helper()
	lease, err := p.Admit(leaseID, corpusID, priority, runs, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", leaseID, corpusID, priority, runs, deadline, err)
	}
	return lease
}

// Admission scenarios: policy replacement, one lease per corpus key, grouped
// lending and the per-corpus ceiling.
func TestApplyPolicySwapsCorpusBounds(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	next := impl.CorpusPolicy{
		MaxCorpus:          12,
		MaxLeases:          24,
		MaxLeasesPerCorpus: 4,
		LoanBudget:         1500,
		MaxPriority:        12,
		MaxRuns:            300,
		MaxDeadline:        900,
		MaxCompares:        64,
	}
	if err := p.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := p.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsBadCorpusBounds(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	cases := []impl.CorpusPolicy{
		{MaxCorpus: 0, MaxLeases: 16, MaxLeasesPerCorpus: 2, LoanBudget: 1000, MaxPriority: 10, MaxRuns: 200, MaxDeadline: 600, MaxCompares: 48},
		{MaxCorpus: 8, MaxLeases: 0, MaxLeasesPerCorpus: 2, LoanBudget: 1000, MaxPriority: 10, MaxRuns: 200, MaxDeadline: 600, MaxCompares: 48},
		{MaxCorpus: 8, MaxLeases: 16, MaxLeasesPerCorpus: 0, LoanBudget: 1000, MaxPriority: 10, MaxRuns: 200, MaxDeadline: 600, MaxCompares: 48},
		{MaxCorpus: 8, MaxLeases: 16, MaxLeasesPerCorpus: 2, LoanBudget: 0, MaxPriority: 10, MaxRuns: 200, MaxDeadline: 600, MaxCompares: 48},
		{MaxCorpus: 8, MaxLeases: 16, MaxLeasesPerCorpus: 2, LoanBudget: 1000, MaxPriority: 10, MaxRuns: 200, MaxDeadline: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := p.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := p.Policy(); got != leasePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitLendsCorpusLease(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	lease := borrowLease(t, p, "lease-1", "corpus-alpha", 5, 120, 90)
	if lease.LeaseID != "lease-1" || lease.CorpusID != "corpus-alpha" || lease.Priority != 5 {
		t.Fatalf("Admit = %+v, want lease-1 under corpus-alpha at priority five", lease)
	}
	if lease.Runs != 120 || lease.Executed != 0 || lease.Deadline != 90 || lease.Generation != 1 || lease.Returned {
		t.Fatalf("Admit = %+v, want a fresh generation-one lease at 120 runs", lease)
	}
	corpus, ok := p.CorpusInfo("corpus-alpha")
	if !ok || corpus.Leases != 1 || corpus.Reserved != 120 || corpus.Executed != 0 || corpus.Generation != 1 {
		t.Fatalf("CorpusInfo = %+v/%v, want one reserved lease", corpus, ok)
	}
	if budget := p.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Corpus != 1 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want an untouched shared loan budget", budget)
	}
	if window := p.WindowInfo(); window.Generation != 1 || window.Corpus != 1 || window.Leases != 1 || window.Borrowed != 1 || window.Executed != 0 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live lease in a clean window", window)
	}
	if stats := p.Stats(); stats.Admitted != 1 || stats.Corpus != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsDuplicateLeaseAndBadRanges(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	borrowLease(t, p, "lease-1", "corpus-alpha", 5, 100, 90)
	if _, err := p.Admit("lease-2", "corpus-alpha", 5, 40, 60); !errors.Is(err, impl.ErrCorpusBusy) {
		t.Fatalf("second lease on the same corpus = %v, want ErrCorpusBusy", err)
	}
	if _, err := p.Admit("lease-1", "corpus-beta", 5, 40, 60); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("repeated lease identifier = %v, want ErrLeaseExists", err)
	}
	cases := []struct {
		leaseID  string
		corpusID string
		priority int
		runs     int
		deadline int
		want     error
	}{
		{"", "corpus-beta", 5, 40, 60, impl.ErrInvalidArgument},
		{"lease-2", "", 5, 40, 60, impl.ErrInvalidArgument},
		{"lease-2", "corpus-beta", 11, 40, 60, impl.ErrPriorityRange},
		{"lease-2", "corpus-beta", 5, 0, 60, impl.ErrInvalidArgument},
		{"lease-2", "corpus-beta", 5, 201, 60, impl.ErrRunsRange},
		{"lease-2", "corpus-beta", 5, 40, 0, impl.ErrDeadlineRange},
		{"lease-2", "corpus-beta", 5, 40, 601, impl.ErrDeadlineRange},
	}
	for i, c := range cases {
		if _, err := p.Admit(c.leaseID, c.corpusID, c.priority, c.runs, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d) = %v, want %v", i, c.leaseID, c.corpusID, c.priority, c.runs, c.deadline, err, c.want)
		}
	}
	if _, ok := p.CorpusInfo("corpus-beta"); ok {
		t.Fatalf("CorpusInfo(corpus-beta) reported a corpus after every rejection")
	}
	if stats := p.Stats(); stats.Rejected != 9 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want nine rejections and one admission", stats)
	}
}

func TestAdmitBatchLendsWholeCorpus(t *testing.T) {
	policy := leasePolicy()
	policy.MaxCorpus = 4
	policy.MaxLeases = 8
	policy.MaxLeasesPerCorpus = 3
	p := impl.NewFuzzCorpusLease(policy)
	batch, err := p.AdmitBatch("corpus-a", []string{"l-1", "l-2", "l-3"}, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(batch))
	}
	for i, lease := range batch {
		if lease.CorpusID != "corpus-a" || lease.Priority != 4 || lease.Runs != 50 || lease.Generation != 1 {
			t.Fatalf("batch lease %d = %+v, want a generation-one corpus-a lease", i, lease)
		}
	}
	if _, err := p.AdmitBatch("corpus-b", []string{"l-4", "l-5", "l-6"}, 4, 50, 120); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	if _, err := p.AdmitBatch("corpus-c", []string{"l-7", "l-8", "l-9"}, 4, 50, 120); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("batch over the lease ceiling = %v, want ErrLeaseCap", err)
	}
	if _, err := p.AdmitBatch("corpus-a", []string{"l-10"}, 4, 50, 120); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("batch over the per-corpus ceiling = %v, want ErrLeaseCap", err)
	}
	if _, err := p.AdmitBatch("corpus-a", []string{"l-10", "l-10"}, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated lease = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.AdmitBatch("corpus-a", nil, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if budget := p.Budget(); budget.Leases != 6 || budget.Corpus != 2 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want six leases under two corpus keys", budget)
	}
}

// Settlement scenarios charge executed runs to the shared loan budget and keep
// the per-lease remainder.
func TestSettleChargesLoanBudget(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	lease := borrowLease(t, p, "lease-1", "corpus-alpha", 5, 100, 90)
	first, err := p.Settle(lease.LeaseID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Lease.Executed != 40 || first.Lease.Returned {
		t.Fatalf("Settle = %+v, want forty executed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 48 {
		t.Fatalf("Settle compared %d records, want 1..48", first.Compared)
	}
	if budget := p.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	usage, err := p.Usage("corpus-alpha")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Leases != 1 || usage.Reserved != 100 || usage.Executed != 40 || usage.Remaining != 60 {
		t.Fatalf("Usage = %+v, want forty of one hundred executed", usage)
	}
	second, err := p.Settle(lease.LeaseID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || second.Lease.Executed != 100 || second.Lease.Returned {
		t.Fatalf("second Settle = %+v, want every run executed and the lease still held", second)
	}
	if budget := p.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if p.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unexecuted lease", p.Pending())
	}
	if stats := p.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one executed lease and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	lease := borrowLease(t, p, "lease-1", "corpus-alpha", 2, 50, 60)
	if _, err := p.Settle(lease.LeaseID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the lease runs = %v, want ErrOverdraft", err)
	}
	if _, err := p.Settle("ghost-1", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := p.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.Settle(lease.LeaseID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := p.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrLeaseExhausted) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseExhausted", err)
	}
	if budget := p.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := leasePolicy()
	tight.LoanBudget = 30
	q := impl.NewFuzzCorpusLease(tight)
	limited := borrowLease(t, q, "lease-1", "corpus-alpha", 2, 50, 60)
	if _, err := q.Settle(limited.LeaseID, 40); !errors.Is(err, impl.ErrLoanBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrLoanBudgetExhausted", err)
	}
	if budget := q.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := q.Settle(limited.LeaseID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := q.Settle(limited.LeaseID, 20); !errors.Is(err, impl.ErrLoanBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrLoanBudgetExhausted", err)
	}
	if budget := q.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestSettleBatchSettlesCorpusInPriorityOrder(t *testing.T) {
	policy := leasePolicy()
	policy.MaxLeasesPerCorpus = 4
	p := impl.NewFuzzCorpusLease(policy)
	borrowLease(t, p, "lease-low", "corpus-p", 1, 40, 90)
	borrowLease(t, p, "lease-high", "corpus-p", 9, 40, 90)
	borrowLease(t, p, "lease-mid", "corpus-p", 5, 40, 90)
	views, err := p.SettleBatch("corpus-p", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Lease.LeaseID, views[1].Lease.LeaseID, views[2].Lease.LeaseID}
	if order[0] != "lease-high" || order[1] != "lease-mid" || order[2] != "lease-low" {
		t.Fatalf("SettleBatch order = %v, want descending priority", order)
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
	}
	if budget := p.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := p.SettleBatch("corpus-p", 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the run remainder = %v, want ErrOverdraft", err)
	}
	if budget := p.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := p.SettleBatch("ghost-p", 10); !errors.Is(err, impl.ErrCorpusMissing) {
		t.Fatalf("batch on an unknown corpus = %v, want ErrCorpusMissing", err)
	}
	if _, err := p.SettleBatch("corpus-p", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-lease settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := p.SettleBatch("corpus-p", 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 || final[0].Lease.Executed != 40 {
		t.Fatalf("final SettleBatch = %+v, want every lease executed", final)
	}
	if budget := p.Budget(); budget.Used != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if p.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every lease executed", p.Pending())
	}
	if stats := p.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three executed leases", stats)
	}
}

func TestRenewLeaseMovesDeadline(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	lease := borrowLease(t, p, "lease-1", "corpus-alpha", 3, 45, 60)
	renewed, err := p.RenewLease(lease.LeaseID, 120)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.Deadline != 120 || renewed.LeaseID != lease.LeaseID || renewed.Runs != 45 {
		t.Fatalf("RenewLease = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := p.RenewLease(lease.LeaseID, 30); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal to an earlier deadline = %v, want ErrDeadlineRange", err)
	}
	if _, err := p.RenewLease(lease.LeaseID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := p.RenewLease("ghost-1", 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if budget := p.Budget(); budget.Used != 0 || budget.Leases != 1 {
		t.Fatalf("Budget after renewal = %+v, want the lease untouched", budget)
	}
	if stats := p.Stats(); stats.Renewed != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want one renewal and three rejections", stats)
	}
}

// Return scenarios cover early release and return after every run executed.
func TestReleaseAndReturnLeaseWindows(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	borrowLease(t, p, "lease-a", "corpus-a", 3, 45, 60)
	borrowLease(t, p, "lease-b", "corpus-b", 4, 30, 90)
	borrowLease(t, p, "lease-c", "corpus-c", 2, 20, 90)

	released, err := p.ReleaseLease("lease-b")
	if err != nil {
		t.Fatalf("ReleaseLease: %v", err)
	}
	if released.LeaseID != "lease-b" || released.Runs != 30 || !released.Returned {
		t.Fatalf("ReleaseLease = %+v, want the released lease", released)
	}
	if _, ok := p.LeaseInfo("lease-b"); ok {
		t.Fatalf("LeaseInfo(lease-b) still reports the released lease")
	}
	if _, ok := p.CorpusInfo("corpus-b"); ok {
		t.Fatalf("CorpusInfo(corpus-b) still reports the released corpus")
	}
	if _, err := p.ReturnLease("lease-a"); !errors.Is(err, impl.ErrOutstanding) {
		t.Fatalf("return of an unexecuted lease = %v, want ErrOutstanding", err)
	}
	if _, err := p.Settle("lease-c", 20); err != nil {
		t.Fatalf("Settle(lease-c): %v", err)
	}
	closed, err := p.ReturnLease("lease-c")
	if err != nil {
		t.Fatalf("ReturnLease: %v", err)
	}
	if closed.LeaseID != "lease-c" || !closed.Returned || closed.Executed != 20 {
		t.Fatalf("ReturnLease = %+v, want the fully executed lease returned", closed)
	}
	if _, ok := p.LeaseInfo("lease-c"); ok {
		t.Fatalf("LeaseInfo(lease-c) still reports the returned lease")
	}
	if budget := p.Budget(); budget.Used != 20 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want twenty used and one held lease", budget)
	}
	if _, err := p.ReturnLease("ghost-1"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("return of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := p.ReleaseLease("lease-b"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("release of a returned lease = %v, want ErrLeaseMissing", err)
	}
	if stats := p.Stats(); stats.Settled != 1 {
		t.Fatalf("Stats = %+v, want one executed lease", stats)
	}
}

// Expiry scenarios return leases at the deadline and drop empty corpus keys.
func TestExpireReturnsLeasesAtDeadline(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	borrowLease(t, p, "l-1", "corpus-a", 3, 30, 40)
	borrowLease(t, p, "l-2", "corpus-a", 4, 40, 90)
	borrowLease(t, p, "l-3", "corpus-b", 2, 20, 30)
	view, err := p.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Leases != 2 || view.Corpus != 1 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two leases returned and corpus-b dropped", view)
	}
	if _, ok := p.LeaseInfo("l-1"); ok {
		t.Fatalf("LeaseInfo(l-1) still reports the expired lease")
	}
	if _, ok := p.CorpusInfo("corpus-b"); ok {
		t.Fatalf("CorpusInfo(corpus-b) still reports the expired corpus")
	}
	if corpus := p.ListCorpus(); len(corpus) != 1 || corpus[0].CorpusID != "corpus-a" {
		t.Fatalf("ListCorpus = %+v, want corpus-a with a live lease", corpus)
	}
	if budget := p.Budget(); budget.Leases != 1 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the expired runs returned", budget)
	}
	if stats := p.Stats(); stats.Expired != 2 {
		t.Fatalf("Stats = %+v, want two expired leases", stats)
	}
	second, err := p.Expire(100)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Leases != 1 || second.Corpus != 1 || second.Released != 40 {
		t.Fatalf("second Expire = %+v, want the last lease returned", second)
	}
	if corpus := p.ListCorpus(); len(corpus) != 0 {
		t.Fatalf("ListCorpus = %+v, want every corpus key dropped", corpus)
	}
}

func TestRotateInvalidatesOldLeases(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	borrowLease(t, p, "l-1", "corpus-a", 5, 80, 120)
	borrowLease(t, p, "l-2", "corpus-b", 4, 50, 120)
	view, err := p.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two returned leases", view)
	}
	if p.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", p.Generation())
	}
	if _, err := p.Settle("l-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a stale lease = %v, want ErrStaleGeneration", err)
	}
	if _, ok := p.LeaseInfo("l-1"); ok {
		t.Fatalf("LeaseInfo(l-1) still reports the stale lease")
	}
	if corpus := p.ListCorpus(); len(corpus) != 0 {
		t.Fatalf("ListCorpus = %+v, want every corpus key dropped", corpus)
	}
	if budget := p.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := borrowLease(t, p, "l-1", "corpus-a", 5, 40, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := p.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := p.Rotate(300); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestFreezeThawPausesCorpusLease(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	borrowLease(t, p, "lease-1", "corpus-alpha", 5, 100, 90)
	frozen, err := p.FreezeState("triage-freeze")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "triage-freeze" || frozen.Generation != 1 || frozen.Leases != 1 {
		t.Fatalf("FreezeState = %+v, want one live lease under the frozen pool", frozen)
	}
	if _, err := p.Admit("lease-2", "corpus-beta", 5, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("lending on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.AdmitBatch("corpus-beta", []string{"lease-2"}, 5, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch lending on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.RenewLease("lease-1", 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.ReleaseLease("lease-1"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("early release on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.Settle("lease-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.SettleBatch("corpus-alpha", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch settlement on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.ReturnLease("lease-1"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("return on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.Expire(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.Rotate(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen pool = %v, want ErrFrozen", err)
	}
	if _, err := p.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := p.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running pool at generation one", thawed)
	}
	if _, err := p.Settle("lease-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := borrowLease(t, p, "lease-2", "corpus-beta", 5, 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := p.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := p.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios resume an opaque snapshot on another instance and reject
// malformed payloads atomically.
func TestSnapshotRestoreKeepsCorpusState(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	borrowLease(t, p, "l-1", "corpus-a", 5, 100, 90)
	borrowLease(t, p, "l-2", "corpus-b", 2, 60, 120)
	if _, err := p.Settle("l-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewFuzzCorpusLease(impl.CorpusPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != leasePolicy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, leasePolicy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 || budget.Leases != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two leases", budget)
	}
	restored, ok := target.LeaseInfo("l-1")
	if !ok || restored.Executed != 40 || restored.Returned || restored.Priority != 5 || restored.Deadline != 90 {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want the partially executed lease", restored, ok)
	}
	corpus, ok := target.CorpusInfo("corpus-a")
	if !ok || corpus.Leases != 1 || corpus.Reserved != 100 || corpus.Executed != 40 {
		t.Fatalf("CorpusInfo after restore = %+v/%v, want forty of one hundred executed", corpus, ok)
	}
	usage, err := target.Usage("corpus-b")
	if err != nil || usage.Remaining != 60 || usage.Executed != 0 {
		t.Fatalf("Usage(corpus-b) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle("l-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
	if _, err := target.ReturnLease("l-2"); err != nil {
		t.Fatalf("ReturnLease after restore: %v", err)
	}
	if _, ok := target.LeaseInfo("l-2"); ok {
		t.Fatalf("LeaseInfo(l-2) still reports the returned lease")
	}
}

func TestSnapshotRestoreRejectsBadLeasePayload(t *testing.T) {
	p := impl.NewFuzzCorpusLease(leasePolicy())
	borrowLease(t, p, "l-1", "corpus-a", 5, 100, 90)
	borrowLease(t, p, "l-2", "corpus-b", 2, 60, 120)
	if _, err := p.Settle("l-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewFuzzCorpusLease(leasePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-corpus-lease"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Leases != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.LeaseInfo("l-1"); !ok || restored.Executed != 40 {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct corpus keys and distinct lease
// identifiers; the same key is exercised only by the sequential tests.
func TestConcurrentDistinctCorpusLendIndependently(t *testing.T) {
	policy := leasePolicy()
	policy.MaxCorpus = 8
	policy.MaxLeases = 8
	policy.MaxLeasesPerCorpus = 1
	p := impl.NewFuzzCorpusLease(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = p.Admit(fmt.Sprintf("lease-%02d", n), fmt.Sprintf("corpus-%02d", n), 3, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if corpus := p.ListCorpus(); len(corpus) != workers {
		t.Fatalf("ListCorpus = %+v, want %d corpus keys", corpus, workers)
	}
	if budget := p.Budget(); budget.Leases != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = p.Settle(fmt.Sprintf("lease-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := p.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := p.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight executed leases", stats)
	}
}

// Wide scale: lending and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideLeasePoolMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 48
	for _, total := range []int{50000, 100000} {
		policy := impl.CorpusPolicy{
			MaxCorpus:          total,
			MaxLeases:          total,
			MaxLeasesPerCorpus: 1,
			LoanBudget:         total * 4,
			MaxPriority:        10,
			MaxRuns:            2,
			MaxDeadline:        1 << 30,
			MaxCompares:        maxCompare,
		}
		p := impl.NewFuzzCorpusLease(policy)
		leaseIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			corpusID := fmt.Sprintf("corpus-%07d", i)
			leaseID := fmt.Sprintf("lease-%07d", i)
			borrowLease(t, p, leaseID, corpusID, i%10, 2, 1000)
			leaseIDs = append(leaseIDs, leaseID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := p.Settle(leaseIDs[i%total], 1)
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
		if p99 > 280*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 280us", total, p99)
		}
		if stats := p.Stats(); stats.Leases != total || stats.Admitted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
