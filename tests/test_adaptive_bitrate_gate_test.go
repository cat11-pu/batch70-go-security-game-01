package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-adaptive-bitrate-gate"
)

func bitratePolicy() impl.BitratePolicy {
	return impl.BitratePolicy{
		MaxStreams:   8,
		MaxTickets:   16,
		MaxTier:      6,
		SwitchBudget: 100,
		DropHigh:     0.12,
		DropLow:      0.03,
		MaxHorizon:   3600,
		MaxCompares:  24,
	}
}

func admitLadder(t *testing.T, g *impl.BitrateGate, streamID string, targetTier, deadline int) impl.EvalTicket {
	t.Helper()
	ticket, err := g.Admit(streamID, targetTier, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", streamID, targetTier, deadline, err)
	}
	return ticket
}

// Policy scenarios: the gate adopts new bounds, rejects malformed ladders and
// starts empty at generation one.
func TestApplyPolicyAdoptsBitrateBounds(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	want := impl.BitratePolicy{
		MaxStreams:   12,
		MaxTickets:   24,
		MaxTier:      8,
		SwitchBudget: 150,
		DropHigh:     0.2,
		DropLow:      0.02,
		MaxHorizon:   4000,
		MaxCompares:  40,
	}
	if err := g.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != want {
		t.Fatalf("Policy = %+v, want %+v", got, want)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
	if list := g.ListStreams(); len(list) != 0 {
		t.Fatalf("ListStreams = %+v, want none", list)
	}
	if got := g.StreamCount(); got != 0 {
		t.Fatalf("StreamCount = %d, want 0", got)
	}
	if got := g.TicketCount(); got != 0 {
		t.Fatalf("TicketCount = %d, want 0", got)
	}
}

func TestApplyPolicyRejectsInvalidLadder(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	cases := []impl.BitratePolicy{
		{MaxStreams: 0, MaxTickets: 16, MaxTier: 6, SwitchBudget: 100, DropHigh: 0.12, DropLow: 0.03, MaxHorizon: 3600, MaxCompares: 24},
		{MaxStreams: 8, MaxTickets: 0, MaxTier: 6, SwitchBudget: 100, DropHigh: 0.12, DropLow: 0.03, MaxHorizon: 3600, MaxCompares: 24},
		{MaxStreams: 8, MaxTickets: 16, MaxTier: 0, SwitchBudget: 100, DropHigh: 0.12, DropLow: 0.03, MaxHorizon: 3600, MaxCompares: 24},
		{MaxStreams: 8, MaxTickets: 16, MaxTier: 6, SwitchBudget: 0, DropHigh: 0.12, DropLow: 0.03, MaxHorizon: 3600, MaxCompares: 24},
		{MaxStreams: 8, MaxTickets: 16, MaxTier: 6, SwitchBudget: 100, DropHigh: 0.03, DropLow: 0.12, MaxHorizon: 3600, MaxCompares: 24},
		{MaxStreams: 8, MaxTickets: 16, MaxTier: 6, SwitchBudget: 100, DropHigh: 0.12, DropLow: 0.03, MaxHorizon: 0, MaxCompares: 24},
		{MaxStreams: 8, MaxTickets: 16, MaxTier: 6, SwitchBudget: 100, DropHigh: 0.12, DropLow: 0.03, MaxHorizon: 3600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != bitratePolicy() {
		t.Fatalf("Policy = %+v, want the original ladder after every rejection", got)
	}
}

// Admission scenarios: one open ticket per stream key, grouped admission as a
// unit, and capacity ceilings that never leak a stream slot.
func TestAdmitOpensStreamAtRequestedTier(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	ticket := admitLadder(t, g, "lobby", 4, 300)
	want := impl.EvalTicket{
		TicketID:   "lobby#1",
		StreamID:   "lobby",
		TargetTier: 4,
		Deadline:   300,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := g.TicketInfo("lobby#1")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	view, ok := g.StreamInfo("lobby")
	if !ok || view.StreamID != "lobby" || view.Tier != 1 || view.Tickets != 1 || view.Settled != 0 || view.Generation != 1 {
		t.Fatalf("StreamInfo = %+v/%v, want one live ticket above the base tier", view, ok)
	}
	budget := g.SwitchBudget()
	if budget.Limit != 100 || budget.Used != 0 || budget.Remaining != 100 || budget.Streams != 1 || budget.Tickets != 1 {
		t.Fatalf("SwitchBudget = %+v, want the untouched switch budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Streams != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
	if used, limit := g.CompareBudget(); used != 0 || limit != 24 {
		t.Fatalf("CompareBudget = %d/%d, want 0/24", used, limit)
	}
	if list := g.ListStreams(); len(list) != 1 || list[0].StreamID != "lobby" {
		t.Fatalf("ListStreams = %+v, want the lobby stream", list)
	}
}

func TestAdmitRejectsDuplicateAndBadRanges(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	admitLadder(t, g, "lobby", 3, 120)
	if _, err := g.Admit("lobby", 3, 120); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("second ticket on the same stream = %v, want ErrTicketExists", err)
	}
	if _, err := g.Admit("ghost", 0, 120); !errors.Is(err, impl.ErrTierRange) {
		t.Fatalf("tier below the ladder = %v, want ErrTierRange", err)
	}
	if _, err := g.Admit("ghost", 7, 120); !errors.Is(err, impl.ErrTierRange) {
		t.Fatalf("tier above the ladder = %v, want ErrTierRange", err)
	}
	if _, err := g.Admit("ghost", 2, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("ghost", 2, 3601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the horizon = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("", 2, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty stream identifier = %v, want ErrInvalidArgument", err)
	}
	if view, ok := g.StreamInfo("ghost"); ok || view.Tickets != 0 {
		t.Fatalf("StreamInfo after rejected admissions = %+v/%v, want no stream", view, ok)
	}
	if stats := g.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitManyIsAllOrNothing(t *testing.T) {
	policy := bitratePolicy()
	policy.MaxStreams = 8
	policy.MaxTickets = 4
	g := impl.NewBitrateGate(policy)
	batch := []impl.BitrateRequest{
		{StreamID: "solo", TargetTier: 2, Deadline: 120},
		{StreamID: "duo", TargetTier: 3, Deadline: 120},
		{StreamID: "trio", TargetTier: 2, Deadline: 120},
	}
	tickets, err := g.AdmitMany(batch)
	if err != nil {
		t.Fatalf("AdmitMany: %v", err)
	}
	if len(tickets) != 3 {
		t.Fatalf("AdmitMany returned %d tickets, want 3", len(tickets))
	}
	for i, ticket := range tickets {
		if ticket.StreamID != batch[i].StreamID || ticket.TargetTier != batch[i].TargetTier || ticket.Generation != 1 || ticket.Settled {
			t.Fatalf("AdmitMany ticket %d = %+v, want a live ticket for %q", i, ticket, batch[i].StreamID)
		}
	}
	duplicate := []impl.BitrateRequest{
		{StreamID: "quartet", TargetTier: 2, Deadline: 120},
		{StreamID: "quartet", TargetTier: 3, Deadline: 120},
	}
	if _, err := g.AdmitMany(duplicate); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated stream = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AdmitMany(nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	overflow := []impl.BitrateRequest{
		{StreamID: "quartet", TargetTier: 2, Deadline: 120},
		{StreamID: "quintet", TargetTier: 2, Deadline: 120},
	}
	if _, err := g.AdmitMany(overflow); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the ticket ceiling = %v, want ErrTicketCap", err)
	}
	if got := g.StreamCount(); got != 3 {
		t.Fatalf("StreamCount = %d, want the three admitted streams only", got)
	}
	if got := g.TicketCount(); got != 3 {
		t.Fatalf("TicketCount = %d, want three live tickets", got)
	}
}

// Settlement scenarios: the drop rate steps the ladder at most one tier, the
// switch budget is charged only on a real tier change, and replays leave it
// alone.
func TestSettleStepsTierFromDropRate(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	ticket := admitLadder(t, g, "lobby", 4, 300)
	first, err := g.Settle(ticket.TicketID, 0.5, 120)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.PrevTier != 1 || first.NextTier != 1 || first.Samples != 120 || !first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want the base tier held under heavy loss", first)
	}
	if first.Compared < 0 || first.Compared > 24 {
		t.Fatalf("Settle compared %d records, want 0..24", first.Compared)
	}
	if budget := g.SwitchBudget(); budget.Used != 0 || budget.Remaining != 100 {
		t.Fatalf("SwitchBudget = %+v, want no switch charged", budget)
	}
	steps := []struct {
		drop float64
		want int
	}{{0.0, 2}, {0.0, 3}, {0.0, 4}, {0.0, 4}}
	for i, step := range steps {
		next := admitLadder(t, g, "lobby", 4, 300)
		view, err := g.Settle(next.TicketID, step.drop, 60)
		if err != nil {
			t.Fatalf("step %d: Settle: %v", i, err)
		}
		if view.NextTier != step.want {
			t.Fatalf("step %d: NextTier = %d, want %d", i, view.NextTier, step.want)
		}
	}
	view, ok := g.StreamInfo("lobby")
	if !ok || view.Tier != 4 || view.Settled != 5 || view.Tickets != 0 {
		t.Fatalf("StreamInfo = %+v/%v, want five settlements parked on tier four", view, ok)
	}
	if budget := g.SwitchBudget(); budget.Used != 3 || budget.Remaining != 97 {
		t.Fatalf("SwitchBudget = %+v, want three charged switches", budget)
	}
	if pending, err := g.Pending("lobby"); err != nil || len(pending) != 0 {
		t.Fatalf("Pending = %+v/%v, want none", pending, err)
	}
	settled, err := g.SettledTickets("lobby")
	if err != nil || len(settled) != 5 {
		t.Fatalf("SettledTickets = %+v/%v, want five settled tickets", settled, err)
	}
}

func TestSettleRejectsReplayAndBudgetOverrun(t *testing.T) {
	policy := bitratePolicy()
	policy.SwitchBudget = 1
	g := impl.NewBitrateGate(policy)
	alpha := admitLadder(t, g, "alpha", 3, 200)
	if _, err := g.Settle(alpha.TicketID, 1.5, 10); !errors.Is(err, impl.ErrDropRange) {
		t.Fatalf("drop rate over one = %v, want ErrDropRange", err)
	}
	if _, err := g.Settle(alpha.TicketID, -0.01, 10); !errors.Is(err, impl.ErrDropRange) {
		t.Fatalf("negative drop rate = %v, want ErrDropRange", err)
	}
	if _, err := g.Settle(alpha.TicketID, 0.5, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero samples = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle("ghost#1", 0.5, 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(alpha.TicketID, 0.01, 100); err != nil {
		t.Fatalf("first Settle: %v", err)
	}
	if _, err := g.Settle(alpha.TicketID, 0.01, 100); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	beta := admitLadder(t, g, "beta", 3, 200)
	if _, err := g.Settle(beta.TicketID, 0.01, 100); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the switch budget = %v, want ErrBudgetExhausted", err)
	}
	if ticket, ok := g.TicketInfo(beta.TicketID); !ok || ticket.Settled {
		t.Fatalf("TicketInfo after a budget rejection = %+v/%v, want a live ticket", ticket, ok)
	}
	if view, ok := g.StreamInfo("beta"); !ok || view.Tier != 1 {
		t.Fatalf("StreamInfo after a budget rejection = %+v/%v, want the base tier kept", view, ok)
	}
	if budget := g.SwitchBudget(); budget.Used != 1 || budget.Remaining != 0 {
		t.Fatalf("SwitchBudget = %+v, want the single switch already charged", budget)
	}
}

func TestExtendAndDropEvaluation(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	ticket := admitLadder(t, g, "lobby", 3, 120)
	extended, err := g.ExtendEvaluation(ticket.TicketID, 900)
	if err != nil {
		t.Fatalf("ExtendEvaluation: %v", err)
	}
	if extended.Deadline != 900 || extended.TicketID != ticket.TicketID {
		t.Fatalf("ExtendEvaluation = %+v, want the deadline moved to 900", extended)
	}
	if _, err := g.ExtendEvaluation(ticket.TicketID, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("extension to frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.ExtendEvaluation("ghost#1", 100); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("extension of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	dropped, err := g.DropEvaluation(ticket.TicketID)
	if err != nil {
		t.Fatalf("DropEvaluation: %v", err)
	}
	if dropped.TicketID != ticket.TicketID || dropped.StreamID != "lobby" {
		t.Fatalf("DropEvaluation = %+v, want the dropped lobby ticket", dropped)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the dropped ticket", ticket.TicketID)
	}
	if _, err := g.DropEvaluation(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("repeated drop = %v, want ErrTicketMissing", err)
	}
	if view, ok := g.StreamInfo("lobby"); !ok || view.Tickets != 0 {
		t.Fatalf("StreamInfo after the drop = %+v/%v, want no live tickets", view, ok)
	}
	if stats := g.Stats(); stats.Dropped != 1 || stats.Settled != 0 {
		t.Fatalf("Stats = %+v, want one dropped and no settlements", stats)
	}
}

// Freeze scenarios: the gate keeps the current tier and every ticket while
// frozen, and resumes from the same ladder position.
func TestFreezeThawHoldsCurrentTier(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	first := admitLadder(t, g, "lobby", 4, 300)
	if _, err := g.Settle(first.TicketID, 0.0, 60); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	live := admitLadder(t, g, "lobby", 4, 300)
	frozen, err := g.FreezeState("patch-window")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "patch-window" || frozen.Generation != 1 || frozen.Streams != 1 || frozen.Tickets != 2 {
		t.Fatalf("FreezeState = %+v, want a frozen gate holding two tickets", frozen)
	}
	if _, err := g.Admit("other", 2, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(live.TicketID, 0.0, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running gate", thawed)
	}
	view, err := g.Settle(live.TicketID, 0.0, 60)
	if err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if view.PrevTier != 2 || view.NextTier != 3 {
		t.Fatalf("Settle after thaw = %+v, want the ladder continued from tier two", view)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Settled != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two settlements", stats)
	}
}

// Expiry scenarios: unsettled tickets fall out of the horizon, streams that
// never settled are released, and settled ladders stay put.
func TestExpireDropsUnsettledEvaluations(t *testing.T) {
	policy := bitratePolicy()
	policy.MaxHorizon = 600
	g := impl.NewBitrateGate(policy)
	short := admitLadder(t, g, "alpha", 2, 100)
	long := admitLadder(t, g, "beta", 2, 300)
	view := g.Expire(120)
	if view.Now != 120 || view.Tickets != 1 || view.Streams != 1 || view.Removed != 1 {
		t.Fatalf("Expire = %+v, want the alpha ticket dropped with its empty stream", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if _, ok := g.StreamInfo("alpha"); ok {
		t.Fatal("StreamInfo still reports the alpha stream after expiry")
	}
	if _, err := g.Pending("alpha"); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("Pending on the released stream = %v, want ErrStreamMissing", err)
	}
	second := g.Expire(400)
	if second.Tickets != 1 || second.Removed != 1 {
		t.Fatalf("second Expire = %+v, want the beta ticket and stream released", second)
	}
	if got := g.StreamCount(); got != 0 {
		t.Fatalf("StreamCount = %d, want every idle stream gone", got)
	}
	if budget := g.SwitchBudget(); budget.Used != 0 || budget.Tickets != 0 {
		t.Fatalf("SwitchBudget = %+v, want an untouched budget", budget)
	}
	if stats := g.Stats(); stats.Expired != 2 {
		t.Fatalf("Stats = %+v, want two expired tickets", stats)
	}
}

// Rotation scenarios: a new generation flushes the ladder and the budget, and
// admission restarts at the base tier.
func TestRotateClearsLadderAndBudget(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	settled := admitLadder(t, g, "alpha", 3, 200)
	if _, err := g.Settle(settled.TicketID, 0.01, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	admitLadder(t, g, "beta", 2, 200)
	view := g.Rotate(500)
	if view.Now != 500 || view.Generation != 2 || view.Streams != 2 || view.Tickets != 2 || view.Budget != 100 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed streams", view)
	}
	if got := g.Generation(); got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
	if got := g.StreamCount(); got != 0 {
		t.Fatalf("StreamCount = %d, want 0 after rotation", got)
	}
	if got := g.TicketCount(); got != 0 {
		t.Fatalf("TicketCount = %d, want 0 after rotation", got)
	}
	if _, err := g.Settle(settled.TicketID, 0.01, 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of a flushed ticket = %v, want ErrTicketMissing", err)
	}
	budget := g.SwitchBudget()
	if budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 100 || budget.Streams != 0 {
		t.Fatalf("SwitchBudget = %+v, want a clean generation two budget", budget)
	}
	fresh := admitLadder(t, g, "alpha", 3, 200)
	if fresh.Generation != 2 || fresh.TicketID != "alpha#1" {
		t.Fatalf("Admit after rotation = %+v, want the first ticket of generation two", fresh)
	}
	if stats := g.Stats(); stats.Rotated != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one rotation and three admissions", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous gate untouched.
func TestSnapshotRestoreKeepsBitrateState(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	first := admitLadder(t, g, "alpha", 3, 200)
	second := admitLadder(t, g, "beta", 2, 300)
	if _, err := g.Settle(first.TicketID, 0.01, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	target := impl.NewBitrateGate(impl.BitratePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != g.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, g.Policy())
	}
	if got := target.Generation(); got != 1 {
		t.Fatalf("Generation after restore = %d, want 1", got)
	}
	if target.Frozen() {
		t.Fatal("Frozen after restore = true, want a running gate")
	}
	if budget := target.SwitchBudget(); budget.Used != 1 || budget.Remaining != 99 || budget.Limit != 100 {
		t.Fatalf("SwitchBudget after restore = %+v, want one switch used", budget)
	}
	view, ok := target.StreamInfo("alpha")
	if !ok || view.Tier != 2 || view.Settled != 1 {
		t.Fatalf("StreamInfo after restore = %+v/%v, want the alpha ladder at tier two", view, ok)
	}
	if ticket, ok := target.TicketInfo(second.TicketID); !ok || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the live beta ticket", ticket, ok)
	}
	if receipt, err := target.Settle(second.TicketID, 0.01, 60); err != nil || receipt.NextTier != 2 {
		t.Fatalf("Settle after restore = %+v/%v, want tier two", receipt, err)
	}
	if budget := target.SwitchBudget(); budget.Used != 2 || budget.Remaining != 98 {
		t.Fatalf("SwitchBudget after restoring settlement = %+v, want two switches used", budget)
	}
	fresh := admitLadder(t, target, "gamma", 2, 120)
	if fresh.Generation != 1 || fresh.TicketID != "gamma#1" {
		t.Fatalf("Admit after restore = %+v, want generation one continued", fresh)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	ticket := admitLadder(t, g, "alpha", 3, 200)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewBitrateGate(bitratePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-bitrate-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.SwitchBudget(); budget.Tickets != 1 || budget.Used != 0 {
			t.Fatalf("SwitchBudget after payload %d = %+v, want the previous gate", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different stream keys; the same key is exercised
// only by sequential admission tests.
func TestConcurrentDistinctStreamsSettleIndependently(t *testing.T) {
	g := impl.NewBitrateGate(bitratePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			streamID := fmt.Sprintf("stream-%02d", n)
			ticket, err := g.Admit(streamID, 2, 120)
			if err != nil {
				errs[n] = err
				return
			}
			_, errs[n] = g.Settle(ticket.TicketID, 0.01, 10)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: %v", i, err)
		}
	}
	if got := g.StreamCount(); got != writers {
		t.Fatalf("StreamCount = %d, want %d streams", got, writers)
	}
	if stats := g.Stats(); stats.Admitted != writers || stats.Settled != writers {
		t.Fatalf("Stats = %+v, want %d admissions and settlements", stats, writers)
	}
	if budget := g.SwitchBudget(); budget.Used != writers || budget.Remaining != 100-writers {
		t.Fatalf("SwitchBudget = %+v, want one switch charged per stream", budget)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideBitrateGateMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{40000, 80000} {
		policy := impl.BitratePolicy{
			MaxStreams:   total,
			MaxTickets:   total,
			MaxTier:      10,
			SwitchBudget: total,
			DropHigh:     0.2,
			DropLow:      0.02,
			MaxHorizon:   1 << 30,
			MaxCompares:  maxCompare,
		}
		g := impl.NewBitrateGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			streamID := fmt.Sprintf("stream-%07d", i)
			if _, err := g.Admit(streamID, 4, 1000); err != nil {
				t.Fatalf("%d streams: Admit(%q): %v", total, streamID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d streams use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("stream-%07d#1", i%total)
			start := time.Now()
			view, err := g.Settle(ticketID, 0.01, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d streams: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d streams: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 250*time.Microsecond {
			t.Fatalf("%d streams p99 settle = %v, want at most 250us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d streams: Stats = %+v, want every stream counted", total, stats)
		}
	}
}
