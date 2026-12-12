package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-security-replay-window-gate"
)

func gatePolicy() impl.GatePolicy {
	return impl.GatePolicy{
		MaxKeys:            64,
		WindowWidth:        32,
		MaxTickets:         8,
		TicketTTL:          120,
		MaxCompareSegments: 11,
	}
}

func issueGateTicket(t *testing.T, g *impl.ReplayWindowGate, key, ticketID string, position, at int64) impl.TicketView {
	t.Helper()
	view, err := g.IssueTicket(key, ticketID, position, at)
	if err != nil {
		t.Fatalf("IssueTicket(%q,%q,%d,%d) failed: %v", key, ticketID, position, at, err)
	}
	return view
}

func admitGateTicket(t *testing.T, g *impl.ReplayWindowGate, key, ticketID string, position, at int64) impl.AdmissionView {
	t.Helper()
	view, err := g.Admit(key, ticketID, position, at)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d) failed: %v", key, ticketID, position, at, err)
	}
	return view
}

func prepareGateTicket(t *testing.T, g *impl.ReplayWindowGate, key, ticketID string, position, at int64) impl.AdmissionView {
	t.Helper()
	issueGateTicket(t, g, key, ticketID, position, at)
	return admitGateTicket(t, g, key, ticketID, position, at+1)
}

func TestApplyPolicyReplacesGateBounds(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	next := impl.GatePolicy{
		MaxKeys:            96,
		WindowWidth:        48,
		MaxTickets:         12,
		TicketTTL:          240,
		MaxCompareSegments: 14,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy failed: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	cases := []impl.GatePolicy{
		{MaxKeys: 0, WindowWidth: 32, MaxTickets: 8, TicketTTL: 120, MaxCompareSegments: 11},
		{MaxKeys: 64, WindowWidth: 0, MaxTickets: 8, TicketTTL: 120, MaxCompareSegments: 11},
		{MaxKeys: 64, WindowWidth: 32, MaxTickets: 0, TicketTTL: 120, MaxCompareSegments: 11},
		{MaxKeys: 64, WindowWidth: 32, MaxTickets: 8, TicketTTL: 0, MaxCompareSegments: 11},
		{MaxKeys: 64, WindowWidth: 32, MaxTickets: 8, TicketTTL: 120, MaxCompareSegments: 0},
	}
	for i, cfg := range cases {
		if err := g.ApplyPolicy(cfg); !errors.Is(err, impl.ErrInvalidGatePolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) error = %v, want ErrInvalidGatePolicy", i, cfg, err)
		}
	}
}

func TestAdmitAcceptsFirstRequest(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	issueGateTicket(t, g, "key-a", "ticket-a", 10, 1000)
	view, err := g.Admit("key-a", "ticket-a", 10, 1001)
	if err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	if !view.Admitted || view.Reason != impl.ReasonGateAccepted ||
		view.Key != "key-a" || view.Position != 10 ||
		view.Generation != 1 || view.WindowStart != 10 || view.WindowEnd != 42 ||
		view.Compared != 1 {
		t.Fatalf("admission = %+v, want the first position accepted at generation 1", view)
	}
	keyView, ok := g.Key("key-a")
	if !ok || keyView.State != impl.KeyActive || keyView.Admitted != 1 ||
		keyView.Tickets != 1 || keyView.WindowStart != 10 {
		t.Fatalf("key = %+v/%v, want one admitted ticket in the active window", keyView, ok)
	}
	ticket, ok := g.Ticket("ticket-a")
	if !ok || ticket.State != impl.TicketAdmitted || ticket.Position != 10 || ticket.Generation != 1 {
		t.Fatalf("ticket = %+v/%v, want the admitted ticket at position 10", ticket, ok)
	}
	if budget := g.Budget(); budget.Capacity != 512 || budget.Used != 1 || budget.Remaining != 511 {
		t.Fatalf("budget = %+v, want one of 512 slots charged", budget)
	}
}

func TestAdmitRejectsReplayPosition(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-b", "ticket-b", 5, 1000)
	issueGateTicket(t, g, "key-b", "ticket-b2", 5, 1001)
	if _, err := g.Admit("key-b", "ticket-b2", 5, 1002); !errors.Is(err, impl.ErrReplayPosition) {
		t.Fatalf("replayed position error = %v, want ErrReplayPosition", err)
	}
	keyView, ok := g.Key("key-b")
	if !ok || keyView.Admitted != 1 || keyView.Replays != 1 {
		t.Fatalf("key = %+v/%v, want one admission and one replay rejection", keyView, ok)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Replays != 1 {
		t.Fatalf("stats = %+v, want one admission and one replay", stats)
	}
}

func TestAdmitRejectsBelowWindow(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-c", "ticket-c", 10, 1000)
	if _, err := g.Slide("key-c", 20); err != nil {
		t.Fatalf("Slide failed: %v", err)
	}
	issueGateTicket(t, g, "key-c", "ticket-c2", 15, 1001)
	if _, err := g.Admit("key-c", "ticket-c2", 15, 1002); !errors.Is(err, impl.ErrBelowWindow) {
		t.Fatalf("position below the window error = %v, want ErrBelowWindow", err)
	}
	if stats := g.Stats(); stats.BelowWindow != 1 || stats.Admitted != 1 {
		t.Fatalf("stats = %+v, want one below-window rejection", stats)
	}
}

func TestSlideAdvancesWindowStart(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-d", "ticket-d", 5, 1000)
	view, err := g.Slide("key-d", 20)
	if err != nil {
		t.Fatalf("Slide failed: %v", err)
	}
	if view.WindowStart != 20 || view.WindowEnd != 52 || view.Generation != 1 || view.State != impl.KeyActive {
		t.Fatalf("key = %+v, want the window moved to [20,52)", view)
	}
	window, ok := g.Window("key-d")
	if !ok || window.Start != 20 || window.End != 52 || window.Occupied != 0 {
		t.Fatalf("window = %+v/%v, want an empty [20,52) window", window, ok)
	}
}

func TestSlideRejectsBackwardPosition(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-e", "ticket-e", 5, 1000)
	if _, err := g.Slide("key-e", 0); !errors.Is(err, impl.ErrWindowOrder) {
		t.Fatalf("backward Slide error = %v, want ErrWindowOrder", err)
	}
	keyView, ok := g.Key("key-e")
	if !ok || keyView.WindowStart != 5 {
		t.Fatalf("key = %+v/%v, want the window start unchanged", keyView, ok)
	}
}

func TestIssueTicketRejectsFrozenKey(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-f", "ticket-f", 3, 1000)
	if _, err := g.FreezeState("key-f"); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if _, err := g.IssueTicket("key-f", "ticket-f2", 4, 1001); !errors.Is(err, impl.ErrKeyFrozen) {
		t.Fatalf("ticket issue on a frozen key error = %v, want ErrKeyFrozen", err)
	}
	if count, err := g.TicketCount("key-f"); err != nil || count != 1 {
		t.Fatalf("TicketCount() = %d/%v, want the single original ticket", count, err)
	}
}

func TestThawKeepsWindowStart(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-g", "ticket-g", 7, 1000)
	if _, err := g.FreezeState("key-g"); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	thawed, err := g.ThawState("key-g")
	if err != nil {
		t.Fatalf("ThawState failed: %v", err)
	}
	if thawed.State != impl.KeyActive || thawed.WindowStart != 7 || thawed.WindowEnd != 39 || thawed.Generation != 1 {
		t.Fatalf("key = %+v, want the frozen window [7,39) resumed", thawed)
	}
	if stats := g.Stats(); stats.Frozen != 0 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want one active key after thaw", stats)
	}
}

func TestRotateRejectsStaleTicket(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	issueGateTicket(t, g, "key-h", "ticket-h", 12, 1000)
	if err := g.Rotate(2); err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if _, err := g.Admit("key-h", "ticket-h", 12, 1001); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("admission of a stale ticket error = %v, want ErrStaleGeneration", err)
	}
	if generation := g.Generation(); generation != 2 {
		t.Fatalf("Generation() = %d, want 2", generation)
	}
	if stats := g.Stats(); stats.Admitted != 0 {
		t.Fatalf("stats = %+v, want no admission", stats)
	}
}

func TestSettleReleasesTicketBudget(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-i", "ticket-i", 4, 1000)
	settled, err := g.Settle("ticket-i", 1020)
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if !settled.Released || settled.Key != "key-i" || settled.Position != 4 || settled.Generation != 1 {
		t.Fatalf("settlement = %+v, want position 4 released at generation 1", settled)
	}
	ticket, ok := g.Ticket("ticket-i")
	if !ok || ticket.State != impl.TicketSettled || ticket.SettledAt != 1020 {
		t.Fatalf("ticket = %+v/%v, want the settled ticket", ticket, ok)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 512 {
		t.Fatalf("budget = %+v, want the full capacity restored", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 {
		t.Fatalf("stats = %+v, want one settlement", stats)
	}
}

func TestExpireDropsIdleKeys(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-j", "ticket-j", 6, 1000)
	expired, err := g.Expire(1121)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if len(expired) != 1 || expired[0] != "key-j" {
		t.Fatalf("Expire() = %v, want the idle key identifier", expired)
	}
	if stats := g.Stats(); stats.Expired != 1 || stats.Active != 0 {
		t.Fatalf("stats = %+v, want the idle key expired", stats)
	}
}

func TestSnapshotRestorePreservesWindow(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	prepareGateTicket(t, g, "key-k", "ticket-k", 9, 1000)
	payload, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewReplayWindowGate(gatePolicy())
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	keyView, ok := restored.Key("key-k")
	if !ok || keyView.State != impl.KeyActive || keyView.WindowStart != 9 || keyView.Admitted != 1 {
		t.Fatalf("restored key = %+v/%v, want the active window at 9", keyView, ok)
	}
	ticket, ok := restored.Ticket("ticket-k")
	if !ok || ticket.State != impl.TicketAdmitted || ticket.Position != 9 {
		t.Fatalf("restored ticket = %+v/%v, want the admitted ticket", ticket, ok)
	}
	if budget := restored.Budget(); budget.Used != 1 || budget.Remaining != 511 {
		t.Fatalf("restored budget = %+v, want one slot charged", budget)
	}
}

func TestRestoreRejectsCorruptPayload(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	if err := g.Restore([]byte("gate-snapshot-that-is-not-valid")); !errors.Is(err, impl.ErrCorruptGateSnapshot) {
		t.Fatalf("Restore of a corrupt payload error = %v, want ErrCorruptGateSnapshot", err)
	}
	if keys := g.Keys(); len(keys) != 0 {
		t.Fatalf("len(Keys()) = %d, want an untouched empty gate", len(keys))
	}
}

func TestConcurrentAdmitDifferentKeys(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	const workers = 4
	for i := 0; i < workers; i++ {
		key := fmt.Sprintf("key-race-%02d", i)
		ticketID := fmt.Sprintf("ticket-race-%02d", i)
		issueGateTicket(t, g, key, ticketID, int64(10+i), 1000)
	}
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		key := fmt.Sprintf("key-race-%02d", i)
		ticketID := fmt.Sprintf("ticket-race-%02d", i)
		position := int64(10 + i)
		wg.Add(1)
		go func(index int, k, ticket string, pos int64) {
			defer wg.Done()
			_, errs[index] = g.Admit(k, ticket, pos, 1001)
		}(i, key, ticketID, position)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Admit(worker %d) failed: %v", i, err)
		}
	}
	stats := g.Stats()
	if stats.Keys != workers || stats.Admitted != workers {
		t.Fatalf("stats = %+v, want %d admitted keys", stats, workers)
	}
	for i := 0; i < workers; i++ {
		key := fmt.Sprintf("key-race-%02d", i)
		keyView, ok := g.Key(key)
		if !ok || keyView.Admitted != 1 || keyView.Tickets != 1 {
			t.Fatalf("key %q = %+v/%v, want exactly one admitted ticket", key, keyView, ok)
		}
	}
}

func TestWideScaleAdmitWithinCompareBudget(t *testing.T) {
	g := impl.NewReplayWindowGate(gatePolicy())
	const keys = 6000
	for i := 0; i < keys; i++ {
		key := fmt.Sprintf("key-%05d", i)
		ticketID := fmt.Sprintf("ticket-%05d", i)
		if _, err := g.IssueTicket(key, ticketID, int64(i), 1000); err != nil {
			t.Fatalf("IssueTicket(%q) failed at scale: %v", key, err)
		}
		if _, err := g.Admit(key, ticketID, int64(i), 1001); err != nil {
			t.Fatalf("Admit(%q) failed at scale: %v", key, err)
		}
	}
	stats := g.Stats()
	if stats.Keys != keys || stats.Admitted != keys {
		t.Fatalf("stats = %+v, want %d admitted keys", stats, keys)
	}
	if stats.Compared > gatePolicy().MaxCompareSegments {
		t.Fatalf("stats.Compared = %d, want at most %d", stats.Compared, gatePolicy().MaxCompareSegments)
	}
}
