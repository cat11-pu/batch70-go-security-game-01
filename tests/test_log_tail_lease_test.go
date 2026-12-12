package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-infra-log-tail-lease"
)

func tailPolicy() impl.TailPolicy {
	return impl.TailPolicy{
		MaxFiles:         8,
		MaxLeases:        16,
		MaxLeasesPerFile: 1,
		ReadBudget:       1000,
		MaxSpan:          400,
		MaxCursor:        1 << 20,
		MaxExpiry:        600,
		MaxCompares:      64,
	}
}

func followFile(t *testing.T, s *impl.LogTailLease, fileID, leaseID string, span, expiresAt int) impl.LeaseView {
	t.Helper()
	lease, err := s.Admit(fileID, leaseID, span, expiresAt)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", fileID, leaseID, span, expiresAt, err)
	}
	return lease
}

// Admission scenarios cover policy replacement, one lease per file, grouped
// tailing, renewal and release.
func TestApplyPolicyReplacesTailBounds(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	next := impl.TailPolicy{
		MaxFiles:         12,
		MaxLeases:        24,
		MaxLeasesPerFile: 2,
		ReadBudget:       1500,
		MaxSpan:          800,
		MaxCursor:        1 << 21,
		MaxExpiry:        900,
		MaxCompares:      96,
	}
	if err := s.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := s.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	cases := []impl.TailPolicy{
		{MaxFiles: 0, MaxLeases: 16, MaxLeasesPerFile: 1, ReadBudget: 1000, MaxSpan: 400, MaxCursor: 1 << 20, MaxExpiry: 600, MaxCompares: 64},
		{MaxFiles: 8, MaxLeases: 0, MaxLeasesPerFile: 1, ReadBudget: 1000, MaxSpan: 400, MaxCursor: 1 << 20, MaxExpiry: 600, MaxCompares: 64},
		{MaxFiles: 8, MaxLeases: 16, MaxLeasesPerFile: 0, ReadBudget: 1000, MaxSpan: 400, MaxCursor: 1 << 20, MaxExpiry: 600, MaxCompares: 64},
		{MaxFiles: 8, MaxLeases: 16, MaxLeasesPerFile: 1, ReadBudget: 0, MaxSpan: 400, MaxCursor: 1 << 20, MaxExpiry: 600, MaxCompares: 64},
		{MaxFiles: 8, MaxLeases: 16, MaxLeasesPerFile: 1, ReadBudget: 1000, MaxSpan: 0, MaxCursor: 1 << 20, MaxExpiry: 600, MaxCompares: 64},
		{MaxFiles: 8, MaxLeases: 16, MaxLeasesPerFile: 1, ReadBudget: 1000, MaxSpan: 400, MaxCursor: 1 << 20, MaxExpiry: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := s.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := s.Policy(); got != tailPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesLeaseAndReservesSpan(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	lease := followFile(t, s, "api.log", "lease-api-1", 120, 90)
	if lease.LeaseID != "lease-api-1" || lease.FileID != "api.log" || lease.Span != 120 {
		t.Fatalf("Admit = %+v, want a 120 byte lease on api.log", lease)
	}
	if lease.ExpiresAt != 90 || lease.Generation != 1 || lease.Consumed != 0 || lease.Cursor != 0 || lease.Settled || lease.Released {
		t.Fatalf("Admit = %+v, want a fresh generation-one lease at cursor zero", lease)
	}
	file, ok := s.FileInfo("api.log")
	if !ok || file.Leases != 1 || file.Settled != 0 || file.Cursor != 0 || file.Generation != 1 {
		t.Fatalf("FileInfo = %+v/%v, want one live lease at generation one", file, ok)
	}
	if s.Handles() != 1 || s.Pending() != 1 {
		t.Fatalf("Handles/Pending = %d/%d, want one held handle", s.Handles(), s.Pending())
	}
	if budget := s.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Files != 1 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the untouched read budget", budget)
	}
	if summary := s.TailSummary(); summary.Generation != 1 || summary.Files != 1 || summary.Leases != 1 || summary.Handles != 1 || summary.Frozen {
		t.Fatalf("TailSummary = %+v, want one live handle in a clean generation", summary)
	}
	if stats := s.Stats(); stats.Admitted != 1 || stats.Files != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsDuplicateLeaseAndBadRanges(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	followFile(t, s, "api.log", "lease-api-1", 100, 60)
	cases := []struct {
		fileID    string
		leaseID   string
		span      int
		expiresAt int
		want      error
	}{
		{"backup.log", "lease-api-1", 50, 60, impl.ErrLeaseExists},
		{"api.log", "lease-api-2", 50, 60, impl.ErrLeaseCap},
		{"index.log", "lease-index-1", 0, 60, impl.ErrInvalidArgument},
		{"index.log", "lease-index-1", 401, 60, impl.ErrSpanRange},
		{"index.log", "lease-index-1", 50, 0, impl.ErrExpiryRange},
		{"index.log", "lease-index-1", 50, 601, impl.ErrExpiryRange},
		{"", "lease-index-1", 50, 60, impl.ErrInvalidArgument},
		{"index.log", "", 50, 60, impl.ErrInvalidArgument},
	}
	for i, c := range cases {
		if _, err := s.Admit(c.fileID, c.leaseID, c.span, c.expiresAt); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d) = %v, want %v", i, c.fileID, c.leaseID, c.span, c.expiresAt, err, c.want)
		}
	}
	if file, ok := s.FileInfo("backup.log"); ok || file.Leases != 0 {
		t.Fatalf("FileInfo(backup.log) after every rejection = %+v/%v, want no file", file, ok)
	}
	if stats := s.Stats(); stats.Rejected != 8 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want eight rejections and one admission", stats)
	}
}

func TestAdmitGroupKeepsPerFileCeiling(t *testing.T) {
	policy := tailPolicy()
	policy.MaxFiles = 4
	policy.MaxLeases = 8
	policy.MaxLeasesPerFile = 3
	s := impl.NewLogTailLease(policy)
	group, err := s.AdmitGroup("worker.log", []string{"w-1", "w-2", "w-3"}, 40, 120)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitGroup returned %d leases, want 3", len(group))
	}
	for i, lease := range group {
		if lease.FileID != "worker.log" || lease.Span != 40 || lease.Settled || lease.Released {
			t.Fatalf("AdmitGroup lease %d = %+v, want a live worker lease", i, lease)
		}
	}
	if _, err := s.AdmitGroup("worker.log", []string{"w-4"}, 40, 120); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("group over the per-file ceiling = %v, want ErrLeaseCap", err)
	}
	if _, err := s.AdmitGroup("worker.log", nil, 40, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.AdmitGroup("sidecar.log", []string{"side-1", "side-1"}, 20, 120); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("group with a repeated lease identifier = %v, want ErrLeaseExists", err)
	}
	if file, ok := s.FileInfo("worker.log"); !ok || file.Leases != 3 {
		t.Fatalf("FileInfo = %+v/%v, want three live leases", file, ok)
	}
	if leases := s.ListLeases("worker.log"); len(leases) != 3 || leases[0].LeaseID != "w-1" || leases[2].LeaseID != "w-3" {
		t.Fatalf("ListLeases = %+v, want the three leases in identifier order", leases)
	}
	if usage, err := s.Usage("worker.log"); err != nil || usage.Leases != 3 || usage.Reserved != 120 || usage.Settled != 0 || usage.Remaining != 120 {
		t.Fatalf("Usage = %+v/%v, want three untouched leases", usage, err)
	}
}

func TestRenewLeaseExtendsExpiry(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	lease := followFile(t, s, "ingest.log", "lease-ingest-1", 60, 60)
	if _, err := s.Settle(lease.LeaseID, 20); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	renewed, err := s.RenewLease(lease.LeaseID, 180)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.ExpiresAt != 180 || renewed.Consumed != 20 || renewed.Cursor != 20 || renewed.Span != 60 || renewed.Settled {
		t.Fatalf("RenewLease = %+v, want the expiry moved to 180 with the cursor kept", renewed)
	}
	if _, err := s.RenewLease(lease.LeaseID, 601); !errors.Is(err, impl.ErrExpiryRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrExpiryRange", err)
	}
	if _, err := s.RenewLease("lease-ghost-1", 180); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if stats := s.Stats(); stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one renewal", stats)
	}
}

func TestReleaseLeaseReturnsUnreadSpan(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	lease := followFile(t, s, "audit.log", "lease-audit-1", 80, 90)
	if _, err := s.Settle(lease.LeaseID, 30); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	released, err := s.ReleaseLease(lease.LeaseID)
	if err != nil {
		t.Fatalf("ReleaseLease: %v", err)
	}
	if released.LeaseID != lease.LeaseID || released.Consumed != 30 || released.Span != 80 || !released.Released {
		t.Fatalf("ReleaseLease = %+v, want the lease closed with thirty bytes read", released)
	}
	if _, ok := s.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the released lease", lease.LeaseID)
	}
	if _, ok := s.FileInfo("audit.log"); ok || s.Handles() != 0 {
		t.Fatalf("FileInfo/Handles after release = %v/%d, want the handle dropped", ok, s.Handles())
	}
	if budget := s.Budget(); budget.Used != 30 || budget.Remaining != 970 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want thirty read bytes kept and no live lease", budget)
	}
	if _, err := s.ReleaseLease(lease.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("released lease repeated = %v, want ErrLeaseMissing", err)
	}
}

// Settlement scenarios cover cursor progress against the shared budget, replay
// and overdraft rejection, and one batch for a whole file.
func TestSettleAdvancesCursorAndChargesBudget(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	lease := followFile(t, s, "impact.log", "lease-impact-1", 100, 120)
	first, err := s.Settle(lease.LeaseID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Lease.Cursor != 40 || first.Lease.Settled {
		t.Fatalf("Settle = %+v, want forty read and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 64 {
		t.Fatalf("Settle compared %d lease records, want 1..64", first.Compared)
	}
	if budget := s.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty bytes read", budget)
	}
	if file, ok := s.FileInfo("impact.log"); !ok || file.Settled != 40 || file.Cursor != 40 {
		t.Fatalf("FileInfo = %+v/%v, want the cursor at forty", file, ok)
	}
	second, err := s.Settle(lease.LeaseID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Settled || second.Lease.Cursor != 100 {
		t.Fatalf("second Settle = %+v, want the lease settled at cursor 100", second)
	}
	if budget := s.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred bytes read", budget)
	}
	if stats := s.Stats(); stats.Settled != 2 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want two settlements and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	lease := followFile(t, s, "recoil.log", "lease-recoil-1", 50, 60)
	if _, err := s.Settle(lease.LeaseID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the reserved span = %v, want ErrOverdraft", err)
	}
	if _, err := s.Settle("lease-ghost-1", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := s.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.Settle(lease.LeaseID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := s.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if _, err := s.RenewLease(lease.LeaseID, 90); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("renewal of a settled lease = %v, want ErrLeaseSettled", err)
	}
	if budget := s.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty bytes used after rejected retries", budget)
	}

	tight := tailPolicy()
	tight.ReadBudget = 30
	small := impl.NewLogTailLease(tight)
	spare := followFile(t, small, "tight.log", "lease-tight-1", 50, 60)
	if _, err := small.Settle(spare.LeaseID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the read budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := small.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after a rejected settlement = %+v, want the read budget untouched", budget)
	}
}

func TestSettleBatchChargesEveryLease(t *testing.T) {
	policy := tailPolicy()
	policy.MaxFiles = 4
	policy.MaxLeases = 8
	policy.MaxLeasesPerFile = 3
	s := impl.NewLogTailLease(policy)
	if _, err := s.AdmitGroup("batch.log", []string{"b-1", "b-2", "b-3"}, 50, 120); err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	views, err := s.SettleBatch("batch.log", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 40 || view.Lease.Cursor != 10 {
			t.Fatalf("SettleBatch settlement %d = %+v, want ten read from each lease", i, view)
		}
	}
	if budget := s.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty bytes read", budget)
	}
	if file, ok := s.FileInfo("batch.log"); !ok || file.Settled != 30 || file.Cursor != 10 {
		t.Fatalf("FileInfo = %+v/%v, want the file cursor at ten", file, ok)
	}
	if _, err := s.SettleBatch("batch.log", 60); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch settlement over the reserved span = %v, want ErrOverdraft", err)
	}
	if budget := s.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := s.SettleBatch("missing.log", 10); !errors.Is(err, impl.ErrFileMissing) {
		t.Fatalf("batch settlement of an unknown file = %v, want ErrFileMissing", err)
	}
	if _, err := s.SettleBatch("batch.log", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch settlement = %v, want ErrInvalidArgument", err)
	}
}
