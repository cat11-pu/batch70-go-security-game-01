package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-reconnect-replay-window"
)

func reconnectPolicy() impl.ReconnectPolicy {
	return impl.ReconnectPolicy{
		MaxSessions:   4,
		MaxTickets:    32,
		MaxGap:        64,
		CompareBudget: 64,
	}
}

func fillFrame(t *testing.T, w *impl.ReconnectReplayWindow, session, player string, frame, cursor uint64) impl.FrameTicket {
	t.Helper()
	ticket, err := w.Admit(session, player, frame, cursor)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", session, player, frame, cursor, err)
	}
	return ticket
}

// Admission scenarios: a fill ticket is issued for a missing frame, one frame
// only holds one open ticket and the gap floor rejects stale or distant frames.
func TestApplyPolicyAdoptsReconnectBounds(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	next := impl.ReconnectPolicy{
		MaxSessions:   6,
		MaxTickets:    48,
		MaxGap:        128,
		CompareBudget: 96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if sessions := w.ListSessions(); len(sessions) != 0 {
		t.Fatalf("ListSessions = %+v, want none", sessions)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	cases := []impl.ReconnectPolicy{
		{MaxSessions: 0, MaxTickets: 32, MaxGap: 64, CompareBudget: 64},
		{MaxSessions: 4, MaxTickets: 0, MaxGap: 64, CompareBudget: 64},
		{MaxSessions: 4, MaxTickets: 32, MaxGap: 0, CompareBudget: 64},
		{MaxSessions: 4, MaxTickets: 32, MaxGap: 64, CompareBudget: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != reconnectPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesFrameTicketAtCursor(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	ticket := fillFrame(t, w, "match-1", "alice", 7, 5)
	want := impl.FrameTicket{
		TicketID:   "match-1:7",
		SessionID:  "match-1",
		PlayerID:   "alice",
		Frame:      7,
		Cursor:     5,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	view, ok := w.SessionInfo("match-1")
	if !ok || view.PlayerID != "alice" || view.Cursor != 5 || view.Pending != 1 || view.Generation != 1 {
		t.Fatalf("SessionInfo = %+v/%v, want one ticket on the snapshot cursor", view, ok)
	}
	budget := w.Budget()
	if budget.Pending != 1 || budget.PendingLimit != 32 || budget.CompareUsed < 1 || budget.CompareUsed > 64 {
		t.Fatalf("Budget = %+v, want one pending ticket and a bounded compare count", budget)
	}
	if stored, ok := w.TicketInfo("match-1:7"); !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	fillFrame(t, w, "match-1", "alice", 6, 5)
	view, ok = w.SessionInfo("match-1")
	if !ok || view.Cursor != 7 || view.Pending != 2 {
		t.Fatalf("SessionInfo = %+v/%v, want the cursor to advance once the fill is contiguous", view, ok)
	}
	if stats := w.Stats(); stats.Sessions != 1 || stats.Admitted != 2 || stats.Pending != 2 {
		t.Fatalf("Stats = %+v, want two admitted tickets in one session", stats)
	}
}

func TestAdmitRejectsDuplicateFrameAndStaleCursor(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	fillFrame(t, w, "match-1", "alice", 3, 1)
	if _, err := w.Admit("match-1", "alice", 3, 1); !errors.Is(err, impl.ErrFrameFilled) {
		t.Fatalf("second ticket for the same frame = %v, want ErrFrameFilled", err)
	}
	if _, err := w.Admit("match-1", "alice", 1, 1); !errors.Is(err, impl.ErrFrameStale) {
		t.Fatalf("frame on the snapshot cursor = %v, want ErrFrameStale", err)
	}
	if _, err := w.Admit("match-1", "alice", 0, 1); !errors.Is(err, impl.ErrFrameStale) {
		t.Fatalf("frame behind the snapshot cursor = %v, want ErrFrameStale", err)
	}
	if view, ok := w.SessionInfo("match-1"); !ok || view.Pending != 1 || view.Cursor != 1 {
		t.Fatalf("SessionInfo = %+v/%v, want one pending ticket on the original cursor", view, ok)
	}
	if stats := w.Stats(); stats.Rejected != 3 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want three rejections and one admission", stats)
	}
}

func TestAdmitRejectsFramesOutsideGapSpan(t *testing.T) {
	policy := reconnectPolicy()
	policy.MaxGap = 8
	w := impl.NewReconnectReplayWindow(policy)
	fillFrame(t, w, "match-1", "alice", 2, 1)
	if _, err := w.Admit("match-1", "alice", 11, 2); !errors.Is(err, impl.ErrGapSpan) {
		t.Fatalf("frame beyond the reconnect gap = %v, want ErrGapSpan", err)
	}
	ticket := fillFrame(t, w, "match-1", "alice", 10, 2)
	if ticket.Frame != 10 || ticket.Cursor != 2 {
		t.Fatalf("Admit at the gap edge = %+v, want frame ten from cursor two", ticket)
	}
	if view, ok := w.SessionInfo("match-1"); !ok || view.Cursor != 2 || view.Pending != 2 {
		t.Fatalf("SessionInfo = %+v/%v, want two pending tickets and an unfilled gap", view, ok)
	}
	if stats := w.Stats(); stats.Rejected != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one rejection and two admissions", stats)
	}
}

// Replay scenarios: pending frames come back in frame order and the replay
// pass never returns frames already covered by the cursor.
func TestReplayReturnsMissingFramesInOrder(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	fillFrame(t, w, "match-1", "alice", 4, 1)
	fillFrame(t, w, "match-1", "alice", 2, 1)
	fillFrame(t, w, "match-1", "alice", 3, 1)
	batch, err := w.Replay("match-1", 2)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if batch.SessionID != "match-1" || batch.From != 2 || batch.Cursor != 4 || len(batch.Frames) != 3 {
		t.Fatalf("Replay = %+v, want three frames from two to four", batch)
	}
	for i, frame := range batch.Frames {
		if frame.Frame != uint64(i+2) {
			t.Fatalf("Replay frame %d = %d, want %d", i, frame.Frame, i+2)
		}
	}
	if batch.Compared < 1 || batch.Compared > 64 {
		t.Fatalf("Replay compared %d records, want 1..64", batch.Compared)
	}
	pending, err := w.Pending("match-1")
	if err != nil || len(pending) != 3 || pending[0].Frame != 2 {
		t.Fatalf("Pending = %+v/%v, want three frames starting at two", pending, err)
	}
	tickets, err := w.TicketsFor("match-1")
	if err != nil || len(tickets) != 3 {
		t.Fatalf("TicketsFor = %+v/%v, want three tickets", tickets, err)
	}
	if _, err := w.Replay("match-ghost", 1); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("Replay on an unknown session = %v, want ErrSessionMissing", err)
	}
	if _, err := w.Pending("match-ghost"); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("Pending on an unknown session = %v, want ErrSessionMissing", err)
	}
}

func TestSettleCompletesFrameOnce(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	fillFrame(t, w, "match-1", "alice", 5, 4)
	receipt, err := w.Settle("match-1:5", 5)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "match-1:5",
		SessionID:  "match-1",
		Frame:      5,
		Cursor:     5,
		Generation: 1,
		Pending:    0,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if view, ok := w.SessionInfo("match-1"); !ok || view.Cursor != 5 || view.Pending != 0 {
		t.Fatalf("SessionInfo = %+v/%v, want the cursor on the settled frame", view, ok)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Pending != 0 {
		t.Fatalf("Stats = %+v, want one settled ticket", stats)
	}
}

func TestSettleRejectsReplayAndMismatchedFrame(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	fillFrame(t, w, "match-1", "alice", 5, 4)
	if _, err := w.Settle("match-1:5", 5); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.Settle("match-1:5", 5); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle("match-1:404", 404); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	fillFrame(t, w, "match-1", "alice", 6, 5)
	if _, err := w.Settle("match-1:6", 7); !errors.Is(err, impl.ErrFrameStale) {
		t.Fatalf("Settle with a mismatched frame = %v, want ErrFrameStale", err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Pending != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one settled ticket and two rejections", stats)
	}
}

func TestReconnectSkipsStaleFramesAtSnapshotCursor(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	fillFrame(t, w, "match-1", "alice", 2, 1)
	fillFrame(t, w, "match-1", "alice", 3, 1)
	fillFrame(t, w, "match-1", "alice", 4, 1)
	view, err := w.Reconnect("match-1", 3)
	if err != nil {
		t.Fatalf("Reconnect: %v", err)
	}
	if view.SessionID != "match-1" || view.PlayerID != "alice" || view.SnapshotCursor != 3 || view.Cursor != 3 || view.Pending != 1 || view.Skipped != 2 {
		t.Fatalf("Reconnect = %+v, want two frames skipped and frame four kept", view)
	}
	pending, err := w.Pending("match-1")
	if err != nil || len(pending) != 1 || pending[0].Frame != 4 {
		t.Fatalf("Pending after reconnect = %+v/%v, want frame four only", pending, err)
	}
	if _, err := w.Reconnect("match-1", 2); !errors.Is(err, impl.ErrFrameStale) {
		t.Fatalf("reconnect behind the current cursor = %v, want ErrFrameStale", err)
	}
	if _, err := w.Reconnect("match-ghost", 1); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("reconnect of an unknown session = %v, want ErrSessionMissing", err)
	}
	fillFrame(t, w, "match-1", "alice", 5, 3)
	if view, ok := w.SessionInfo("match-1"); !ok || view.Cursor != 5 || view.Pending != 2 {
		t.Fatalf("SessionInfo after reconnect = %+v/%v, want the fill to continue from five", view, ok)
	}
}

func TestExpireSkipsFramesBelowCursor(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	fillFrame(t, w, "match-1", "alice", 2, 1)
	fillFrame(t, w, "match-1", "alice", 3, 1)
	fillFrame(t, w, "match-1", "alice", 4, 1)
	sweep, err := w.Expire(3)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if sweep.Cursor != 3 || sweep.Sessions != 1 || sweep.Expired != 2 || sweep.Pending != 1 || sweep.Generation != 1 {
		t.Fatalf("Expire = %+v, want frames two and three skipped", sweep)
	}
	pending, err := w.Pending("match-1")
	if err != nil || len(pending) != 1 || pending[0].Frame != 4 {
		t.Fatalf("Pending after expiry = %+v/%v, want frame four", pending, err)
	}
	again, err := w.Expire(3)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 0 || again.Pending != 1 {
		t.Fatalf("second Expire = %+v, want nothing more skipped", again)
	}
	if stats := w.Stats(); stats.Expired != 2 || stats.Pending != 1 {
		t.Fatalf("Stats = %+v, want two expired frames", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	fillFrame(t, w, "match-1", "alice", 2, 1)
	fillFrame(t, w, "match-1", "alice", 3, 1)
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Sessions != 1 || report.Released != 2 || report.Pending != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two tickets released", report)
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
	ticket := fillFrame(t, w, "match-1", "alice", 2, 1)
	if ticket.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", ticket)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Pending != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one rotation and one pending ticket", stats)
	}
}

func TestFreezeThawStopsReplayAndSettlement(t *testing.T) {
	w := impl.NewReconnectReplayWindow(reconnectPolicy())
	ticket := fillFrame(t, w, "match-1", "alice", 2, 1)
	frozen, err := w.FreezeState("match-1", "handoff")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Pending != 1 || frozen.SessionID != "match-1" {
		t.Fatalf("FreezeState = %+v, want a frozen session with one pending ticket", frozen)
	}
	if _, err := w.Admit("match-1", "alice", 3, 2); !errors.Is(err, impl.ErrSessionFrozen) {
		t.Fatalf("Admit on a frozen session = %v, want ErrSessionFrozen", err)
	}
	if _, err := w.Settle(ticket.TicketID, 2); !errors.Is(err, impl.ErrSessionFrozen) {
		t.Fatalf("Settle on a frozen session = %v, want ErrSessionFrozen", err)
	}
	if _, err := w.Replay("match-1", 2); !errors.Is(err, impl.ErrSessionFrozen) {
		t.Fatalf("Replay on a frozen session = %v, want ErrSessionFrozen", err)
	}
	if _, err := w.FreezeState("match-ghost", "handoff"); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("FreezeState on an unknown session = %v, want ErrSessionMissing", err)
	}
	thawed, err := w.ThawState("match-1", "resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Pending != 1 {
		t.Fatalf("ThawState = %+v, want the pending ticket kept", thawed)
	}
	fillFrame(t, w, "match-1", "alice", 3, 2)
	if _, err := w.ThawState("match-1", "resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery and concurrency scenarios: a snapshot resumes on another instance,
// malformed payloads are rejected atomically and different sessions admit
// independently.
func TestSnapshotRestoreKeepsCursorsAndTickets(t *testing.T) {
	src := impl.NewReconnectReplayWindow(reconnectPolicy())
	fillFrame(t, src, "match-1", "alice", 2, 1)
	fillFrame(t, src, "match-1", "alice", 3, 1)
	fillFrame(t, src, "match-2", "bob", 5, 4)
	if _, err := src.Settle("match-1:2", 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	payload, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewReconnectReplayWindow(impl.ReconnectPolicy{MaxSessions: 1, MaxTickets: 1, MaxGap: 1, CompareBudget: 1})
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != 1 {
		t.Fatalf("Generation after restore = %d, want 1", got)
	}
	first, ok := target.SessionInfo("match-1")
	if !ok || first.Pending != 1 || first.Cursor != 3 {
		t.Fatalf("SessionInfo after restore = %+v/%v, want one pending frame on cursor three", first, ok)
	}
	second, ok := target.SessionInfo("match-2")
	if !ok || second.Pending != 1 || second.Cursor != 4 {
		t.Fatalf("SessionInfo after restore = %+v/%v, want the second session on cursor four", second, ok)
	}
	pending, err := target.Pending("match-1")
	if err != nil || len(pending) != 1 || pending[0].Frame != 3 {
		t.Fatalf("Pending after restore = %+v/%v, want frame three", pending, err)
	}
	if stats := target.Stats(); stats.Sessions != 2 || stats.Admitted != 3 || stats.Settled != 1 {
		t.Fatalf("Stats after restore = %+v, want both sessions and both counters", stats)
	}
	for i, bad := range [][]byte{nil, {}, []byte("not-a-reconnect-window"), []byte("{")} {
		if err := target.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		view, ok := target.SessionInfo("match-2")
		if !ok || view.Pending != 1 || view.Cursor != 4 {
			t.Fatalf("SessionInfo after payload %d = %+v/%v, want the untouched session", i, view, ok)
		}
	}
}

func TestConcurrentDistinctSessionsAdmitIndependently(t *testing.T) {
	policy := reconnectPolicy()
	policy.MaxSessions = 8
	policy.MaxTickets = 8
	w := impl.NewReconnectReplayWindow(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("match-%d", n), fmt.Sprintf("player-%d", n), 1, 0)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		view, ok := w.SessionInfo(fmt.Sprintf("match-%d", i))
		if !ok || view.Cursor != 1 || view.Pending != 1 {
			t.Fatalf("SessionInfo(match-%d) after the race = %+v/%v, want one frame on cursor one", i, view, ok)
		}
	}
	if stats := w.Stats(); stats.Sessions != writers || stats.Admitted != writers || stats.Pending != writers {
		t.Fatalf("Stats = %+v, want %d sessions with one admission each", stats, writers)
	}
}

// Wide scale: admission and replay must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideReconnectWindowMeetsP99AndMemoryBudget(t *testing.T) {
	const (
		streams       = 4
		maxCompare    = 16
		p99Ceiling    = 40 * time.Microsecond
		memoryCeiling = 32 << 20
	)
	for _, total := range []int{20000, 40000} {
		perStream := total / streams
		policy := impl.ReconnectPolicy{
			MaxSessions:   streams,
			MaxTickets:    total,
			MaxGap:        1 << 20,
			CompareBudget: maxCompare,
		}
		w := impl.NewReconnectReplayWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)

		durations := make([]time.Duration, 0, total)
		for frame := 1; frame <= perStream; frame++ {
			for s := 0; s < streams; s++ {
				session := fmt.Sprintf("match-%d", s)
				start := time.Now()
				ticket, err := w.Admit(session, "player", uint64(frame), uint64(frame-1))
				elapsed := time.Since(start)
				if err != nil {
					t.Fatalf("%s frame %d: Admit: %v", session, frame, err)
				}
				if ticket.Frame != uint64(frame) || ticket.Generation != 1 {
					t.Fatalf("%s frame %d: ticket = %+v, want the current frame of generation one", session, frame, ticket)
				}
				budget := w.Budget()
				if budget.CompareUsed < 1 || budget.CompareUsed > maxCompare {
					t.Fatalf("%s frame %d: admission compared %d frames, want 1..%d", session, frame, budget.CompareUsed, maxCompare)
				}
				durations = append(durations, elapsed)
			}
		}

		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > memoryCeiling {
			t.Fatalf("%d frames use %d bytes, want at most %d bytes", total, used, memoryCeiling)
		}

		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > p99Ceiling {
			t.Fatalf("%d frames p99 admission = %v, want at most %v", total, p99, p99Ceiling)
		}

		sweep, err := w.Expire(uint64(perStream + 10))
		if err != nil {
			t.Fatalf("%d frames: Expire: %v", total, err)
		}
		if sweep.Expired != total || sweep.Pending != 0 {
			t.Fatalf("%d frames: Expire = %+v, want every frame skipped", total, sweep)
		}
		if stats := w.Stats(); stats.Admitted != int64(total) || stats.Pending != 0 || stats.Sessions != streams {
			t.Fatalf("%d frames: Stats = %+v, want %d admissions across %d sessions", total, stats, total, streams)
		}
	}
}
