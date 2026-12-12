package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-infra-session-lease-settle"
)

func leasePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxSessions:          64,
		MaxTicketsPerSession: 8,
		LeaseTTL:             120,
		MaxUnits:             4096,
		MaxCompare:           9,
	}
}

func admitLease(t *testing.T, w *impl.SessionLeaseWindow, sessionID string, at int64) impl.SessionView {
	t.Helper()
	view, err := w.Admit(sessionID, at)
	if err != nil {
		t.Fatalf("Admit(%q,%d) failed: %v", sessionID, at, err)
	}
	return view
}

func issueLeaseTicket(t *testing.T, w *impl.SessionLeaseWindow, sessionID, ticketID string, units, at int64) impl.TicketView {
	t.Helper()
	view, err := w.IssueTicket(sessionID, ticketID, units, at)
	if err != nil {
		t.Fatalf("IssueTicket(%q,%q,%d,%d) failed: %v", sessionID, ticketID, units, at, err)
	}
	return view
}

func settleLeaseTicket(t *testing.T, w *impl.SessionLeaseWindow, ticketID string, at int64) impl.SettleView {
	t.Helper()
	view, err := w.Settle(ticketID, at)
	if err != nil {
		t.Fatalf("Settle(%q,%d) failed: %v", ticketID, at, err)
	}
	return view
}

func TestApplyPolicyReplacesLeaseBounds(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	next := impl.LeasePolicy{
		MaxSessions:          96,
		MaxTicketsPerSession: 10,
		LeaseTTL:             240,
		MaxUnits:             8192,
		MaxCompare:           12,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy failed: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	cases := []impl.LeasePolicy{
		{MaxSessions: 0, MaxTicketsPerSession: 8, LeaseTTL: 120, MaxUnits: 4096, MaxCompare: 9},
		{MaxSessions: 64, MaxTicketsPerSession: 0, LeaseTTL: 120, MaxUnits: 4096, MaxCompare: 9},
		{MaxSessions: 64, MaxTicketsPerSession: 8, LeaseTTL: 0, MaxUnits: 4096, MaxCompare: 9},
		{MaxSessions: 64, MaxTicketsPerSession: 8, LeaseTTL: 120, MaxUnits: 0, MaxCompare: 9},
		{MaxSessions: 64, MaxTicketsPerSession: 8, LeaseTTL: 120, MaxUnits: 4096, MaxCompare: 0},
	}
	for i, cfg := range cases {
		if err := w.ApplyPolicy(cfg); !errors.Is(err, impl.ErrInvalidLeasePolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) error = %v, want ErrInvalidLeasePolicy", i, cfg, err)
		}
	}
}

func TestAdmitReportsFreshSession(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	view, err := w.Admit("session-a", 1000)
	if err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	if view.SessionID != "session-a" || view.State != impl.SessionActive ||
		view.Generation != 1 || view.ExpiresAt != 1120 ||
		view.Remaining != 4096 || view.Tickets != 0 || view.Renewals != 0 {
		t.Fatalf("session = %+v, want an active fresh lease expiring at 1120", view)
	}
	stored, ok := w.Session("session-a")
	if !ok || stored.State != impl.SessionActive {
		t.Fatalf("stored session = %+v/%v, want the active lease", stored, ok)
	}
	if stats := w.Stats(); stats.Sessions != 1 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want one active session", stats)
	}
}

func TestAdmitRejectsDuplicateSession(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-b", 1000)
	if _, err := w.Admit("session-b", 1001); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate Admit error = %v, want ErrSessionExists", err)
	}
	if count := len(w.Sessions()); count != 1 {
		t.Fatalf("len(Sessions()) = %d, want 1 after the rejected admission", count)
	}
	if stats := w.Stats(); stats.Rejects != 1 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestRenewExtendsLeaseExpiry(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-c", 1000)
	view, err := w.Renew("session-c", 1050)
	if err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if view.ExpiresAt != 1170 || view.Renewals != 1 || view.State != impl.SessionActive {
		t.Fatalf("renewed session = %+v, want expiry 1170 with one renewal", view)
	}
	if stats := w.Stats(); stats.Renewals != 1 {
		t.Fatalf("stats = %+v, want one renewal", stats)
	}
}

func TestRenewRejectsFrozenSession(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-d", 1000)
	if _, err := w.FreezeState("session-d"); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if _, err := w.Renew("session-d", 1010); !errors.Is(err, impl.ErrSessionFrozen) {
		t.Fatalf("renew of a frozen session error = %v, want ErrSessionFrozen", err)
	}
	stored, ok := w.Session("session-d")
	if !ok || stored.State != impl.SessionFrozen || stored.ExpiresAt != 1120 {
		t.Fatalf("session = %+v/%v, want the frozen lease unchanged", stored, ok)
	}
	if stats := w.Stats(); stats.Renewals != 0 {
		t.Fatalf("stats = %+v, want no renewal", stats)
	}
}

func TestSettleReleasesTicketBudget(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-e", 1000)
	issueLeaseTicket(t, w, "session-e", "ticket-e", 64, 1010)
	settled := settleLeaseTicket(t, w, "ticket-e", 1020)
	if !settled.Released || settled.Units != 64 || settled.Remaining != 4032 || settled.Generation != 1 {
		t.Fatalf("settlement = %+v, want 64 units released at generation 1", settled)
	}
	stored, ok := w.Ticket("ticket-e")
	if !ok || stored.State != impl.TicketSettled || stored.SettledAt != 1020 {
		t.Fatalf("ticket = %+v/%v, want the settled ticket", stored, ok)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 4096 {
		t.Fatalf("budget = %+v, want the full capacity restored", budget)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.SettledUnits != 64 {
		t.Fatalf("stats = %+v, want one settlement of 64 units", stats)
	}
}

func TestSettleRejectsSameTicketTwice(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-f", 1000)
	issueLeaseTicket(t, w, "session-f", "ticket-f", 32, 1010)
	settleLeaseTicket(t, w, "ticket-f", 1020)
	if _, err := w.Settle("ticket-f", 1030); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle error = %v, want ErrTicketSettled", err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.SettledUnits != 32 {
		t.Fatalf("stats = %+v, want the settlement counted once", stats)
	}
}

func TestExpireReclaimsIdleLeases(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-g", 1000)
	admitLease(t, w, "session-h", 1000)
	expired, err := w.Expire(1121)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if len(expired) != 2 || expired[0] != "session-g" || expired[1] != "session-h" {
		t.Fatalf("Expire() = %v, want both idle session identifiers", expired)
	}
	if stats := w.Stats(); stats.Expired != 2 || stats.Active != 0 {
		t.Fatalf("stats = %+v, want both leases expired", stats)
	}
}

func TestFreezeThawKeepsGeneration(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-i", 1000)
	frozen, err := w.FreezeState("session-i")
	if err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if frozen.State != impl.SessionFrozen || frozen.Generation != 1 || frozen.Remaining != 4096 {
		t.Fatalf("frozen session = %+v, want generation and units preserved", frozen)
	}
	thawed, err := w.ThawState("session-i")
	if err != nil {
		t.Fatalf("ThawState failed: %v", err)
	}
	if thawed.State != impl.SessionActive || thawed.Generation != 1 || thawed.ExpiresAt != 1120 {
		t.Fatalf("thawed session = %+v, want the same generation and expiry", thawed)
	}
	if stats := w.Stats(); stats.Frozen != 0 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want one active session after thaw", stats)
	}
}
