package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-input-buffer-window"
)

func inputPolicy() impl.InputPolicy {
	return impl.InputPolicy{
		WindowFrames:  8,
		MaxWindows:    4,
		MaxPending:    32,
		MaxSeqSpan:    64,
		CompareBudget: 64,
	}
}

func admitEvent(t *testing.T, b *impl.InputBufferWindow, device, key string, seq uint64) impl.InputTicket {
	t.Helper()
	ticket, err := b.Admit(device, key, seq)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d): %v", device, key, seq, err)
	}
	return ticket
}

func TestApplyPolicyAdoptsInputBounds(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	want := impl.InputPolicy{
		WindowFrames:  16,
		MaxWindows:    6,
		MaxPending:    512,
		MaxSeqSpan:    128,
		CompareBudget: 96,
	}
	if err := b.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := b.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	bad := want
	bad.CompareBudget = 0
	if err := b.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := b.Policy(); got != want {
		t.Fatalf("Policy() after a rejected ApplyPolicy = %+v, want the previous bounds %+v", got, want)
	}
	if views := b.ListWindows(); len(views) != 0 {
		t.Fatalf("ListWindows() = %+v, want none", views)
	}
	if got := b.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitIssuesWindowTicket(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	ticket := admitEvent(t, b, "pad-1", "dpad-left", 7)
	want := impl.InputTicket{
		TicketID:   "pad-1:7",
		WindowID:   "win-pad-1",
		DeviceID:   "pad-1",
		Key:        "dpad-left",
		Seq:        7,
		Frame:      1,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := b.TicketInfo("pad-1:7")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	wantView := impl.WindowView{
		WindowID:   "win-pad-1",
		DeviceID:   "pad-1",
		Frame:      1,
		Generation: 1,
		Pending:    1,
	}
	view, ok := b.WindowInfo("win-pad-1")
	if !ok || view != wantView {
		t.Fatalf("WindowInfo = %+v/%v, want %+v", view, ok, wantView)
	}
	if list := b.ListWindows(); len(list) != 1 || list[0] != wantView {
		t.Fatalf("ListWindows() = %+v, want the admitted window", list)
	}
}

func TestAdmitRejectsReplayedAndSkewedSequences(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, b, "pad-1", "dpad-left", 10)
	if _, err := b.Admit("pad-1", "dpad-left", 10); !errors.Is(err, impl.ErrSeqStale) {
		t.Fatalf("Admit with the same sequence = %v, want ErrSeqStale", err)
	}
	if _, err := b.Admit("pad-1", "dpad-left", 9); !errors.Is(err, impl.ErrSeqStale) {
		t.Fatalf("Admit with a smaller sequence = %v, want ErrSeqStale", err)
	}
	if _, err := b.Admit("pad-1", "dpad-left", 10+64+1); !errors.Is(err, impl.ErrSeqSpan) {
		t.Fatalf("Admit outside the sequence span = %v, want ErrSeqSpan", err)
	}
	next := admitEvent(t, b, "pad-1", "dpad-right", 11)
	if next.Frame != 2 {
		t.Fatalf("second admitted ticket frame = %d, want 2", next.Frame)
	}
	if stats := b.Stats(); stats.Admitted != 2 || stats.Rejected != 3 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and three rejected", stats)
	}
}

func TestWindowInfoTracksPendingPerWindow(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, b, "pad-1", "left", 1)
	admitEvent(t, b, "pad-1", "right", 2)
	admitEvent(t, b, "pad-2", "left", 1)
	first, ok := b.WindowInfo("win-pad-1")
	if !ok || first.Pending != 2 || first.Frame != 2 || first.DeviceID != "pad-1" {
		t.Fatalf("WindowInfo(win-pad-1) = %+v/%v, want two pending tickets on frame two", first, ok)
	}
	second, ok := b.WindowInfo("win-pad-2")
	if !ok || second.Pending != 1 || second.Frame != 1 {
		t.Fatalf("WindowInfo(win-pad-2) = %+v/%v, want one pending ticket on frame one", second, ok)
	}
	if _, ok := b.WindowInfo("win-ghost"); ok {
		t.Fatal("WindowInfo(win-ghost) reported an unknown window")
	}
	list := b.ListWindows()
	if len(list) != 2 || list[0].WindowID != "win-pad-1" || list[1].WindowID != "win-pad-2" {
		t.Fatalf("ListWindows() = %+v, want two windows ordered by identifier", list)
	}
	if stats := b.Stats(); stats.Windows != 2 || stats.Pending != 3 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want two windows with three pending tickets", stats)
	}
}

func TestAdmitAdvancesFrameWithinBudget(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	for seq := uint64(1); seq <= 4; seq++ {
		ticket := admitEvent(t, b, "pad-1", fmt.Sprintf("key-%d", seq), seq)
		if ticket.Frame != int(seq) {
			t.Fatalf("ticket %d frame = %d, want %d", seq, ticket.Frame, seq)
		}
	}
	view, ok := b.WindowInfo("win-pad-1")
	if !ok || view.Frame != 4 || view.Pending != 4 {
		t.Fatalf("WindowInfo = %+v/%v, want frame four with four pending tickets", view, ok)
	}
	budget := b.Budget()
	if budget.Pending != 4 || budget.PendingLimit != 32 {
		t.Fatalf("Budget() = %+v, want four pending of thirty-two", budget)
	}
	if budget.CompareUsed <= 0 || budget.CompareUsed > budget.CompareLimit {
		t.Fatalf("Budget() compared %d of %d tickets, want a positive count inside the limit", budget.CompareUsed, budget.CompareLimit)
	}
}

func TestPendingListsTicketsInSequenceOrder(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, b, "pad-1", "c", 3)
	admitEvent(t, b, "pad-1", "a", 1)
	admitEvent(t, b, "pad-1", "b", 2)
	pending, err := b.Pending("win-pad-1")
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 3 {
		t.Fatalf("Pending returned %d tickets, want 3", len(pending))
	}
	for i, ticket := range pending {
		if ticket.Seq != uint64(i+1) {
			t.Fatalf("Pending[%d].Seq = %d, want %d", i, ticket.Seq, i+1)
		}
	}
	tickets, err := b.TicketsFor("pad-1")
	if err != nil || len(tickets) != 3 {
		t.Fatalf("TicketsFor = %+v/%v, want three tickets", tickets, err)
	}
	if _, err := b.Pending("win-ghost"); !errors.Is(err, impl.ErrWindowMissing) {
		t.Fatalf("Pending on an unknown window = %v, want ErrWindowMissing", err)
	}
	if seq, ok := b.OldestSeq("pad-1"); !ok || seq != 1 {
		t.Fatalf("OldestSeq = %d/%v, want sequence one", seq, ok)
	}
	if _, ok := b.OldestSeq("pad-9"); ok {
		t.Fatal("OldestSeq reported a sequence for an unknown device")
	}
}

func TestExpireDropsTicketsOutsideWindow(t *testing.T) {
	policy := inputPolicy()
	policy.WindowFrames = 4
	b := impl.NewInputBufferWindow(policy)
	admitEvent(t, b, "pad-1", "a", 1)
	admitEvent(t, b, "pad-1", "b", 2)
	admitEvent(t, b, "pad-1", "c", 3)
	report, err := b.Expire(10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 3 || report.Pending != 0 || report.Windows != 1 {
		t.Fatalf("Expire = %+v, want three tickets expired and no pending tickets", report)
	}
	again, err := b.Expire(10)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 0 {
		t.Fatalf("second Expire dropped %d tickets, want 0", again.Expired)
	}
	if list := b.ListWindows(); len(list) != 1 || list[0].Pending != 0 {
		t.Fatalf("ListWindows() = %+v, want one drained window", list)
	}
	if stats := b.Stats(); stats.Expired != 3 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want three expired tickets", stats)
	}
}

func TestExpireKeepsTicketsInsideWindow(t *testing.T) {
	policy := inputPolicy()
	policy.WindowFrames = 8
	b := impl.NewInputBufferWindow(policy)
	admitEvent(t, b, "pad-1", "a", 1)
	admitEvent(t, b, "pad-1", "b", 2)
	admitEvent(t, b, "pad-1", "c", 3)
	report, err := b.Expire(9)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 1 || report.Pending != 2 {
		t.Fatalf("Expire = %+v, want the ticket on frame one expired and two kept", report)
	}
	pending, err := b.Pending("win-pad-1")
	if err != nil || len(pending) != 2 || pending[0].Seq != 2 {
		t.Fatalf("Pending = %+v/%v, want sequences two and three", pending, err)
	}
}

func TestSettleConsumesTicketOnce(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, b, "pad-1", "jump", 5)
	receipt, err := b.Settle("pad-1:5", 5)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "pad-1:5",
		WindowID:   "win-pad-1",
		Seq:        5,
		Frame:      1,
		Generation: 1,
		Pending:    0,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if _, err := b.Settle("pad-1:5", 5); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := b.Settle("pad-1:404", 404); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	admitEvent(t, b, "pad-1", "jump", 6)
	if _, err := b.Settle("pad-1:6", 7); !errors.Is(err, impl.ErrSeqStale) {
		t.Fatalf("Settle with a mismatched sequence = %v, want ErrSeqStale", err)
	}
	if stats := b.Stats(); stats.Settled != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one settled and one pending ticket", stats)
	}
}

func TestFreezeStateRejectsAdmission(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, b, "pad-1", "left", 1)
	view, err := b.FreezeState("win-pad-1")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Pending != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window with one pending ticket", view)
	}
	if _, err := b.Admit("pad-1", "right", 2); !errors.Is(err, impl.ErrWindowFrozen) {
		t.Fatalf("Admit on a frozen window = %v, want ErrWindowFrozen", err)
	}
	stored, ok := b.WindowInfo("win-pad-1")
	if !ok || !stored.Frozen || stored.Pending != 1 {
		t.Fatalf("WindowInfo after freeze = %+v/%v, want the frozen window untouched", stored, ok)
	}
	if _, err := b.FreezeState("win-ghost"); !errors.Is(err, impl.ErrWindowMissing) {
		t.Fatalf("FreezeState on an unknown window = %v, want ErrWindowMissing", err)
	}
	if stats := b.Stats(); stats.Frozen != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one freeze and one rejection", stats)
	}
}

func TestThawStateResumesAdmission(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, b, "pad-1", "left", 1)
	if _, err := b.FreezeState("win-pad-1"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := b.ThawState("win-pad-1")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen {
		t.Fatalf("ThawState = %+v, want an unfrozen window", view)
	}
	ticket := admitEvent(t, b, "pad-1", "right", 2)
	if ticket.Frame != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want frame two of generation one", ticket)
	}
	if _, err := b.ThawState("win-pad-1"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen window = %v, want ErrInvalidArgument", err)
	}
	if stats := b.Stats(); stats.Thawed != 1 || stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, b, "pad-1", "left", 1)
	admitEvent(t, b, "pad-1", "right", 2)
	report, err := b.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Flushed != 2 || report.Pending != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed tickets", report)
	}
	if got := b.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := b.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := b.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	ticket := admitEvent(t, b, "pad-1", "jump", 3)
	if ticket.Frame != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want frame one of generation two", ticket)
	}
	if stats := b.Stats(); stats.Rotated != 1 || stats.Pending != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want one rotation and one pending ticket", stats)
	}
}

func TestConcurrentAdmitOnDistinctDevices(t *testing.T) {
	policy := inputPolicy()
	policy.MaxWindows = 8
	b := impl.NewInputBufferWindow(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = b.Admit(fmt.Sprintf("pad-%d", n), "dpad-left", 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		view, ok := b.WindowInfo(fmt.Sprintf("win-pad-%d", i))
		if !ok || view.Frame != 1 || view.Pending != 1 {
			t.Fatalf("WindowInfo(win-pad-%d) after the race = %+v/%v, want one admission on frame one", i, view, ok)
		}
	}
	if stats := b.Stats(); stats.Windows != writers || stats.Admitted != writers {
		t.Fatalf("Stats() = %+v, want %d windows with one admission each", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsWindowsAndTickets(t *testing.T) {
	src := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, src, "pad-1", "left", 1)
	admitEvent(t, src, "pad-1", "right", 2)
	admitEvent(t, src, "pad-2", "jump", 1)
	if _, err := src.Settle("pad-1:1", 1); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewInputBufferWindow(impl.InputPolicy{WindowFrames: 1, MaxWindows: 1, MaxPending: 1, MaxSeqSpan: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	first, ok := target.WindowInfo("win-pad-1")
	if !ok || first.Pending != 1 || first.Frame != 2 {
		t.Fatalf("WindowInfo after restore = %+v/%v, want one pending ticket on frame two", first, ok)
	}
	pending, err := target.Pending("win-pad-1")
	if err != nil || len(pending) != 1 || pending[0].Seq != 2 {
		t.Fatalf("Pending after restore = %+v/%v, want sequence two", pending, err)
	}
	if stats := target.Stats(); stats.Windows != 2 || stats.Admitted != 3 || stats.Settled != 1 {
		t.Fatalf("Stats after restore = %+v, want both windows and both counters", stats)
	}
	ticket := admitEvent(t, target, "pad-2", "dash", 2)
	if ticket.Frame != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want frame two of generation one", ticket)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	b := impl.NewInputBufferWindow(inputPolicy())
	admitEvent(t, b, "keep", "left", 1)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-an-input-buffer"),
		[]byte("{"),
		[]byte(`{"windows":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := b.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := b.WindowInfo("win-keep")
		if !ok || view.Pending != 1 || view.Frame != 1 {
			t.Fatalf("WindowInfo after payload %d = %+v/%v, want the untouched window", i, view, ok)
		}
		if stats := b.Stats(); stats.Admitted != 1 || stats.Pending != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleAdmitExpireMeetsP99Budget(t *testing.T) {
	policy := impl.InputPolicy{
		WindowFrames:  16,
		MaxWindows:    8,
		MaxPending:    20000,
		MaxSeqSpan:    1 << 20,
		CompareBudget: 64,
	}
	b := impl.NewInputBufferWindow(policy)
	const devices = 8
	const perDevice = 10000

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	durations := make([]time.Duration, 0, devices*perDevice)
	for seq := 1; seq <= perDevice; seq++ {
		for d := 0; d < devices; d++ {
			device := fmt.Sprintf("pad-%d", d)
			start := time.Now()
			ticket, err := b.Admit(device, "dpad", uint64(seq))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s sequence %d: Admit: %v", device, seq, err)
			}
			if ticket.Frame != seq {
				t.Fatalf("%s sequence %d: frame = %d, want %d", device, seq, ticket.Frame, seq)
			}
			budget := b.Budget()
			if budget.CompareUsed <= 0 || budget.CompareUsed > policy.CompareBudget {
				t.Fatalf("%s sequence %d: admission compared %d tickets, want 1..%d", device, seq, budget.CompareUsed, policy.CompareBudget)
			}
			durations = append(durations, elapsed)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 32<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 32 MiB", devices*perDevice, used)
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 40*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 40us", p99)
	}

	report, err := b.Expire(uint64(perDevice + policy.WindowFrames + 10))
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != devices*perDevice || report.Pending != 0 {
		t.Fatalf("Expire = %+v, want every ticket expired", report)
	}
	if stats := b.Stats(); stats.Admitted != devices*perDevice || stats.Pending != 0 || stats.Windows != devices {
		t.Fatalf("Stats() = %+v, want %d admissions across %d windows", stats, devices*perDevice, devices)
	}
	if count := b.CompareCount(); count <= 0 {
		t.Fatalf("CompareCount() = %d, want a positive count", count)
	}
}
