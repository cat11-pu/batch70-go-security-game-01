package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-turn-replay-window"
)

func replayPolicy() impl.ReplayPolicy {
	return impl.ReplayPolicy{
		WindowTurns:   8,
		MaxWindows:    4,
		MaxPending:    32,
		MaxTurnSpan:   64,
		CompareBudget: 64,
	}
}

func admitTurn(t *testing.T, w *impl.TurnReplayWindow, stream, action string, turn uint64) impl.ReplayTicket {
	t.Helper()
	ticket, err := w.Admit(stream, action, turn)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d): %v", stream, action, turn, err)
	}
	return ticket
}

func TestApplyPolicyAdoptsReplayBounds(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	want := impl.ReplayPolicy{
		WindowTurns:   16,
		MaxWindows:    6,
		MaxPending:    512,
		MaxTurnSpan:   128,
		CompareBudget: 96,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	bad := want
	bad.CompareBudget = 0
	if err := w.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after a rejected ApplyPolicy = %+v, want the previous bounds %+v", got, want)
	}
	if views := w.ListWindows(); len(views) != 0 {
		t.Fatalf("ListWindows() = %+v, want none", views)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitIssuesReplayTicket(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	ticket := admitTurn(t, w, "match-1", "move-left", 7)
	want := impl.ReplayTicket{
		TicketID:   "match-1:7",
		WindowID:   "win-match-1",
		StreamID:   "match-1",
		Action:     "move-left",
		Turn:       7,
		Slot:       1,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := w.TicketInfo("match-1:7")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	wantView := impl.WindowView{
		WindowID:   "win-match-1",
		StreamID:   "match-1",
		Cursor:     7,
		Generation: 1,
		Pending:    1,
	}
	view, ok := w.WindowInfo("win-match-1")
	if !ok || view != wantView {
		t.Fatalf("WindowInfo = %+v/%v, want %+v", view, ok, wantView)
	}
	if list := w.ListWindows(); len(list) != 1 || list[0] != wantView {
		t.Fatalf("ListWindows() = %+v, want the admitted window", list)
	}
}

func TestAdmitAcceptsOutOfOrderFill(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	third := admitTurn(t, w, "match-1", "cast", 3)
	first := admitTurn(t, w, "match-1", "move-left", 1)
	second := admitTurn(t, w, "match-1", "move-right", 2)
	if third.Slot != 1 || first.Slot != 2 || second.Slot != 3 {
		t.Fatalf("slots = %d/%d/%d, want 1/2/3 in admission order", third.Slot, first.Slot, second.Slot)
	}
	cursor, ok := w.Cursor("win-match-1")
	if !ok || cursor != 3 {
		t.Fatalf("Cursor = %d/%v, want 3 once the fill is contiguous", cursor, ok)
	}
	view, ok := w.WindowInfo("win-match-1")
	if !ok || view.Pending != 3 || view.Cursor != 3 {
		t.Fatalf("WindowInfo = %+v/%v, want three pending tickets on cursor three", view, ok)
	}
}

func TestAdmitRejectsDuplicateAndOutsideTurns(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, w, "match-1", "move-left", 10)
	if _, err := w.Admit("match-1", "move-left", 10); !errors.Is(err, impl.ErrTurnStale) {
		t.Fatalf("Admit with the same turn = %v, want ErrTurnStale", err)
	}
	if _, err := w.Admit("match-1", "move-left", 9); !errors.Is(err, impl.ErrTurnStale) {
		t.Fatalf("Admit with an older turn = %v, want ErrTurnStale", err)
	}
	if _, err := w.Admit("match-1", "move-left", 10+64+1); !errors.Is(err, impl.ErrTurnSpan) {
		t.Fatalf("Admit outside the turn span = %v, want ErrTurnSpan", err)
	}
	next := admitTurn(t, w, "match-1", "move-right", 11)
	if next.Slot != 2 {
		t.Fatalf("second admitted ticket slot = %d, want 2", next.Slot)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 3 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and three rejected", stats)
	}
}

func TestWindowInfoTracksCursorPerStream(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, w, "match-1", "left", 1)
	admitTurn(t, w, "match-1", "right", 2)
	admitTurn(t, w, "match-2", "left", 1)
	first, ok := w.WindowInfo("win-match-1")
	if !ok || first.Pending != 2 || first.Cursor != 2 || first.StreamID != "match-1" {
		t.Fatalf("WindowInfo(win-match-1) = %+v/%v, want two pending tickets on cursor two", first, ok)
	}
	second, ok := w.WindowInfo("win-match-2")
	if !ok || second.Pending != 1 || second.Cursor != 1 {
		t.Fatalf("WindowInfo(win-match-2) = %+v/%v, want one pending ticket on cursor one", second, ok)
	}
	if _, ok := w.WindowInfo("win-ghost"); ok {
		t.Fatal("WindowInfo(win-ghost) reported an unknown window")
	}
	list := w.ListWindows()
	if len(list) != 2 || list[0].WindowID != "win-match-1" || list[1].WindowID != "win-match-2" {
		t.Fatalf("ListWindows() = %+v, want two windows ordered by identifier", list)
	}
	if stats := w.Stats(); stats.Windows != 2 || stats.Pending != 3 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want two windows with three pending tickets", stats)
	}
}

func TestPendingListsTicketsInTurnOrder(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, w, "match-1", "c", 3)
	admitTurn(t, w, "match-1", "a", 1)
	admitTurn(t, w, "match-1", "b", 2)
	pending, err := w.Pending("win-match-1")
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 3 {
		t.Fatalf("Pending returned %d tickets, want 3", len(pending))
	}
	for i, ticket := range pending {
		if ticket.Turn != uint64(i+1) {
			t.Fatalf("Pending[%d].Turn = %d, want %d", i, ticket.Turn, i+1)
		}
	}
	tickets, err := w.TicketsFor("match-1")
	if err != nil || len(tickets) != 3 {
		t.Fatalf("TicketsFor = %+v/%v, want three tickets", tickets, err)
	}
	if _, err := w.Pending("win-ghost"); !errors.Is(err, impl.ErrWindowMissing) {
		t.Fatalf("Pending on an unknown window = %v, want ErrWindowMissing", err)
	}
}

func TestExpireDropsTicketsBelowCursor(t *testing.T) {
	policy := replayPolicy()
	policy.WindowTurns = 8
	w := impl.NewTurnReplayWindow(policy)
	admitTurn(t, w, "match-1", "a", 1)
	admitTurn(t, w, "match-1", "b", 2)
	admitTurn(t, w, "match-1", "c", 3)
	report, err := w.Expire(9)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 1 || report.Pending != 2 || report.Windows != 1 {
		t.Fatalf("Expire = %+v, want the turn-one ticket expired and two kept", report)
	}
	pending, err := w.Pending("win-match-1")
	if err != nil || len(pending) != 2 || pending[0].Turn != 2 {
		t.Fatalf("Pending = %+v/%v, want turns two and three", pending, err)
	}
	again, err := w.Expire(20)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 2 || again.Pending != 0 {
		t.Fatalf("second Expire = %+v, want the remaining two tickets expired", again)
	}
	third, err := w.Expire(20)
	if err != nil {
		t.Fatalf("third Expire: %v", err)
	}
	if third.Expired != 0 {
		t.Fatalf("third Expire dropped %d tickets, want 0", third.Expired)
	}
	if list := w.ListWindows(); len(list) != 1 || list[0].Pending != 0 {
		t.Fatalf("ListWindows() = %+v, want one drained window", list)
	}
	if stats := w.Stats(); stats.Expired != 3 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want three expired tickets", stats)
	}
}

func TestSettleConsumesTicketOnce(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, w, "match-1", "dash", 5)
	receipt, err := w.Settle("match-1:5", 5)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "match-1:5",
		WindowID:   "win-match-1",
		Turn:       5,
		Slot:       1,
		Generation: 1,
		Pending:    0,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if _, err := w.Settle("match-1:5", 5); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle("match-1:404", 404); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	admitTurn(t, w, "match-1", "dash", 6)
	if _, err := w.Settle("match-1:6", 7); !errors.Is(err, impl.ErrTurnStale) {
		t.Fatalf("Settle with a mismatched turn = %v, want ErrTurnStale", err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one settled and one pending ticket", stats)
	}
}

func TestFreezeStateRejectsAdmission(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, w, "match-1", "left", 1)
	view, err := w.FreezeState("win-match-1")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Pending != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window with one pending ticket", view)
	}
	if _, err := w.Admit("match-1", "right", 2); !errors.Is(err, impl.ErrWindowFrozen) {
		t.Fatalf("Admit on a frozen window = %v, want ErrWindowFrozen", err)
	}
	stored, ok := w.WindowInfo("win-match-1")
	if !ok || !stored.Frozen || stored.Pending != 1 {
		t.Fatalf("WindowInfo after freeze = %+v/%v, want the frozen window untouched", stored, ok)
	}
	if _, err := w.FreezeState("win-ghost"); !errors.Is(err, impl.ErrWindowMissing) {
		t.Fatalf("FreezeState on an unknown window = %v, want ErrWindowMissing", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one freeze and one rejection", stats)
	}
}

func TestThawStateResumesAtCursor(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, w, "match-1", "left", 1)
	if _, err := w.FreezeState("win-match-1"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := w.ThawState("win-match-1")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen {
		t.Fatalf("ThawState = %+v, want an unfrozen window", view)
	}
	ticket := admitTurn(t, w, "match-1", "right", 2)
	if ticket.Slot != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want slot two of generation one", ticket)
	}
	if _, err := w.ThawState("win-match-1"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen window = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Thawed != 1 || stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, w, "match-1", "left", 1)
	admitTurn(t, w, "match-1", "right", 2)
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Flushed != 2 || report.Pending != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed tickets", report)
	}
	if got := w.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := w.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := w.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	ticket := admitTurn(t, w, "match-1", "dash", 3)
	if ticket.Slot != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want slot one of generation two", ticket)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Pending != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want one rotation and one pending ticket", stats)
	}
}

func TestConcurrentAdmitOnDistinctStreams(t *testing.T) {
	policy := replayPolicy()
	policy.MaxWindows = 8
	w := impl.NewTurnReplayWindow(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("match-%d", n), "move-left", 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		view, ok := w.WindowInfo(fmt.Sprintf("win-match-%d", i))
		if !ok || view.Cursor != 1 || view.Pending != 1 {
			t.Fatalf("WindowInfo(win-match-%d) after the race = %+v/%v, want one admission on cursor one", i, view, ok)
		}
	}
	if stats := w.Stats(); stats.Windows != writers || stats.Admitted != writers {
		t.Fatalf("Stats() = %+v, want %d windows with one admission each", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsWindowsAndTickets(t *testing.T) {
	src := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, src, "match-1", "left", 1)
	admitTurn(t, src, "match-1", "right", 2)
	admitTurn(t, src, "match-2", "dash", 1)
	if _, err := src.Settle("match-1:1", 1); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewTurnReplayWindow(impl.ReplayPolicy{WindowTurns: 1, MaxWindows: 1, MaxPending: 1, MaxTurnSpan: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	first, ok := target.WindowInfo("win-match-1")
	if !ok || first.Pending != 1 || first.Cursor != 2 {
		t.Fatalf("WindowInfo after restore = %+v/%v, want one pending ticket on cursor two", first, ok)
	}
	pending, err := target.Pending("win-match-1")
	if err != nil || len(pending) != 1 || pending[0].Turn != 2 {
		t.Fatalf("Pending after restore = %+v/%v, want turn two", pending, err)
	}
	if stats := target.Stats(); stats.Windows != 2 || stats.Admitted != 3 || stats.Settled != 1 {
		t.Fatalf("Stats after restore = %+v, want both windows and both counters", stats)
	}
	ticket := admitTurn(t, target, "match-2", "jump", 2)
	if ticket.Slot != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want slot two of generation one", ticket)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewTurnReplayWindow(replayPolicy())
	admitTurn(t, w, "keep", "left", 1)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-replay-window"),
		[]byte("{"),
		[]byte(`{"windows":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := w.WindowInfo("win-keep")
		if !ok || view.Pending != 1 || view.Cursor != 1 {
			t.Fatalf("WindowInfo after payload %d = %+v/%v, want the untouched window", i, view, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Pending != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleAdmitMeetsP99Budget(t *testing.T) {
	policy := impl.ReplayPolicy{
		WindowTurns:   16,
		MaxWindows:    6,
		MaxPending:    24000,
		MaxTurnSpan:   1 << 20,
		CompareBudget: 48,
	}
	w := impl.NewTurnReplayWindow(policy)
	const streams = 6
	const perStream = 12000

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	durations := make([]time.Duration, 0, streams*perStream)
	for turn := 1; turn <= perStream; turn++ {
		for s := 0; s < streams; s++ {
			stream := fmt.Sprintf("match-%d", s)
			start := time.Now()
			ticket, err := w.Admit(stream, "move", uint64(turn))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s turn %d: Admit: %v", stream, turn, err)
			}
			if ticket.Slot != turn {
				t.Fatalf("%s turn %d: slot = %d, want %d", stream, turn, ticket.Slot, turn)
			}
			budget := w.Budget()
			if budget.CompareUsed <= 0 || budget.CompareUsed > policy.CompareBudget {
				t.Fatalf("%s turn %d: admission compared %d tickets, want 1..%d", stream, turn, budget.CompareUsed, policy.CompareBudget)
			}
			durations = append(durations, elapsed)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 24<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 24 MiB", streams*perStream, used)
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 35*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 35us", p99)
	}

	report, err := w.Expire(uint64(perStream + policy.WindowTurns + 10))
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != streams*perStream || report.Pending != 0 {
		t.Fatalf("Expire = %+v, want every ticket expired", report)
	}
	if stats := w.Stats(); stats.Admitted != streams*perStream || stats.Pending != 0 || stats.Windows != streams {
		t.Fatalf("Stats() = %+v, want %d admissions across %d windows", stats, streams*perStream, streams)
	}
	if count := w.CompareCount(); count <= 0 {
		t.Fatalf("CompareCount() = %d, want a positive count", count)
	}
}
