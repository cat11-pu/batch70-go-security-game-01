package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-dungeon-progress-window"
)

func dungeonPolicy() impl.DungeonPolicy {
	return impl.DungeonPolicy{
		MaxRuns:        8,
		MaxTickets:     16,
		MaxPerRun:      1,
		ProgressBudget: 1000,
		MaxBosses:      10,
		MaxHold:        600,
		MaxCompares:    64,
	}
}

func killBoss(t *testing.T, w *impl.DungeonProgressWindow, runID, bossID string, weight, hold int) impl.TicketView {
	t.Helper()
	ticket, err := w.Admit(runID, bossID, weight, hold)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", runID, bossID, weight, hold, err)
	}
	return ticket
}

// Admission scenarios: a kill reserves weight from the shared budget, a second
// kill on the same boss is rejected, and a batch respects the per-run ceiling.
func TestApplyPolicyReplacesProgressBounds(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	next := impl.DungeonPolicy{
		MaxRuns:        12,
		MaxTickets:     24,
		MaxPerRun:      2,
		ProgressBudget: 1500,
		MaxBosses:      14,
		MaxHold:        900,
		MaxCompares:    96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	cases := []impl.DungeonPolicy{
		{MaxRuns: 0, MaxTickets: 16, MaxPerRun: 1, ProgressBudget: 1000, MaxBosses: 10, MaxHold: 600, MaxCompares: 64},
		{MaxRuns: 8, MaxTickets: 0, MaxPerRun: 1, ProgressBudget: 1000, MaxBosses: 10, MaxHold: 600, MaxCompares: 64},
		{MaxRuns: 8, MaxTickets: 16, MaxPerRun: 0, ProgressBudget: 1000, MaxBosses: 10, MaxHold: 600, MaxCompares: 64},
		{MaxRuns: 8, MaxTickets: 16, MaxPerRun: 1, ProgressBudget: 0, MaxBosses: 10, MaxHold: 600, MaxCompares: 64},
		{MaxRuns: 8, MaxTickets: 16, MaxPerRun: 1, ProgressBudget: 1000, MaxBosses: 10, MaxHold: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != dungeonPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesProgressTicket(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	ticket := killBoss(t, w, "crypt", "boss-alpha", 120, 90)
	if ticket.TicketID == "" || ticket.RunID != "crypt" || ticket.BossID != "boss-alpha" {
		t.Fatalf("Admit = %+v, want a ticket bound to the crypt and its boss", ticket)
	}
	if ticket.Weight != 120 || ticket.Consumed != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh ticket at generation one", ticket)
	}
	run, ok := w.RunInfo("crypt")
	if !ok || run.Bosses != 1 || run.Tickets != 1 || run.Progress != 0 || run.Generation != 1 || run.Closed {
		t.Fatalf("RunInfo = %+v/%v, want one live boss and no progress", run, ok)
	}
	budget := w.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Runs != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched progress budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Runs != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateBossAndBadRanges(t *testing.T) {
	policy := dungeonPolicy()
	policy.MaxBosses = 1
	w := impl.NewDungeonProgressWindow(policy)
	killBoss(t, w, "crypt", "boss-alpha", 50, 60)
	if _, err := w.Admit("crypt", "boss-alpha", 20, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same boss = %v, want ErrTicketCap", err)
	}
	if _, err := w.Admit("crypt", "boss-beta", 20, 60); !errors.Is(err, impl.ErrBossRange) {
		t.Fatalf("boss outside the policy range = %v, want ErrBossRange", err)
	}
	if _, err := w.Admit("crypt", "boss-gamma", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero weight = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("crypt", "boss-gamma", 20, 0); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("hold at frame zero = %v, want ErrHoldRange", err)
	}
	if _, err := w.Admit("", "boss-gamma", 20, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty run identifier = %v, want ErrInvalidArgument", err)
	}
	if run, ok := w.RunInfo("crypt"); !ok || run.Tickets != 1 || run.Bosses != 1 {
		t.Fatalf("RunInfo after rejected admissions = %+v/%v, want the single live boss", run, ok)
	}
	if stats := w.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerRunCeiling(t *testing.T) {
	policy := dungeonPolicy()
	policy.MaxRuns = 4
	policy.MaxTickets = 8
	policy.MaxPerRun = 3
	w := impl.NewDungeonProgressWindow(policy)
	batch, err := w.AdmitBatch("crypt", 3, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.RunID != "crypt" || ticket.Weight != 50 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live crypt ticket", i, ticket)
		}
	}
	if _, err := w.AdmitBatch("crypt", 1, 50, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-run ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitBatch("crypt", 0, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if run, ok := w.RunInfo("crypt"); !ok || run.Tickets != 3 {
		t.Fatalf("RunInfo = %+v/%v, want three live tickets", run, ok)
	}
	if tickets := w.ListTickets("crypt"); len(tickets) != 3 {
		t.Fatalf("ListTickets = %+v, want three tickets", tickets)
	}
}

// Advancement scenarios: a kill event charges the shared budget, and replays or
// overdrafts leave the budget alone.
func TestAdvanceChargesSharedProgressBudget(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	ticket := killBoss(t, w, "crypt", "boss-alpha", 100, 90)
	first, err := w.Advance("crypt", "boss-alpha", 40)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if first.Progress != 40 || first.Remaining != 60 || first.Ticket.Consumed != 40 || first.Ticket.Settled {
		t.Fatalf("Advance = %+v, want forty progress and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Advance compared %d records, want 0..64", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := w.Advance("crypt", "boss-alpha", 60)
	if err != nil {
		t.Fatalf("second Advance: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Advance = %+v, want the ticket settled", second)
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

func TestAdvanceRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	ticket := killBoss(t, w, "crypt", "boss-alpha", 50, 60)
	if _, err := w.Advance("crypt", "boss-alpha", 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("advance over the ticket weight = %v, want ErrOverdraft", err)
	}
	if _, err := w.Advance("crypt", "boss-ghost", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("advance of an unknown boss = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Advance("crypt", "boss-alpha", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero advance = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Advance("crypt", "boss-alpha", 50); err != nil {
		t.Fatalf("full advance: %v", err)
	}
	if _, err := w.Advance("crypt", "boss-alpha", 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed advance = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("settlement after full advance = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Settlement scenarios: a single ticket settles, a whole run settles, and the
// remaining run settles in one pass at the given frame.
func TestSettleAndSettleRunShareOneBudget(t *testing.T) {
	policy := dungeonPolicy()
	policy.MaxPerRun = 3
	w := impl.NewDungeonProgressWindow(policy)
	first := killBoss(t, w, "crypt", "boss-alpha", 30, 90)
	killBoss(t, w, "crypt", "boss-beta", 40, 90)
	killBoss(t, w, "crypt", "boss-gamma", 50, 90)
	partial, err := w.Settle(first.TicketID, 10)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if partial.Ticket.Consumed != 10 || partial.Remaining != 20 || partial.Ticket.Settled {
		t.Fatalf("Settle = %+v, want ten consumed and twenty left", partial)
	}
	whole, err := w.SettleRun("crypt", 120)
	if err != nil {
		t.Fatalf("SettleRun: %v", err)
	}
	if whole.Settled != 3 || whole.Progress != 120 || whole.Remaining != 0 {
		t.Fatalf("SettleRun = %+v, want every crypt ticket settled", whole)
	}
	if budget := w.Budget(); budget.Used != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	killBoss(t, w, "vault", "boss-delta", 25, 90)
	tail := w.SettleAll(120)
	if tail.Settled != 1 || tail.Progress != 25 {
		t.Fatalf("SettleAll = %+v, want the vault ticket settled", tail)
	}
	if budget := w.Budget(); budget.Used != 145 || budget.Remaining != 855 {
		t.Fatalf("Budget = %+v, want one hundred forty five used", budget)
	}
}

// Window scenarios: a hold is extended, a ticket is released, and the public
// views follow both changes.
func TestExtendHoldAndReleaseTicket(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	ticket := killBoss(t, w, "crypt", "boss-alpha", 45, 60)
	extended, err := w.ExtendHold(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("ExtendHold: %v", err)
	}
	if extended.Deadline != 120 || extended.TicketID != ticket.TicketID {
		t.Fatalf("ExtendHold = %+v, want the deadline moved to 120", extended)
	}
	if _, err := w.ExtendHold(ticket.TicketID, 601); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("hold past the policy window = %v, want ErrHoldRange", err)
	}
	if _, err := w.ExtendHold("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("extension of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if info, ok := w.TicketInfo(ticket.TicketID); !ok || info.Consumed != 0 || info.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the live ticket", info, ok)
	}
	if run, ok := w.RunInfo("crypt"); !ok || run.Progress != 0 {
		t.Fatalf("RunInfo after extension = %+v/%v, want zero progress", run, ok)
	}
	if got := w.Occupancy(); got != 0 {
		t.Fatalf("Occupancy = %d, want zero", got)
	}
	released, err := w.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Weight != 45 {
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

// Expiry scenarios: a deadline resets the run window, and an explicit reset
// releases the tickets of a still open run.
func TestExpireResetsRunAndResetRunClearsProgress(t *testing.T) {
	policy := dungeonPolicy()
	policy.MaxPerRun = 2
	w := impl.NewDungeonProgressWindow(policy)
	short := killBoss(t, w, "crypt", "boss-short", 30, 40)
	long := killBoss(t, w, "vault", "boss-long", 70, 90)
	if _, err := w.Advance("crypt", "boss-short", 10); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	view := w.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Runs != 1 || view.Released != 10 {
		t.Fatalf("Expire = %+v, want one run and ten progress released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 || budget.Runs != 1 {
		t.Fatalf("Budget = %+v, want the expired progress back", budget)
	}
	if runs := w.ListRuns(); len(runs) != 1 || runs[0].RunID != "vault" {
		t.Fatalf("ListRuns = %+v, want the run with a live ticket", runs)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
	reset, err := w.ResetRun("vault", 100)
	if err != nil {
		t.Fatalf("ResetRun: %v", err)
	}
	if reset.RunID != "vault" || reset.Tickets != 0 || reset.Progress != 0 {
		t.Fatalf("ResetRun = %+v, want a cleared run", reset)
	}
	if _, ok := w.TicketInfo(long.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports a reset ticket", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want every point returned", budget)
	}
	if _, err := w.ResetRun("vault", 100); !errors.Is(err, impl.ErrRunMissing) {
		t.Fatalf("reset of a closed run = %v, want ErrRunMissing", err)
	}
	if stats := w.Stats(); stats.Reset != 1 {
		t.Fatalf("Stats = %+v, want one reset run", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	ticket := killBoss(t, w, "crypt", "boss-alpha", 80, 120)
	view := w.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Advance("crypt", "boss-alpha", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("advance of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := killBoss(t, w, "crypt", "boss-alpha", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawKeepsProgressWindow(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	frozen, err := w.FreezeState("maintenance")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "maintenance" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window at generation one", frozen)
	}
	if _, err := w.Admit("crypt", "boss-alpha", 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Advance("crypt", "boss-alpha", 10); !errors.Is(err, impl.ErrFrozen) {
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
	ticket := killBoss(t, w, "crypt", "boss-alpha", 40, 60)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

func TestCloseRunRejectsFurtherKills(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	killBoss(t, w, "crypt", "boss-alpha", 40, 90)
	closed, err := w.CloseRun("crypt", 60)
	if err != nil {
		t.Fatalf("CloseRun: %v", err)
	}
	if !closed.Closed || closed.RunID != "crypt" || closed.Tickets != 1 {
		t.Fatalf("CloseRun = %+v, want a closed run with one live ticket", closed)
	}
	if _, err := w.Admit("crypt", "boss-beta", 20, 60); !errors.Is(err, impl.ErrRunClosed) {
		t.Fatalf("admission on a closed run = %v, want ErrRunClosed", err)
	}
	if _, err := w.Advance("crypt", "boss-alpha", 10); !errors.Is(err, impl.ErrRunClosed) {
		t.Fatalf("advance on a closed run = %v, want ErrRunClosed", err)
	}
	if _, err := w.CloseRun("crypt", 60); !errors.Is(err, impl.ErrRunClosed) {
		t.Fatalf("second close = %v, want ErrRunClosed", err)
	}
	if _, err := w.CloseRun("vault", 60); !errors.Is(err, impl.ErrRunMissing) {
		t.Fatalf("close of an unknown run = %v, want ErrRunMissing", err)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsProgressState(t *testing.T) {
	policy := dungeonPolicy()
	policy.MaxPerRun = 2
	w := impl.NewDungeonProgressWindow(policy)
	first := killBoss(t, w, "crypt", "boss-alpha", 100, 90)
	second := killBoss(t, w, "vault", "boss-beta", 60, 120)
	if _, err := w.Advance("crypt", "boss-alpha", 40); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewDungeonProgressWindow(impl.DungeonPolicy{})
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
	if _, err := target.Advance("vault", "boss-beta", 60); err != nil {
		t.Fatalf("Advance after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring advancement = %+v, want one hundred used", budget)
	}
	if _, ok := target.TicketInfo(second.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost after restore", second.TicketID)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	ticket := killBoss(t, w, "crypt", "boss-alpha", 100, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewDungeonProgressWindow(dungeonPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-progress-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different run keys and different bosses; the same
// run and boss pair is exercised only by sequential tests.
func TestConcurrentDistinctRunsAdvanceIndependently(t *testing.T) {
	w := impl.NewDungeonProgressWindow(dungeonPolicy())
	const writers = 8
	for i := 0; i < writers; i++ {
		killBoss(t, w, fmt.Sprintf("run-%02d", i), "boss-alpha", 10, 60)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Advance(fmt.Sprintf("run-%02d", n), "boss-alpha", 10)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Advance: %v", i, err)
		}
	}
	if runs := w.ListRuns(); len(runs) != writers {
		t.Fatalf("ListRuns = %+v, want %d runs", runs, writers)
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
func TestWideDungeonProgressWindowMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 40
	for _, total := range []int{60000, 120000} {
		policy := impl.DungeonPolicy{
			MaxRuns:        total,
			MaxTickets:     total,
			MaxPerRun:      1,
			ProgressBudget: total * 4,
			MaxBosses:      1,
			MaxHold:        1 << 30,
			MaxCompares:    maxCompare,
		}
		w := impl.NewDungeonProgressWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			runID := fmt.Sprintf("run-%07d", i)
			if _, err := w.Admit(runID, "boss-alpha", 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, runID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			runID := fmt.Sprintf("run-%07d", i%total)
			start := time.Now()
			view, err := w.Advance(runID, "boss-alpha", 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Advance(%q): %v", total, runID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Advance compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 420*time.Microsecond {
			t.Fatalf("%d tickets p99 advance = %v, want at most 420us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
