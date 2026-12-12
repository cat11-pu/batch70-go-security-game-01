package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-infra-health-probe-window"
)

func probePolicy() impl.ProbePolicy {
	return impl.ProbePolicy{
		MaxTargets:   8,
		MaxTickets:   16,
		MaxPerTarget: 1,
		ProbeBudget:  1000,
		MaxStreak:    4,
		MaxHold:      600,
		MaxCompares:  64,
	}
}

func openJudgementTicket(t *testing.T, w *impl.HealthProbeWindow, targetID string, required, deadline int) impl.TicketView {
	t.Helper()
	view, err := w.Admit(targetID, required, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", targetID, required, deadline, err)
	}
	return view
}

// Admission scenarios: a judgement window is opened against the shared probe
// budget, repeated targets are rejected, and grouped admission respects the
// per-target ceiling.
func TestApplyPolicyReplacesProbeBounds(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	next := impl.ProbePolicy{
		MaxTargets:   12,
		MaxTickets:   24,
		MaxPerTarget: 2,
		ProbeBudget:  1500,
		MaxStreak:    6,
		MaxHold:      900,
		MaxCompares:  96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	cases := []impl.ProbePolicy{
		{MaxTargets: 0, MaxTickets: 16, MaxPerTarget: 1, ProbeBudget: 1000, MaxStreak: 4, MaxHold: 600, MaxCompares: 64},
		{MaxTargets: 8, MaxTickets: 0, MaxPerTarget: 1, ProbeBudget: 1000, MaxStreak: 4, MaxHold: 600, MaxCompares: 64},
		{MaxTargets: 8, MaxTickets: 16, MaxPerTarget: 0, ProbeBudget: 1000, MaxStreak: 4, MaxHold: 600, MaxCompares: 64},
		{MaxTargets: 8, MaxTickets: 16, MaxPerTarget: 1, ProbeBudget: 0, MaxStreak: 4, MaxHold: 600, MaxCompares: 64},
		{MaxTargets: 8, MaxTickets: 16, MaxPerTarget: 1, ProbeBudget: 1000, MaxStreak: 0, MaxHold: 600, MaxCompares: 64},
		{MaxTargets: 8, MaxTickets: 16, MaxPerTarget: 1, ProbeBudget: 1000, MaxStreak: 4, MaxHold: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != probePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitStartsJudgementWindowAndReservesProbes(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	ticket := openJudgementTicket(t, w, "edge-01", 3, 90)
	if ticket.TicketID == "" || ticket.TargetID != "edge-01" || ticket.Required != 3 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want an open judgement ticket at generation one", ticket)
	}
	if ticket.Observed != 0 || ticket.Failed != 0 || ticket.Deadline != 90 || ticket.Healthy {
		t.Fatalf("Admit = %+v, want a fresh window with the requested deadline", ticket)
	}
	target, ok := w.TargetInfo("edge-01")
	if !ok || target.Tickets != 1 || target.Streak != 0 || target.Healthy || target.Generation != 1 {
		t.Fatalf("TargetInfo = %+v/%v, want one open window and no verdict yet", target, ok)
	}
	budget := w.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched probe budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Targets != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted window", stats)
	}
}

func TestAdmitRejectsDuplicateTargetAndBadRanges(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	openJudgementTicket(t, w, "edge-02", 3, 60)
	if _, err := w.Admit("edge-02", 3, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second window on the same target = %v, want ErrTicketCap", err)
	}
	if _, err := w.Admit("edge-03", 5, 60); !errors.Is(err, impl.ErrStreakRange) {
		t.Fatalf("window over the policy range = %v, want ErrStreakRange", err)
	}
	if _, err := w.Admit("edge-03", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero window = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("edge-03", 3, 0); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("deadline at point zero = %v, want ErrHoldRange", err)
	}
	if _, err := w.Admit("", 3, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty target identifier = %v, want ErrInvalidArgument", err)
	}
	if target, ok := w.TargetInfo("ghost"); ok || target.Tickets != 0 {
		t.Fatalf("TargetInfo after rejected admissions = %+v/%v, want no target", target, ok)
	}
	if stats := w.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerTargetCeiling(t *testing.T) {
	policy := probePolicy()
	policy.MaxTargets = 4
	policy.MaxTickets = 8
	policy.MaxPerTarget = 3
	w := impl.NewHealthProbeWindow(policy)
	group, err := w.AdmitBatch("edge", 3, 3, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.TargetID != "edge" || ticket.Required != 3 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want an open edge window", i, ticket)
		}
	}
	if _, err := w.AdmitBatch("edge", 1, 3, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-target ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitBatch("edge", 0, 3, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if target, ok := w.TargetInfo("edge"); !ok || target.Tickets != 3 {
		t.Fatalf("TargetInfo = %+v/%v, want three open windows", target, ok)
	}
}

// Settlement scenarios: partial judgement accumulates the streak, a full
// window promotes the target, and a failure clears the streak.
func TestSettleAdvancesConsecutiveStreak(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	ticket := openJudgementTicket(t, w, "edge-04", 4, 90)
	view, err := w.Settle(ticket.TicketID, 2, 0)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.Passed != 2 || view.Failed != 0 || view.Remaining != 2 || view.Streak != 2 || view.Ticket.Settled {
		t.Fatalf("Settle = %+v, want two passed probes and two left", view)
	}
	if view.Compared < 0 || view.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", view.Compared)
	}
	if budget := w.Budget(); budget.Used != 2 || budget.Remaining != 998 {
		t.Fatalf("Budget = %+v, want two probes used", budget)
	}
	if streak := w.Streak("edge-04"); streak != 2 {
		t.Fatalf("Streak = %d, want 2", streak)
	}
	if stats := w.Stats(); stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want non-zero comparisons", stats)
	}
}

func TestSettlePromotesTargetAfterFullWindow(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	ticket := openJudgementTicket(t, w, "edge-05", 4, 90)
	view, err := w.Settle(ticket.TicketID, 4, 0)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.Remaining != 0 || !view.Ticket.Settled || !view.Ticket.Healthy || view.Streak != 4 {
		t.Fatalf("Settle = %+v, want a settled healthy window with a streak of four", view)
	}
	target, ok := w.TargetInfo("edge-05")
	if !ok || !target.Healthy || target.Streak != 4 || target.Settled != 1 {
		t.Fatalf("TargetInfo = %+v/%v, want a healthy target with one settled window", target, ok)
	}
	if budget := w.Budget(); budget.Used != 4 || budget.Remaining != 996 {
		t.Fatalf("Budget = %+v, want four probes used", budget)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Promoted != 1 {
		t.Fatalf("Stats = %+v, want one settled window and one promotion", stats)
	}
}

func TestSettleFailureResetsStreakAndClosesWindow(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	ticket := openJudgementTicket(t, w, "edge-06", 3, 90)
	view, err := w.Settle(ticket.TicketID, 1, 1)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.Failed != 1 || view.Streak != 0 || !view.Ticket.Settled || view.Ticket.Healthy {
		t.Fatalf("Settle = %+v, want an unhealthy settled window with a cleared streak", view)
	}
	target, ok := w.TargetInfo("edge-06")
	if !ok || target.Healthy || target.Streak != 0 || target.Settled != 1 {
		t.Fatalf("TargetInfo = %+v/%v, want an unhealthy target with a cleared streak", target, ok)
	}
	if streak := w.Streak("edge-06"); streak != 0 {
		t.Fatalf("Streak = %d, want 0 after a failed probe", streak)
	}
	if budget := w.Budget(); budget.Used != 2 {
		t.Fatalf("Budget = %+v, want the two judged probes charged", budget)
	}
	if stats := w.Stats(); stats.Promoted != 0 {
		t.Fatalf("Stats = %+v, want no promotion after a failure", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	ticket := openJudgementTicket(t, w, "edge-07", 3, 60)
	if _, err := w.Settle(ticket.TicketID, 4, 0); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the judgement window = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost#1", 1, 0); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 0, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle(ticket.TicketID, 3, 0); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 1, 0); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 3 || budget.Remaining != 997 {
		t.Fatalf("Budget = %+v, want three probes used after rejected retries", budget)
	}
}

// Expiry scenarios: a deadline returns unjudged probes, a rotation drops the
// previous generation, and a frozen window keeps the current verdict.
func TestExpireReleasesUnjudgedProbesAtDeadline(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	short := openJudgementTicket(t, w, "short", 20, 40)
	long := openJudgementTicket(t, w, "long", 30, 90)
	if _, err := w.Settle(short.TicketID, 5, 0); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view := w.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Targets != 1 || view.Released != 15 {
		t.Fatalf("Expire = %+v, want one ticket and fifteen unjudged probes released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 5 || budget.Remaining != 995 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the five judged probes and one open window", budget)
	}
	if targets := w.ListTargets(); len(targets) != 1 || targets[0].TargetID != "long" {
		t.Fatalf("ListTargets = %+v, want the target with an open window", targets)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	ticket := openJudgementTicket(t, w, "edge-08", 3, 120)
	view := w.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(ticket.TicketID, 1, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := openJudgementTicket(t, w, "edge-08", 3, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}
