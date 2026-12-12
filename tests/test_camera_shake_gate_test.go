package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-camera-shake-gate"
)

func gatePolicy() impl.ShakePolicy {
	return impl.ShakePolicy{
		MaxSources:     8,
		MaxTickets:     16,
		MaxPerSource:   1,
		StrengthBudget: 1000,
		MaxPriority:    10,
		MaxDeadline:    600,
		MaxCompares:    256,
	}
}

func admitShake(t *testing.T, g *impl.CameraShakeGate, sourceID string, priority, strength, deadline int) impl.TicketView {
	t.Helper()
	view, err := g.Admit(sourceID, priority, strength, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", sourceID, priority, strength, deadline, err)
	}
	return view
}

// Admission scenarios: a ticket is issued against the shared budget, repeated
// sources are rejected, and grouped admission respects the per-source ceiling.
func TestAdmitIssuesTicketAgainstSharedBudget(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	ticket := admitShake(t, g, "blast-a", 6, 120, 90)
	if ticket.TicketID == "" || ticket.SourceID != "blast-a" || ticket.Strength != 120 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live ticket at generation one", ticket)
	}
	if ticket.Consumed != 0 || ticket.Deadline != 90 {
		t.Fatalf("Admit = %+v, want a fresh ticket with the requested deadline", ticket)
	}
	source, ok := g.SourceInfo("blast-a")
	if !ok || source.Tickets != 1 || source.Priority != 6 || source.Generation != 1 {
		t.Fatalf("SourceInfo = %+v/%v, want one live ticket at generation one", source, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched strength budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Sources != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateSourceAndPriorityRange(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	admitShake(t, g, "rumble", 3, 80, 60)
	if _, err := g.Admit("rumble", 3, 40, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same source = %v, want ErrTicketCap", err)
	}
	if _, err := g.Admit("blast", 99, 40, 60); !errors.Is(err, impl.ErrPriorityRange) {
		t.Fatalf("priority over the policy range = %v, want ErrPriorityRange", err)
	}
	if _, err := g.Admit("blast", 4, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero strength = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("blast", 4, 40, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty source identifier = %v, want ErrInvalidArgument", err)
	}
	if source, ok := g.SourceInfo("blast"); ok || source.Tickets != 0 {
		t.Fatalf("SourceInfo after rejected admissions = %+v/%v, want no source", source, ok)
	}
	if stats := g.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitGroupHonoursPerSourceCeiling(t *testing.T) {
	policy := gatePolicy()
	policy.MaxSources = 4
	policy.MaxTickets = 8
	policy.MaxPerSource = 3
	g := impl.NewCameraShakeGate(policy)
	group, err := g.AdmitGroup("combo", 3, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitGroup returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.SourceID != "combo" || ticket.Strength != 50 || ticket.Settled {
			t.Fatalf("AdmitGroup ticket %d = %+v, want a live combo ticket", i, ticket)
		}
	}
	if _, err := g.AdmitGroup("combo", 1, 4, 50, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("group over the per-source ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitGroup("combo", 0, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if source, ok := g.SourceInfo("combo"); !ok || source.Tickets != 3 {
		t.Fatalf("SourceInfo = %+v/%v, want three live tickets", source, ok)
	}
}

// Settlement scenarios: partial settlement accumulates, a source settles as a
// unit, and replays or overdrafts leave the budget alone.
func TestSettleConsumesBudgetOncePerTicket(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	ticket := admitShake(t, g, "impact", 5, 100, 90)
	first, err := g.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 256 {
		t.Fatalf("Settle compared %d records, want 0..256", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := g.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleSourceAggregatesLiveTickets(t *testing.T) {
	policy := gatePolicy()
	policy.MaxPerSource = 3
	g := impl.NewCameraShakeGate(policy)
	if _, err := g.AdmitGroup("combo", 3, 4, 30, 120); err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	view, err := g.SettleSource("combo")
	if err != nil {
		t.Fatalf("SettleSource: %v", err)
	}
	if view.Consumed != 90 || view.Remaining != 0 {
		t.Fatalf("SettleSource = %+v, want ninety consumed and nothing left", view)
	}
	if budget := g.Budget(); budget.Used != 90 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want ninety used and no live tickets", budget)
	}
	if live := g.LiveTickets(); len(live) != 0 {
		t.Fatalf("LiveTickets = %+v, want none after a source settlement", live)
	}
	if _, err := g.SettleSource("combo"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second SettleSource = %v, want ErrTicketSettled", err)
	}
	if _, err := g.SettleSource("ghost"); !errors.Is(err, impl.ErrSourceMissing) {
		t.Fatalf("SettleSource on an unknown source = %v, want ErrSourceMissing", err)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	ticket := admitShake(t, g, "recoil", 2, 50, 60)
	if _, err := g.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket strength = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := g.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Expiry scenarios: deadlines release strength, a drain keeps the generation,
// and rotation invalidates the previous generation.
func TestExpireReleasesTicketsAtDeadline(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	short := admitShake(t, g, "short", 1, 30, 40)
	long := admitShake(t, g, "long", 1, 70, 90)
	view := g.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Sources != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one ticket and thirty strength released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released strength back", budget)
	}
	if sources := g.ListSources(); len(sources) != 1 || sources[0].SourceID != "long" {
		t.Fatalf("ListSources = %+v, want the source with a live ticket", sources)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestDrainEmptiesGateAndKeepsGeneration(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	admitShake(t, g, "blast", 3, 60, 300)
	admitShake(t, g, "rumble", 2, 90, 300)
	view, err := g.Drain(500)
	if err != nil {
		t.Fatalf("Drain: %v", err)
	}
	if view.Tickets != 2 || view.Released != 150 || view.Generation != 1 {
		t.Fatalf("Drain = %+v, want two tickets released at generation one", view)
	}
	if live := g.LiveTickets(); len(live) != 0 {
		t.Fatalf("LiveTickets = %+v, want none after a drain", live)
	}
	if sources := g.ListSources(); len(sources) != 0 {
		t.Fatalf("ListSources = %+v, want no sources after a drain", sources)
	}
	if g.Generation() != 1 {
		t.Fatalf("Generation() = %d, want the drain to keep generation one", g.Generation())
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean budget", budget)
	}
}

func TestRotateDropsOldGenerationTickets(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	ticket := admitShake(t, g, "quake", 4, 80, 120)
	view := g.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := admitShake(t, g, "quake", 4, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestRenewAndReleaseTicketWindow(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	ticket := admitShake(t, g, "engine", 3, 45, 60)
	renewed, err := g.RenewTicket(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("RenewTicket: %v", err)
	}
	if renewed.Deadline != 120 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("RenewTicket = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := g.RenewTicket(ticket.TicketID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.RenewTicket("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	released, err := g.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Strength != 45 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return all strength", budget)
	}
	if _, err := g.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
}
