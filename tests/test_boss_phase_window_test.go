package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-boss-phase-window"
)

func phasePolicy() impl.BossPolicy {
	return impl.BossPolicy{
		MaxBosses:   8,
		MaxTickets:  16,
		MaxPerBoss:  1,
		PhaseBudget: 1000,
		MaxPhase:    5,
		MaxWindow:   600,
		MaxCompares: 48,
	}
}

func phaseTicket(t *testing.T, w *impl.BossPhaseWindow, bossID string, phase, cost, window int) impl.TicketView {
	t.Helper()
	ticket, err := w.Admit(bossID, phase, cost, window)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", bossID, phase, cost, window, err)
	}
	return ticket
}

// Admission scenarios: a phase ticket reserves cost from the shared budget, a
// second ticket on the same boss is rejected, and a batch respects the
// per-boss ceiling.
func TestApplyPolicyReplacesPhaseBounds(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	next := impl.BossPolicy{
		MaxBosses:   12,
		MaxTickets:  24,
		MaxPerBoss:  2,
		PhaseBudget: 1500,
		MaxPhase:    7,
		MaxWindow:   900,
		MaxCompares: 96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	cases := []impl.BossPolicy{
		{MaxBosses: 0, MaxTickets: 16, MaxPerBoss: 1, PhaseBudget: 1000, MaxPhase: 5, MaxWindow: 600, MaxCompares: 48},
		{MaxBosses: 8, MaxTickets: 0, MaxPerBoss: 1, PhaseBudget: 1000, MaxPhase: 5, MaxWindow: 600, MaxCompares: 48},
		{MaxBosses: 8, MaxTickets: 16, MaxPerBoss: 0, PhaseBudget: 1000, MaxPhase: 5, MaxWindow: 600, MaxCompares: 48},
		{MaxBosses: 8, MaxTickets: 16, MaxPerBoss: 1, PhaseBudget: 0, MaxPhase: 5, MaxWindow: 600, MaxCompares: 48},
		{MaxBosses: 8, MaxTickets: 16, MaxPerBoss: 1, PhaseBudget: 1000, MaxPhase: 5, MaxWindow: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != phasePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesPhaseTicket(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	ticket := phaseTicket(t, w, "raid-boss", 1, 120, 90)
	if ticket.TicketID == "" || ticket.BossID != "raid-boss" || ticket.Phase != 1 {
		t.Fatalf("Admit = %+v, want a ticket bound to the first phase", ticket)
	}
	if ticket.Cost != 120 || ticket.Consumed != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh ticket at generation one", ticket)
	}
	boss, ok := w.BossInfo("raid-boss")
	if !ok || boss.Phase != 1 || boss.Tickets != 1 || boss.Damage != 0 || boss.Generation != 1 || boss.Locked || boss.Closed {
		t.Fatalf("BossInfo = %+v/%v, want the first phase with no damage", boss, ok)
	}
	budget := w.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Bosses != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched phase budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Bosses != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateBossAndBadRanges(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	phaseTicket(t, w, "raid-boss", 1, 50, 60)
	if _, err := w.Admit("raid-boss", 1, 20, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same boss = %v, want ErrTicketCap", err)
	}
	if _, err := w.Admit("raid-boss", 0, 20, 60); !errors.Is(err, impl.ErrPhaseRange) {
		t.Fatalf("phase below the policy range = %v, want ErrPhaseRange", err)
	}
	if _, err := w.Admit("raid-boss", 6, 20, 60); !errors.Is(err, impl.ErrPhaseRange) {
		t.Fatalf("phase above the policy range = %v, want ErrPhaseRange", err)
	}
	if _, err := w.Admit("raid-boss", 1, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero cost = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("raid-boss", 1, 20, 0); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("window at frame zero = %v, want ErrWindowRange", err)
	}
	if _, err := w.Admit("raid-boss", 1, 20, 601); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("window over the policy range = %v, want ErrWindowRange", err)
	}
	if _, err := w.Admit("", 1, 20, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty boss identifier = %v, want ErrInvalidArgument", err)
	}
	if boss, ok := w.BossInfo("raid-boss"); !ok || boss.Tickets != 1 {
		t.Fatalf("BossInfo after rejected admissions = %+v/%v, want the single live ticket", boss, ok)
	}
	if stats := w.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerBossCeiling(t *testing.T) {
	policy := phasePolicy()
	policy.MaxBosses = 4
	policy.MaxTickets = 8
	policy.MaxPerBoss = 3
	w := impl.NewBossPhaseWindow(policy)
	batch, err := w.AdmitBatch("raid-boss", 3, 2, 40, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.BossID != "raid-boss" || ticket.Phase != 2 || ticket.Cost != 40 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live phase two ticket", i, ticket)
		}
	}
	if _, err := w.AdmitBatch("raid-boss", 1, 2, 40, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-boss ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitBatch("raid-boss", 0, 2, 40, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if boss, ok := w.BossInfo("raid-boss"); !ok || boss.Tickets != 3 {
		t.Fatalf("BossInfo = %+v/%v, want three live tickets", boss, ok)
	}
	if tickets := w.ListTickets("raid-boss"); len(tickets) != 3 {
		t.Fatalf("ListTickets = %+v, want three tickets", tickets)
	}
}

// Advancement scenarios: a phase switch charges the shared budget and moves
// the boss to the next phase once the ticket is fully consumed.
func TestAdvanceMovesBossPhase(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	ticket := phaseTicket(t, w, "raid-boss", 1, 100, 90)
	first, err := w.Advance("raid-boss", 40)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if first.Damage != 40 || first.Remaining != 60 || first.Ticket.Consumed != 40 || first.Ticket.Settled || first.Phase != 1 {
		t.Fatalf("Advance = %+v, want forty damage and sixty left in phase one", first)
	}
	if first.Compared < 0 || first.Compared > 48 {
		t.Fatalf("Advance compared %d records, want 0..48", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := w.Advance("raid-boss", 60)
	if err != nil {
		t.Fatalf("second Advance: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Phase != 2 || second.Damage != 0 {
		t.Fatalf("second Advance = %+v, want the boss moved to phase two", second)
	}
	if boss, ok := w.BossInfo("raid-boss"); !ok || boss.Phase != 2 || boss.Damage != 0 || boss.Settled != 1 {
		t.Fatalf("BossInfo = %+v/%v, want phase two and one settled ticket", boss, ok)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := w.Stats(); stats.Advanced != 2 || stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want two advances and one settled ticket", stats)
	}
	if current, ok := w.TicketInfo(ticket.TicketID); !ok || current.Consumed != 100 || !current.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the fully advanced ticket", current, ok)
	}
}

func TestAdvanceRejectsStaleAndOutOfWindowPhase(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	ticket := phaseTicket(t, w, "raid-boss", 1, 50, 60)
	if _, err := w.Advance("raid-boss", 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("advance over the ticket cost = %v, want ErrOverdraft", err)
	}
	if _, err := w.Advance("ghost-boss", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("advance of an unknown boss = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Advance("raid-boss", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero advance = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Advance("raid-boss", 50); err != nil {
		t.Fatalf("full advance: %v", err)
	}
	if _, err := w.Advance("raid-boss", 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed advance = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Admit("raid-boss", 1, 40, 60); !errors.Is(err, impl.ErrPhaseRange) {
		t.Fatalf("ticket for a phase already left = %v, want ErrPhaseRange", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("settlement after full advance = %v, want ErrTicketSettled", err)
	}
}

// Settlement scenarios: a single ticket settles, a whole phase settles, and
// the remaining bosses settle in one pass at the given frame.
func TestSettleAndSettlePhaseShareOneBudget(t *testing.T) {
	policy := phasePolicy()
	policy.MaxPerBoss = 3
	w := impl.NewBossPhaseWindow(policy)
	batch, err := w.AdmitBatch("raid-boss", 3, 1, 40, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	partial, err := w.Settle(batch[0].TicketID, 10)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if partial.Ticket.Consumed != 10 || partial.Remaining != 30 || partial.Ticket.Settled {
		t.Fatalf("Settle = %+v, want ten consumed and thirty left", partial)
	}
	whole, err := w.SettlePhase("raid-boss", 120)
	if err != nil {
		t.Fatalf("SettlePhase: %v", err)
	}
	if whole.Settled != 3 || whole.Consumed != 120 || whole.Remaining != 0 {
		t.Fatalf("SettlePhase = %+v, want every phase one ticket settled", whole)
	}
	if budget := w.Budget(); budget.Used != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	phaseTicket(t, w, "side-boss", 1, 25, 90)
	tail := w.SettleAll(120)
	if tail.Settled != 1 || tail.Consumed != 25 {
		t.Fatalf("SettleAll = %+v, want the side boss ticket settled", tail)
	}
	if budget := w.Budget(); budget.Used != 145 || budget.Remaining != 855 {
		t.Fatalf("Budget = %+v, want one hundred forty five used", budget)
	}
	if stats := w.Stats(); stats.Settled != 4 {
		t.Fatalf("Stats = %+v, want four settled tickets", stats)
	}
}

// Window scenarios: a deadline is extended, a ticket is released, and the
// public views follow both changes.
func TestExtendWindowAndReleaseTicket(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	ticket := phaseTicket(t, w, "raid-boss", 1, 45, 60)
	extended, err := w.ExtendWindow(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("ExtendWindow: %v", err)
	}
	if extended.Deadline != 120 || extended.TicketID != ticket.TicketID {
		t.Fatalf("ExtendWindow = %+v, want the deadline moved to 120", extended)
	}
	if _, err := w.ExtendWindow(ticket.TicketID, 601); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("window past the policy range = %v, want ErrWindowRange", err)
	}
	if _, err := w.ExtendWindow("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("extension of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if info, ok := w.TicketInfo(ticket.TicketID); !ok || info.Consumed != 0 || info.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the live ticket", info, ok)
	}
	released, err := w.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Cost != 45 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	if _, ok := w.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return every point", budget)
	}
	if _, err := w.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
}

// Expiry scenarios: a deadline locks the next phase and an explicit lock closes
// the current health window.
func TestExpireLocksPhaseAtWindowEnd(t *testing.T) {
	policy := phasePolicy()
	policy.MaxPerBoss = 2
	w := impl.NewBossPhaseWindow(policy)
	short := phaseTicket(t, w, "raid-boss", 1, 30, 40)
	long := phaseTicket(t, w, "side-boss", 1, 70, 90)
	if _, err := w.Advance("raid-boss", 10); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	view := w.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Bosses != 1 || view.Released != 10 {
		t.Fatalf("Expire = %+v, want one boss locked and ten cost released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its window", long.TicketID)
	}
	locked, ok := w.BossInfo("raid-boss")
	if !ok || locked.Phase != 2 || !locked.Locked || locked.Damage != 0 {
		t.Fatalf("BossInfo after expiry = %+v/%v, want the second phase locked", locked, ok)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released cost back", budget)
	}
	if bosses := w.ListBosses(); len(bosses) != 2 {
		t.Fatalf("ListBosses = %+v, want both bosses kept", bosses)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
	if _, err := w.LockPhase("side-boss", 2); err != nil {
		t.Fatalf("LockPhase: %v", err)
	}
	if _, err := w.Advance("side-boss", 10); !errors.Is(err, impl.ErrPhaseRange) {
		t.Fatalf("advance after the window locked = %v, want ErrPhaseRange", err)
	}
	if _, err := w.Admit("side-boss", 2, 10, 60); !errors.Is(err, impl.ErrPhaseLocked) {
		t.Fatalf("admission on a locked phase = %v, want ErrPhaseLocked", err)
	}
	if _, err := w.LockPhase("side-boss", 3); !errors.Is(err, impl.ErrPhaseLocked) {
		t.Fatalf("second lock = %v, want ErrPhaseLocked", err)
	}
	if _, err := w.LockPhase("ghost-boss", 2); !errors.Is(err, impl.ErrBossMissing) {
		t.Fatalf("lock of an unknown boss = %v, want ErrBossMissing", err)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	ticket := phaseTicket(t, w, "raid-boss", 1, 80, 120)
	view := w.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Advance("raid-boss", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("advance of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := phaseTicket(t, w, "raid-boss", 1, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawKeepsPhaseWindow(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	ticket := phaseTicket(t, w, "raid-boss", 1, 40, 90)
	frozen, err := w.FreezeState("cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "cutscene" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window at generation one", frozen)
	}
	if _, err := w.Admit("side-boss", 1, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Advance("raid-boss", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("advance on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	fresh := phaseTicket(t, w, "side-boss", 1, 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
	if boss, ok := w.BossInfo("raid-boss"); !ok || boss.Tickets != 1 || boss.Phase != 1 {
		t.Fatalf("BossInfo = %+v/%v, want the frozen ticket kept in phase one", boss, ok)
	}
	if info, ok := w.TicketInfo(ticket.TicketID); !ok || info.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the ticket kept live", info, ok)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsPhaseState(t *testing.T) {
	policy := phasePolicy()
	policy.MaxPerBoss = 2
	w := impl.NewBossPhaseWindow(policy)
	first := phaseTicket(t, w, "raid-boss", 1, 100, 90)
	second := phaseTicket(t, w, "side-boss", 1, 60, 120)
	if _, err := w.Advance("raid-boss", 40); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewBossPhaseWindow(impl.BossPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Advance("side-boss", 60); err != nil {
		t.Fatalf("Advance after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring advancement = %+v, want one hundred used", budget)
	}
	if _, ok := target.TicketInfo(second.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost after restore", second.TicketID)
	}
	if boss, ok := target.BossInfo("side-boss"); !ok || boss.Phase != 2 {
		t.Fatalf("BossInfo after restore = %+v/%v, want the side boss moved to phase two", boss, ok)
	}
}

// Concurrency scenarios use different boss keys and different tickets; the same
// boss is exercised only by sequential advancement tests.
func TestConcurrentDistinctBossesAdvanceIndependently(t *testing.T) {
	w := impl.NewBossPhaseWindow(phasePolicy())
	const writers = 8
	for i := 0; i < writers; i++ {
		phaseTicket(t, w, fmt.Sprintf("boss-%02d", i), 1, 10, 60)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Advance(fmt.Sprintf("boss-%02d", n), 10)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Advance: %v", i, err)
		}
	}
	if bosses := w.ListBosses(); len(bosses) != writers {
		t.Fatalf("ListBosses = %+v, want %d bosses", bosses, writers)
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 || budget.Tickets != writers {
		t.Fatalf("Budget = %+v, want eighty used across %d tickets", budget, writers)
	}
	if stats := w.Stats(); stats.Advanced != writers {
		t.Fatalf("Stats = %+v, want %d advances", stats, writers)
	}
}

// Wide scale: advancement must stay inside the p99, memory and comparison
// budgets at both target sizes.
func TestWideBossPhaseWindowMeetsCompareBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{100000, 200000} {
		policy := impl.BossPolicy{
			MaxBosses:   total,
			MaxTickets:  total,
			MaxPerBoss:  1,
			PhaseBudget: total * 4,
			MaxPhase:    1 << 20,
			MaxWindow:   1 << 30,
			MaxCompares: maxCompare,
		}
		w := impl.NewBossPhaseWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			bossID := fmt.Sprintf("boss-%07d", i)
			if _, err := w.Admit(bossID, 1, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, bossID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			bossID := fmt.Sprintf("boss-%07d", i%total)
			start := time.Now()
			view, err := w.Advance(bossID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Advance(%q): %v", total, bossID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Advance compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 340*time.Microsecond {
			t.Fatalf("%d tickets p99 advance = %v, want at most 340us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
