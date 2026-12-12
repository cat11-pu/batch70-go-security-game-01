package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-tick-budget-window"
)

func tickPolicy() impl.TickPolicy {
	return impl.TickPolicy{
		WindowFrames:    16,
		MaxFrames:       8,
		MaxTasks:        64,
		FrameBudget:     100,
		CriticalReserve: 20,
		CompareBudget:   48,
	}
}

func admitTask(t *testing.T, w *impl.TickBudgetWindow, frame int, task string, estimate int, critical bool) impl.TaskTicket {
	t.Helper()
	ticket, err := w.Admit(frame, task, estimate, critical)
	if err != nil {
		t.Fatalf("Admit(%d,%q,%d,%v): %v", frame, task, estimate, critical, err)
	}
	return ticket
}

func settleTask(t *testing.T, w *impl.TickBudgetWindow, ticketID string, actual int) impl.SettleReceipt {
	t.Helper()
	receipt, err := w.Settle(ticketID, actual)
	if err != nil {
		t.Fatalf("Settle(%q,%d): %v", ticketID, actual, err)
	}
	return receipt
}

func TestApplyPolicyAdoptsTickBounds(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	want := impl.TickPolicy{
		WindowFrames:    24,
		MaxFrames:       12,
		MaxTasks:        128,
		FrameBudget:     200,
		CriticalReserve: 40,
		CompareBudget:   32,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	badBudget := want
	badBudget.FrameBudget = 0
	if err := w.ApplyPolicy(badBudget); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero frame budget = %v, want ErrInvalidArgument", err)
	}
	badFrames := want
	badFrames.WindowFrames = -1
	if err := w.ApplyPolicy(badFrames); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with negative frames = %v, want ErrInvalidArgument", err)
	}
	badCompare := want
	badCompare.CompareBudget = 0
	if err := w.ApplyPolicy(badCompare); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	badReserve := want
	badReserve.CriticalReserve = want.FrameBudget
	if err := w.ApplyPolicy(badReserve); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a full critical reserve = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := w.ListFrames(); len(list) != 0 {
		t.Fatalf("ListFrames() = %+v, want none", list)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitReservesFrameBudget(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	ticket := admitTask(t, w, 0, "shadow", 30, true)
	want := impl.TaskTicket{
		TicketID:   "0/shadow",
		Frame:      0,
		TaskID:     "shadow",
		Estimate:   30,
		Critical:   true,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := w.TicketInfo("0/shadow")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	view, ok := w.FrameInfo(0)
	if !ok || view.Frame != 0 || view.Generation != 1 || view.Tasks != 1 || view.Reserved != 30 || view.Spent != 0 || view.Remaining != 70 {
		t.Fatalf("FrameInfo = %+v/%v, want one reserved task with 70 left", view, ok)
	}
	if view.Frozen || view.Closed || view.Dropped != 0 {
		t.Fatalf("FrameInfo = %+v, want a running frame with no drops", view)
	}
	remaining, ok := w.RemainingBudget(0)
	if !ok || remaining != 70 {
		t.Fatalf("RemainingBudget = %d/%v, want 70", remaining, ok)
	}
	if list := w.ListFrames(); len(list) != 1 || list[0].Frame != 0 {
		t.Fatalf("ListFrames() = %+v, want the frame zero window", list)
	}
}

func TestAdmitRejectsDuplicateTaskOnFrame(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "shadow", 30, true)
	if _, err := w.Admit(0, "shadow", 5, true); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("repeated task = %v, want ErrTaskExists", err)
	}
	if _, err := w.Admit(0, "idle", 0, true); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero estimate = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit(0, "walk", -4, true); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative estimate = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit(0, "heavy", 101, true); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("estimate above the frame budget = %v, want ErrBudgetExhausted", err)
	}
	if _, err := w.Admit(1, "shadow", 30, true); err != nil {
		t.Fatalf("the same task on another frame = %v, want no error", err)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 4 || stats.Frames != 2 || stats.Tasks != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and four rejected", stats)
	}
}

func TestAdmitRespectsCriticalReserve(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "shadow", 30, true)
	if _, err := w.Admit(0, "crowd", 60, false); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("ordinary task eating the critical reserve = %v, want ErrBudgetExhausted", err)
	}
	admitTask(t, w, 0, "crowd", 50, false)
	if remaining, ok := w.RemainingBudget(0); !ok || remaining != 20 {
		t.Fatalf("RemainingBudget = %d/%v, want 20", remaining, ok)
	}
	if _, err := w.Admit(0, "spark", 1, false); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("ordinary task below the reserve = %v, want ErrBudgetExhausted", err)
	}
	admitTask(t, w, 0, "spark", 20, true)
	view, ok := w.FrameInfo(0)
	if !ok || view.Reserved != 100 || view.Remaining != 0 {
		t.Fatalf("FrameInfo = %+v/%v, want a fully reserved frame", view, ok)
	}
	if stats := w.Stats(); stats.Admitted != 3 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want three admitted and two rejected", stats)
	}
}

func TestSettleChargesActualCost(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "shadow", 30, true)
	receipt := settleTask(t, w, "0/shadow", 25)
	want := impl.SettleReceipt{
		TicketID:   "0/shadow",
		Frame:      0,
		TaskID:     "shadow",
		Spent:      25,
		Remaining:  75,
		Generation: 1,
		Settled:    1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	view, ok := w.FrameInfo(0)
	if !ok || view.Tasks != 1 || view.Reserved != 0 || view.Spent != 25 || view.Remaining != 75 {
		t.Fatalf("FrameInfo = %+v/%v, want 25 spent and 75 left", view, ok)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Tasks != 1 {
		t.Fatalf("Stats() = %+v, want one settled ticket", stats)
	}
}

func TestSettleConsumesTicketOnce(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "shadow", 30, true)
	settleTask(t, w, "0/shadow", 20)
	if _, err := w.Settle("0/shadow", 5); !errors.Is(err, impl.ErrTaskSettled) {
		t.Fatalf("second Settle = %v, want ErrTaskSettled", err)
	}
	if _, err := w.Settle("0/missing", 5); !errors.Is(err, impl.ErrTaskMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTaskMissing", err)
	}
	tickets, err := w.TicketsFor(0)
	if err != nil || len(tickets) != 1 || !tickets[0].Settled {
		t.Fatalf("TicketsFor = %+v/%v, want one settled ticket", tickets, err)
	}
	if pending, err := w.Pending(0); err != nil || len(pending) != 0 {
		t.Fatalf("Pending = %+v/%v, want none", pending, err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Tasks != 1 {
		t.Fatalf("Stats() = %+v, want one settled ticket", stats)
	}
}

func TestSettleRejectsOverBudgetActual(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "heavy", 30, true)
	if _, err := w.Settle("0/heavy", 101); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("Settle above the frame budget = %v, want ErrBudgetExhausted", err)
	}
	view, ok := w.FrameInfo(0)
	if !ok || view.Spent != 0 || view.Reserved != 30 || view.Remaining != 70 {
		t.Fatalf("FrameInfo = %+v/%v, want the rejected ticket still pending", view, ok)
	}
	pending, err := w.Pending(0)
	if err != nil || len(pending) != 1 || pending[0].TicketID != "0/heavy" {
		t.Fatalf("Pending = %+v/%v, want the rejected ticket still pending", pending, err)
	}
	if stats := w.Stats(); stats.Settled != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want no settlement and one rejection", stats)
	}
	receipt := settleTask(t, w, "0/heavy", 70)
	if receipt.Spent != 70 || receipt.Remaining != 30 {
		t.Fatalf("Settle after recovery = %+v, want 70 spent and 30 left", receipt)
	}
}

func TestExpireDropsOverrunTasks(t *testing.T) {
	policy := tickPolicy()
	policy.WindowFrames = 4
	w := impl.NewTickBudgetWindow(policy)
	admitTask(t, w, 0, "a", 10, true)
	admitTask(t, w, 0, "b", 10, true)
	report, err := w.Expire(10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Dropped != 2 || report.Closed != 1 || report.Frames != 0 || report.Tasks != 0 {
		t.Fatalf("Expire = %+v, want two dropped tickets and one closed frame", report)
	}
	view, ok := w.FrameInfo(0)
	if !ok || !view.Closed || view.Tasks != 0 || view.Dropped != 2 {
		t.Fatalf("FrameInfo after expiry = %+v/%v, want a closed frame with two drops", view, ok)
	}
	again, err := w.Expire(10)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Dropped != 0 || again.Closed != 0 || again.Frames != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to drop", again)
	}
	if stats := w.Stats(); stats.Expired != 2 || stats.Tasks != 0 {
		t.Fatalf("Stats() = %+v, want two expired tickets", stats)
	}
	compact, err := w.Compact(10)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if compact.Closed != 1 || compact.Frames != 0 {
		t.Fatalf("Compact = %+v, want the closed frame folded away", compact)
	}
	if _, ok := w.FrameInfo(0); ok {
		t.Fatal("FrameInfo reported a compacted frame")
	}
}

func TestExpireKeepsRunningFrames(t *testing.T) {
	policy := tickPolicy()
	policy.WindowFrames = 8
	w := impl.NewTickBudgetWindow(policy)
	admitTask(t, w, 0, "a", 10, true)
	settleTask(t, w, "0/a", 5)
	admitTask(t, w, 2, "b", 10, true)
	kept, err := w.Expire(7)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if kept.Dropped != 0 || kept.Closed != 0 || kept.Frames != 2 || kept.Tasks != 2 {
		t.Fatalf("Expire = %+v, want both running frames kept", kept)
	}
	closed, err := w.Expire(8)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if closed.Dropped != 0 || closed.Closed != 1 || closed.Frames != 1 || closed.Tasks != 1 {
		t.Fatalf("second Expire = %+v, want the settled frame closed", closed)
	}
	if view, ok := w.FrameInfo(0); !ok || !view.Closed {
		t.Fatalf("FrameInfo(0) = %+v/%v, want a closed frame", view, ok)
	}
	if view, ok := w.FrameInfo(2); !ok || view.Closed {
		t.Fatalf("FrameInfo(2) = %+v/%v, want a running frame", view, ok)
	}
}

func TestFreezeStateKeepsOnlyCriticalTasks(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "shadow", 20, true)
	admitTask(t, w, 0, "fx", 30, false)
	view, err := w.FreezeState(0)
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Dropped != 1 || view.Tasks != 1 {
		t.Fatalf("FreezeState = %+v, want one ordinary ticket dropped", view)
	}
	if dropped, ok := w.TicketInfo("0/fx"); !ok || !dropped.Dropped {
		t.Fatalf("TicketInfo(0/fx) = %+v/%v, want a dropped ticket", dropped, ok)
	}
	if _, err := w.Admit(0, "spark", 5, false); !errors.Is(err, impl.ErrFrameFrozen) {
		t.Fatalf("ordinary Admit on a frozen frame = %v, want ErrFrameFrozen", err)
	}
	admitTask(t, w, 0, "probe", 10, true)
	if _, err := w.Settle("0/fx", 5); !errors.Is(err, impl.ErrTaskDropped) {
		t.Fatalf("Settle on a dropped ticket = %v, want ErrTaskDropped", err)
	}
	receipt := settleTask(t, w, "0/shadow", 15)
	if receipt.Spent != 15 || receipt.Remaining != 75 {
		t.Fatalf("Settle on a critical ticket = %+v, want 15 spent and 75 left", receipt)
	}
	if _, err := w.FreezeState(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("FreezeState on a frozen frame = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.FreezeState(99); !errors.Is(err, impl.ErrFrameMissing) {
		t.Fatalf("FreezeState on an unknown frame = %v, want ErrFrameMissing", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Dropped != 1 || stats.Admitted != 3 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one freeze and one drop", stats)
	}
}

func TestThawStateResumesAdmission(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "shadow", 10, true)
	if _, err := w.FreezeState(0); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := w.ThawState(0)
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || view.Dropped != 0 {
		t.Fatalf("ThawState = %+v, want an unfrozen frame", view)
	}
	ticket := admitTask(t, w, 0, "spark", 5, false)
	if ticket.TicketID != "0/spark" || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want the spark ticket of generation one", ticket)
	}
	if _, err := w.ThawState(0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen frame = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Thawed != 1 || stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "a", 10, true)
	admitTask(t, w, 1, "b", 10, true)
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Frames != 0 || report.Closed != 2 || report.Dropped != 2 || report.Tasks != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed frames", report)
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
	ticket := admitTask(t, w, 0, "c", 5, true)
	if ticket.TicketID != "0/c" || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want the first ticket of generation two", ticket)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Tasks != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one live ticket", stats)
	}
}

func TestFrameInfoReportsSpentAndRemaining(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 3, "a", 30, true)
	admitTask(t, w, 3, "b", 20, false)
	settleTask(t, w, "3/a", 25)
	view, ok := w.FrameInfo(3)
	if !ok || view.Tasks != 2 || view.Reserved != 20 || view.Spent != 25 || view.Remaining != 55 {
		t.Fatalf("FrameInfo = %+v/%v, want 25 spent and 55 left", view, ok)
	}
	if _, ok := w.FrameInfo(99); ok {
		t.Fatal("FrameInfo reported an unknown frame")
	}
	admitTask(t, w, 0, "c", 5, true)
	admitTask(t, w, 2, "d", 5, true)
	list := w.ListFrames()
	if len(list) != 3 {
		t.Fatalf("ListFrames returned %d frames, want 3", len(list))
	}
	want := []int{0, 2, 3}
	for i, frame := range want {
		if list[i].Frame != frame {
			t.Fatalf("ListFrames[%d] = %d, want %d", i, list[i].Frame, frame)
		}
	}
}

func TestConcurrentSettleDistinctTickets(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	const writers = 8
	const taskCost = 5
	for i := 0; i < writers; i++ {
		admitTask(t, w, 0, fmt.Sprintf("task-%d", i), taskCost, true)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Settle(fmt.Sprintf("0/task-%d", n), taskCost)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Settle: %v", i, err)
		}
	}
	view, ok := w.FrameInfo(0)
	if !ok || view.Spent != writers*taskCost || view.Remaining != 100-writers*taskCost {
		t.Fatalf("FrameInfo after the race = %+v/%v, want %d spent", view, ok, writers*taskCost)
	}
	if stats := w.Stats(); stats.Settled != writers || stats.Tasks != writers {
		t.Fatalf("Stats() = %+v, want %d settled tickets", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsSpent(t *testing.T) {
	src := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, src, 0, "a", 30, true)
	settleTask(t, src, "0/a", 12)
	admitTask(t, src, 1, "b", 20, true)
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewTickBudgetWindow(impl.TickPolicy{WindowFrames: 1, MaxFrames: 1, MaxTasks: 1, FrameBudget: 1, CriticalReserve: 0, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	spent, ok := target.FrameInfo(0)
	if !ok || spent.Spent != 12 || spent.Reserved != 0 || spent.Remaining != 88 || spent.Tasks != 1 {
		t.Fatalf("FrameInfo(0) after restore = %+v/%v, want 12 spent and 88 left", spent, ok)
	}
	reserved, ok := target.FrameInfo(1)
	if !ok || reserved.Reserved != 20 || reserved.Spent != 0 || reserved.Remaining != 80 {
		t.Fatalf("FrameInfo(1) after restore = %+v/%v, want 20 reserved", reserved, ok)
	}
	if stats := target.Stats(); stats.Admitted != 2 || stats.Settled != 1 || stats.Tasks != 2 {
		t.Fatalf("Stats after restore = %+v, want two admissions and one settlement", stats)
	}
	admitTask(t, target, 0, "c", 5, true)
	after, ok := target.FrameInfo(0)
	if !ok || after.Remaining != 83 || after.Tasks != 2 {
		t.Fatalf("FrameInfo(0) after admission = %+v/%v, want 83 left", after, ok)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewTickBudgetWindow(tickPolicy())
	admitTask(t, w, 0, "keep", 30, true)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-tick-window"),
		[]byte("{"),
		[]byte(`{"frames":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := w.FrameInfo(0)
		if !ok || view.Tasks != 1 || view.Reserved != 30 || view.Remaining != 70 {
			t.Fatalf("FrameInfo after payload %d = %+v/%v, want the untouched frame", i, view, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Tasks != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleTickSettleP99(t *testing.T) {
	policy := impl.TickPolicy{
		WindowFrames:    4096,
		MaxFrames:       2400,
		MaxTasks:        90000,
		FrameBudget:     1000,
		CriticalReserve: 100,
		CompareBudget:   48,
	}
	w := impl.NewTickBudgetWindow(policy)
	const frames = 2400
	const perFrame = 37
	const taskCost = 1

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	for frame := 0; frame < frames; frame++ {
		for i := 0; i < perFrame; i++ {
			admitTask(t, w, frame, fmt.Sprintf("task-%03d", i), taskCost, false)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 28<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 28 MiB", frames*perFrame, used)
	}

	durations := make([]time.Duration, 0, frames*perFrame)
	for frame := 0; frame < frames; frame++ {
		for i := 0; i < perFrame; i++ {
			ticketID := fmt.Sprintf("%d/task-%03d", frame, i)
			start := time.Now()
			receipt, err := w.Settle(ticketID, taskCost)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s: Settle: %v", ticketID, err)
			}
			if receipt.Spent != taskCost {
				t.Fatalf("%s: spent = %d, want %d", ticketID, receipt.Spent, taskCost)
			}
			used, limit := w.CompareBudget()
			if limit != int64(policy.CompareBudget) {
				t.Fatalf("%s: compare limit = %d, want %d", ticketID, limit, policy.CompareBudget)
			}
			if used <= 0 || used > limit {
				t.Fatalf("%s: settlement compared %d tickets, want 1..%d", ticketID, used, limit)
			}
			durations = append(durations, elapsed)
		}
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 160*time.Microsecond {
		t.Fatalf("p99 settlement = %v, want at most 160us", p99)
	}

	if stats := w.Stats(); stats.Admitted != frames*perFrame || stats.Settled != frames*perFrame || stats.Tasks != frames*perFrame || stats.Frames != frames {
		t.Fatalf("Stats() = %+v, want %d tickets on %d frames", stats, frames*perFrame, frames)
	}
	remaining, ok := w.RemainingBudget(0)
	if !ok || remaining != policy.FrameBudget-perFrame*taskCost {
		t.Fatalf("RemainingBudget(0) = %d/%v, want %d", remaining, ok, policy.FrameBudget-perFrame*taskCost)
	}
}
