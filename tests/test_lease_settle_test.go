package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-infra-session-lease-settle"
)

func TestRotateRejectsStaleGenerationTicket(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-r", 1000)
	issueLeaseTicket(t, w, "session-r", "ticket-r", 48, 1000)
	if err := w.Rotate(2); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if _, err := w.Settle("ticket-r", 1010); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a stale ticket error = %v, want ErrStaleGeneration", err)
	}
	if generation := w.Generation(); generation != 2 {
		t.Fatalf("Generation() = %d, want 2", generation)
	}
	if stats := w.Stats(); stats.Settled != 0 {
		t.Fatalf("stats = %+v, want no settlement", stats)
	}
}

func TestRotateRejectsBackwardGeneration(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-s", 1000)
	if err := w.Rotate(1); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("Rotate(1) error = %v, want ErrGenerationOrder", err)
	}
	if generation := w.Generation(); generation != 1 {
		t.Fatalf("Generation() = %d, want the original generation", generation)
	}
}

func TestSnapshotRestorePreservesTickets(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-t", 1000)
	issueLeaseTicket(t, w, "session-t", "ticket-t", 96, 1010)
	payload, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSessionLeaseWindow(leasePolicy())
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	ticket, ok := restored.Ticket("ticket-t")
	if !ok || ticket.State != impl.TicketIssued || ticket.Units != 96 || ticket.Generation != 1 {
		t.Fatalf("restored ticket = %+v/%v, want the issued ticket at generation 1", ticket, ok)
	}
	session, ok := restored.Session("session-t")
	if !ok || session.Remaining != 4000 || session.Generation != 1 {
		t.Fatalf("restored session = %+v/%v, want 96 units charged", session, ok)
	}
}

func TestRestoreRejectsCorruptPayload(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-u", 1000)
	if err := w.Restore([]byte("lease-snapshot-that-is-not-valid")); !errors.Is(err, impl.ErrCorruptSnapshot) {
		t.Fatalf("Restore of a corrupt payload error = %v, want ErrCorruptSnapshot", err)
	}
	if _, ok := w.Session("session-u"); !ok {
		t.Fatalf("the original session disappeared after a rejected restore")
	}
}

func TestConcurrentAdmitDifferentSessions(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	const workers = 4
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		sessionID := fmt.Sprintf("session-admit-%02d", i)
		wg.Add(1)
		go func(index int, sid string) {
			defer wg.Done()
			_, errs[index] = w.Admit(sid, 1000)
		}(i, sessionID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Admit(worker %d) failed: %v", i, err)
		}
	}
	if stats := w.Stats(); stats.Sessions != workers || stats.Active != workers {
		t.Fatalf("stats = %+v, want %d active sessions", stats, workers)
	}
	if sessions := w.Sessions(); len(sessions) != workers {
		t.Fatalf("len(Sessions()) = %d, want %d", len(sessions), workers)
	}
}

func TestConcurrentRenewDifferentSessions(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	const workers = 4
	for i := 0; i < workers; i++ {
		admitLease(t, w, fmt.Sprintf("session-renew-%02d", i), 1000)
	}
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		sessionID := fmt.Sprintf("session-renew-%02d", i)
		wg.Add(1)
		go func(index int, sid string) {
			defer wg.Done()
			_, errs[index] = w.Renew(sid, 1010)
		}(i, sessionID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Renew(worker %d) failed: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		sessionID := fmt.Sprintf("session-renew-%02d", i)
		view, ok := w.Session(sessionID)
		if !ok || view.Renewals != 1 || view.ExpiresAt != 1130 {
			t.Fatalf("session %q = %+v/%v, want one renewal to 1130", sessionID, view, ok)
		}
	}
	if stats := w.Stats(); stats.Renewals != workers {
		t.Fatalf("stats = %+v, want %d renewals", stats, workers)
	}
}

func TestDifferentSessionsSettleIndependently(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	admitLease(t, w, "session-v", 1000)
	admitLease(t, w, "session-w", 1000)
	issueLeaseTicket(t, w, "session-v", "ticket-v", 100, 1010)
	issueLeaseTicket(t, w, "session-w", "ticket-w", 50, 1010)
	settleLeaseTicket(t, w, "ticket-v", 1020)
	first, ok := w.Session("session-v")
	if !ok || first.Remaining != 3996 {
		t.Fatalf("first session = %+v/%v, want 100 units released", first, ok)
	}
	second, ok := w.Session("session-w")
	if !ok || second.Remaining != 4046 {
		t.Fatalf("second session = %+v/%v, want its 50 units still charged", second, ok)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 4046 {
		t.Fatalf("budget = %+v, want only the second ticket charged", budget)
	}
}

func TestWideScaleAdmitStaysWithinCompareBudget(t *testing.T) {
	w := impl.NewSessionLeaseWindow(leasePolicy())
	const sessions = 4000
	for i := 0; i < sessions; i++ {
		sessionID := fmt.Sprintf("session-%05d", i)
		if _, err := w.Admit(sessionID, 1000); err != nil {
			t.Fatalf("Admit(%q) failed at scale: %v", sessionID, err)
		}
	}
	stats := w.Stats()
	if stats.Sessions != sessions {
		t.Fatalf("stats.Sessions = %d, want %d", stats.Sessions, sessions)
	}
	if stats.Compared > leasePolicy().MaxCompare {
		t.Fatalf("stats.Compared = %d, want at most %d", stats.Compared, leasePolicy().MaxCompare)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != leasePolicy().MaxUnits {
		t.Fatalf("budget = %+v, want the untouched capacity", budget)
	}
}
