package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-security-cert-lease-rotation"
)

func testLeasePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxLeases:          8,
		MaxActiveWindows:   4,
		MaxOverlap:         20,
		MaxComparePerAdmit: 8,
		TicketBudget:       6,
	}
}

func issueTestLease(t *testing.T, w *impl.CertLeaseWindow, subject, fingerprint string, ttl int) impl.LeaseView {
	t.Helper()
	view, err := w.IssueLease(subject, fingerprint, ttl)
	if err != nil {
		t.Fatalf("IssueLease(%q, %q, %d) failed: %v", subject, fingerprint, ttl, err)
	}
	return view
}

func admitTestTicket(t *testing.T, w *impl.CertLeaseWindow, leaseID, fingerprint string) impl.TicketView {
	t.Helper()
	view, err := w.Admit(leaseID, fingerprint)
	if err != nil {
		t.Fatalf("Admit(%q, %q) failed: %v", leaseID, fingerprint, err)
	}
	return view
}

func rotateTestLease(t *testing.T, w *impl.CertLeaseWindow, leaseID, fingerprint string, overlap int) impl.WindowView {
	t.Helper()
	view, err := w.Rotate(leaseID, fingerprint, overlap)
	if err != nil {
		t.Fatalf("Rotate(%q, %q, %d) failed: %v", leaseID, fingerprint, overlap, err)
	}
	return view
}

func TestApplyPolicyReplacesLeaseBounds(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	if got := w.Policy(); got != testLeasePolicy() {
		t.Fatalf("Policy() = %+v, want the constructor bounds", got)
	}
	next := impl.LeasePolicy{
		MaxLeases:          12,
		MaxActiveWindows:   6,
		MaxOverlap:         40,
		MaxComparePerAdmit: 10,
		TicketBudget:       12,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy failed: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	cases := []impl.LeasePolicy{
		{MaxLeases: 0, MaxActiveWindows: 4, MaxOverlap: 20, MaxComparePerAdmit: 8, TicketBudget: 6},
		{MaxLeases: 8, MaxActiveWindows: 0, MaxOverlap: 20, MaxComparePerAdmit: 8, TicketBudget: 6},
		{MaxLeases: 8, MaxActiveWindows: 4, MaxOverlap: 0, MaxComparePerAdmit: 8, TicketBudget: 6},
		{MaxLeases: 8, MaxActiveWindows: 4, MaxOverlap: 20, MaxComparePerAdmit: 0, TicketBudget: 6},
		{MaxLeases: 8, MaxActiveWindows: 4, MaxOverlap: 20, MaxComparePerAdmit: 8, TicketBudget: 0},
	}
	for n, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyPolicy(%+v) error = %v, want ErrInvalidArgument", n, policy, err)
		}
	}
	if got := w.Policy(); got != testLeasePolicy() {
		t.Fatalf("Policy() = %+v, want the original bounds", got)
	}
}

func TestIssueLeaseStartsAtGenerationOne(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	if lease.LeaseID == "" || lease.Subject != "svc-a" || lease.Generation != 1 {
		t.Fatalf("lease = %+v, want an identified lease at generation one", lease)
	}
	if lease.Primary != "cert-alpha" || lease.Candidate != "" || lease.State != impl.LeaseActive || lease.ExpiresAt != 50 {
		t.Fatalf("lease = %+v, want the active primary certificate with no candidate", lease)
	}
	if stored, ok := w.LeaseOf(lease.LeaseID); !ok || stored.Primary != "cert-alpha" {
		t.Fatalf("LeaseOf = %+v/%v, want the issued lease", stored, ok)
	}
	if all := w.Leases(); len(all) != 1 || all[0].LeaseID != lease.LeaseID {
		t.Fatalf("Leases = %+v, want the issued lease", all)
	}
	if count := w.LeaseCount(); count != 1 {
		t.Fatalf("LeaseCount = %d, want 1", count)
	}
}

func TestAdmitIssuesTicketForPrimaryFingerprint(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	ticket := admitTestTicket(t, w, lease.LeaseID, "cert-alpha")
	if ticket.TicketID == "" || ticket.LeaseID != lease.LeaseID || ticket.Fingerprint != "cert-alpha" {
		t.Fatalf("ticket = %+v, want a ticket bound to the lease and fingerprint", ticket)
	}
	if ticket.Generation != 1 || ticket.State != impl.TicketIssued {
		t.Fatalf("ticket = %+v, want generation one in the issued state", ticket)
	}
	if stored, ok := w.TicketOf(ticket.TicketID); !ok || stored.State != impl.TicketIssued {
		t.Fatalf("TicketOf = %+v/%v, want the issued ticket", stored, ok)
	}
	if list := w.TicketsOf(lease.LeaseID); len(list) != 1 || list[0].TicketID != ticket.TicketID {
		t.Fatalf("TicketsOf = %+v, want the issued ticket", list)
	}
}

func TestRotateActivatesWindowForCandidate(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	window := rotateTestLease(t, w, lease.LeaseID, "cert-beta", 10)
	if window.WindowID == "" || window.LeaseID != lease.LeaseID || window.Candidate != "cert-beta" {
		t.Fatalf("window = %+v, want a candidate window for the lease", window)
	}
	if window.FromGeneration != 1 || window.ToGeneration != 2 {
		t.Fatalf("window = %+v, want generation one to generation two", window)
	}
	if window.State != impl.WindowActive || window.Remaining != 10 {
		t.Fatalf("window = %+v, want an active window with overlap 10", window)
	}
	if stored, ok := w.WindowOf(window.WindowID); !ok || stored.State != impl.WindowActive {
		t.Fatalf("WindowOf = %+v/%v, want the active window", stored, ok)
	}
	if list := w.WindowsOf(lease.LeaseID); len(list) != 1 || list[0].WindowID != window.WindowID {
		t.Fatalf("WindowsOf = %+v, want the active window", list)
	}
	if count := w.WindowCount(); count != 1 {
		t.Fatalf("WindowCount = %d, want 1", count)
	}
}

func TestSettlePromotesCandidateAndAdvancesOneGeneration(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	window := rotateTestLease(t, w, lease.LeaseID, "cert-beta", 10)
	settled, err := w.Settle(window.WindowID)
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if settled.Generation != 2 || settled.Primary != "cert-beta" || settled.Candidate != "" {
		t.Fatalf("lease = %+v, want generation two with the candidate promoted", settled)
	}
	if settled.State != impl.LeaseActive {
		t.Fatalf("lease = %+v, want the active state after settlement", settled)
	}
	if stored, ok := w.WindowOf(window.WindowID); !ok || stored.State != impl.WindowSettled {
		t.Fatalf("WindowOf = %+v/%v, want the settled window", stored, ok)
	}
}

func TestSettleWithdrawsOldFingerprint(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	window := rotateTestLease(t, w, lease.LeaseID, "cert-beta", 10)
	if _, err := w.Settle(window.WindowID); err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if _, err := w.Admit(lease.LeaseID, "cert-alpha"); !errors.Is(err, impl.ErrFingerprintWithdrawn) {
		t.Fatalf("old fingerprint admit error = %v, want ErrFingerprintWithdrawn", err)
	}
	ticket := admitTestTicket(t, w, lease.LeaseID, "cert-beta")
	if ticket.Generation != 2 {
		t.Fatalf("ticket = %+v, want the new generation", ticket)
	}
}

func TestRotateRejectsSecondActiveWindow(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	rotateTestLease(t, w, lease.LeaseID, "cert-beta", 10)
	if _, err := w.Rotate(lease.LeaseID, "cert-gamma", 5); !errors.Is(err, impl.ErrWindowExists) {
		t.Fatalf("second rotate error = %v, want ErrWindowExists", err)
	}
	if count := w.WindowCount(); count != 1 {
		t.Fatalf("WindowCount = %d, want 1", count)
	}
}

func TestExpireWindowDropsCandidate(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	window := rotateTestLease(t, w, lease.LeaseID, "cert-beta", 10)
	expired, err := w.Expire(window.WindowID)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if expired.State != impl.WindowExpired {
		t.Fatalf("window = %+v, want the expired window", expired)
	}
	stored, ok := w.LeaseOf(lease.LeaseID)
	if !ok || stored.Generation != 1 || stored.Primary != "cert-alpha" || stored.Candidate != "" {
		t.Fatalf("lease = %+v/%v, want the unchanged primary at generation one", stored, ok)
	}
	if _, err := w.Admit(lease.LeaseID, "cert-beta"); !errors.Is(err, impl.ErrFingerprintMismatch) {
		t.Fatalf("expired candidate admit error = %v, want ErrFingerprintMismatch", err)
	}
}

func TestExpireLeaseVoidsTicketAndWindow(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	ticket := admitTestTicket(t, w, lease.LeaseID, "cert-alpha")
	window := rotateTestLease(t, w, lease.LeaseID, "cert-beta", 10)
	expired, err := w.ExpireLease(lease.LeaseID)
	if err != nil {
		t.Fatalf("ExpireLease failed: %v", err)
	}
	if expired.State != impl.LeaseExpired {
		t.Fatalf("lease = %+v, want the expired lease", expired)
	}
	if _, err := w.Redeem(ticket.TicketID); !errors.Is(err, impl.ErrTicketVoid) {
		t.Fatalf("ticket redeem after lease expiry error = %v, want ErrTicketVoid", err)
	}
	if stored, ok := w.WindowOf(window.WindowID); !ok || stored.State != impl.WindowExpired {
		t.Fatalf("WindowOf = %+v/%v, want the window expired with the lease", stored, ok)
	}
	if _, err := w.Admit(lease.LeaseID, "cert-alpha"); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("admit after lease expiry error = %v, want ErrLeaseExpired", err)
	}
}

func TestRevokeLeaseBlocksAdmissionAndRedemption(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	ticket := admitTestTicket(t, w, lease.LeaseID, "cert-alpha")
	revoked, err := w.Revoke(lease.LeaseID)
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if revoked.State != impl.LeaseRevoked {
		t.Fatalf("lease = %+v, want the revoked lease", revoked)
	}
	if _, err := w.Redeem(ticket.TicketID); !errors.Is(err, impl.ErrTicketVoid) {
		t.Fatalf("ticket redeem after revocation error = %v, want ErrTicketVoid", err)
	}
	if _, err := w.Admit(lease.LeaseID, "cert-alpha"); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("admit after revocation error = %v, want ErrLeaseRevoked", err)
	}
}

func TestRedeemSettlesTicketOnce(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	ticket := admitTestTicket(t, w, lease.LeaseID, "cert-alpha")
	settlement, err := w.Redeem(ticket.TicketID)
	if err != nil {
		t.Fatalf("Redeem failed: %v", err)
	}
	if !settlement.Admitted || settlement.TicketID != ticket.TicketID || settlement.Generation != 1 {
		t.Fatalf("settlement = %+v, want an admitted generation one ticket", settlement)
	}
	if settlement.RemainingBudget != 5 {
		t.Fatalf("settlement = %+v, want the budget reduced from six to five", settlement)
	}
	if stored, ok := w.TicketOf(ticket.TicketID); !ok || stored.State != impl.TicketRedeemed {
		t.Fatalf("TicketOf = %+v/%v, want the redeemed ticket", stored, ok)
	}
	if budget, ok := w.BudgetOf(lease.LeaseID); !ok || budget.Remaining != 5 {
		t.Fatalf("BudgetOf = %+v/%v, want five units left", budget, ok)
	}
}

func TestRedeemRejectsSecondSettlement(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	ticket := admitTestTicket(t, w, lease.LeaseID, "cert-alpha")
	if _, err := w.Redeem(ticket.TicketID); err != nil {
		t.Fatalf("first Redeem failed: %v", err)
	}
	if _, err := w.Redeem(ticket.TicketID); !errors.Is(err, impl.ErrTicketRedeemed) {
		t.Fatalf("second redeem error = %v, want ErrTicketRedeemed", err)
	}
	if budget, ok := w.BudgetOf(lease.LeaseID); !ok || budget.Remaining != 5 {
		t.Fatalf("BudgetOf = %+v/%v, want one charge only", budget, ok)
	}
}

func TestFreezeStateThawStateRoundTrip(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	ticket := admitTestTicket(t, w, lease.LeaseID, "cert-alpha")
	window := rotateTestLease(t, w, lease.LeaseID, "cert-beta", 10)
	data, err := w.FreezeState()
	if err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	restored := impl.NewCertLeaseWindow(testLeasePolicy())
	if err := restored.ThawState(data); err != nil {
		t.Fatalf("ThawState failed: %v", err)
	}
	stored, ok := restored.LeaseOf(lease.LeaseID)
	if !ok || stored.Generation != 1 || stored.Primary != "cert-alpha" || stored.Candidate != "cert-beta" {
		t.Fatalf("restored lease = %+v/%v, want the rotating generation one lease", stored, ok)
	}
	if storedWindow, ok := restored.WindowOf(window.WindowID); !ok || storedWindow.State != impl.WindowActive || storedWindow.Remaining != 10 {
		t.Fatalf("restored window = %+v/%v, want the active window", storedWindow, ok)
	}
	if storedTicket, ok := restored.TicketOf(ticket.TicketID); !ok || storedTicket.State != impl.TicketIssued {
		t.Fatalf("restored ticket = %+v/%v, want the issued ticket", storedTicket, ok)
	}
	if budget, ok := restored.BudgetOf(lease.LeaseID); !ok || budget.Remaining != 6 {
		t.Fatalf("restored budget = %+v/%v, want six units", budget, ok)
	}
	if _, err := restored.Settle(window.WindowID); err != nil {
		t.Fatalf("Settle after ThawState failed: %v", err)
	}
	after, ok := restored.LeaseOf(lease.LeaseID)
	if !ok || after.Generation != 2 || after.Primary != "cert-beta" {
		t.Fatalf("lease after restored settlement = %+v/%v, want generation two", after, ok)
	}
}

func TestThawStateRejectsMalformedState(t *testing.T) {
	w := impl.NewCertLeaseWindow(testLeasePolicy())
	lease := issueTestLease(t, w, "svc-a", "cert-alpha", 50)
	data, err := w.FreezeState()
	if err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if err := w.ThawState(nil); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("nil snapshot error = %v, want ErrBadState", err)
	}
	if err := w.ThawState(data[:len(data)/2]); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("truncated snapshot error = %v, want ErrBadState", err)
	}
	if err := w.ThawState([]byte("{not-a-window")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("garbage snapshot error = %v, want ErrBadState", err)
	}
	if count := w.LeaseCount(); count != 1 {
		t.Fatalf("LeaseCount after rejected snapshots = %d, want 1", count)
	}
	if stored, ok := w.LeaseOf(lease.LeaseID); !ok || stored.Primary != "cert-alpha" {
		t.Fatalf("lease after rejected snapshots = %+v/%v, want the untouched lease", stored, ok)
	}
}

func TestConcurrentDistinctLeasesRotateAndSettle(t *testing.T) {
	policy := testLeasePolicy()
	policy.MaxLeases = 16
	policy.MaxActiveWindows = 8
	w := impl.NewCertLeaseWindow(policy)
	const workers = 8
	leaseIDs := make([]string, workers)
	windowIDs := make([]string, workers)
	for n := 0; n < workers; n++ {
		subject := fmt.Sprintf("svc-%02d", n)
		lease := issueTestLease(t, w, subject, "cert-old-"+subject, 50)
		leaseIDs[n] = lease.LeaseID
		windowIDs[n] = rotateTestLease(t, w, lease.LeaseID, "cert-new-"+subject, 10).WindowID
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for n := 0; n < workers; n++ {
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Settle(windowIDs[n])
		}(n)
	}
	wg.Wait()
	for n, err := range errs {
		if err != nil {
			t.Fatalf("settle %d failed: %v", n, err)
		}
	}
	for n := 0; n < workers; n++ {
		subject := fmt.Sprintf("svc-%02d", n)
		view, ok := w.LeaseOf(leaseIDs[n])
		if !ok || view.Generation != 2 || view.Primary != "cert-new-"+subject {
			t.Fatalf("lease %d = %+v/%v, want generation two", n, view, ok)
		}
	}
}

func TestWideScaleAdmissionStaysBounded(t *testing.T) {
	policy := testLeasePolicy()
	policy.MaxLeases = 5000
	w := impl.NewCertLeaseWindow(policy)
	const leases = 5000
	for n := 0; n < leases; n++ {
		subject := fmt.Sprintf("svc-%04d", n)
		lease := issueTestLease(t, w, subject, "cert-"+subject, 50)
		admitTestTicket(t, w, lease.LeaseID, "cert-"+subject)
	}
	if count := w.LeaseCount(); count != leases {
		t.Fatalf("LeaseCount = %d, want %d", count, leases)
	}
	if count := w.WindowCount(); count != 0 {
		t.Fatalf("WindowCount = %d, want no active window", count)
	}
}
