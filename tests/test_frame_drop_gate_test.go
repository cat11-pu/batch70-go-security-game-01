package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-frame-drop-gate"
)

func framePolicy() impl.FramePolicy {
	return impl.FramePolicy{
		Watermark:     4,
		MaxQueues:     8,
		MaxTickets:    32,
		MaxBatch:      4,
		CompareBudget: 64,
	}
}

func admitFrame(t *testing.T, g *impl.FrameDropGate, windowID, frameID string, keyframe bool, due int) impl.DeliveryTicket {
	t.Helper()
	ticket, err := g.Admit(windowID, frameID, keyframe, due)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%v,%d): %v", windowID, frameID, keyframe, due, err)
	}
	return ticket
}

// Admission scenarios: the policy is adopted, frames become delivery tickets,
// and duplicate frames never enter the same queue twice.
func TestApplyPolicyAdoptsWatermarkBounds(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	next := impl.FramePolicy{
		Watermark:     8,
		MaxQueues:     12,
		MaxTickets:    128,
		MaxBatch:      6,
		CompareBudget: 96,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
	bad := next
	bad.Watermark = 0
	if err := g.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("ApplyPolicy with a zero watermark = %v, want ErrInvalidPolicy", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy() after a rejected ApplyPolicy = %+v, want the previous bounds %+v", got, next)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if queues := g.ListQueues(); len(queues) != 0 {
		t.Fatalf("ListQueues() = %+v, want none", queues)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	cases := []impl.FramePolicy{
		{Watermark: 0, MaxQueues: 8, MaxTickets: 32, MaxBatch: 4, CompareBudget: 64},
		{Watermark: 4, MaxQueues: 0, MaxTickets: 32, MaxBatch: 4, CompareBudget: 64},
		{Watermark: 4, MaxQueues: 8, MaxTickets: 0, MaxBatch: 4, CompareBudget: 64},
		{Watermark: 4, MaxQueues: 8, MaxTickets: 32, MaxBatch: 0, CompareBudget: 64},
		{Watermark: 4, MaxQueues: 8, MaxTickets: 32, MaxBatch: 4, CompareBudget: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != framePolicy() {
		t.Fatalf("Policy() = %+v, want the original bounds after every rejection", got)
	}
	if stats := g.Stats(); stats.Admitted != 0 || stats.Rejected != int64(len(cases)) {
		t.Fatalf("Stats() = %+v, want %d rejections and no admissions", stats, len(cases))
	}
}

func TestAdmitIssuesDeliveryTicket(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	ticket := admitFrame(t, g, "win-main", "f-1", false, 90)
	want := impl.DeliveryTicket{
		TicketID:   "win-main:f-1",
		QueueID:    "win-main",
		FrameID:    "f-1",
		Position:   1,
		Due:        90,
		Keyframe:   false,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := g.TicketInfo("win-main:f-1")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	wantView := impl.QueueView{
		QueueID:    "win-main",
		WindowID:   "win-main",
		Position:   1,
		Watermark:  4,
		Pending:    1,
		Generation: 1,
	}
	view, ok := g.QueueInfo("win-main")
	if !ok || view != wantView {
		t.Fatalf("QueueInfo = %+v/%v, want %+v", view, ok, wantView)
	}
	if stats := g.Stats(); stats.Queues != 1 || stats.Pending != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want one queue with one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateFrame(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	first := admitFrame(t, g, "win-main", "f-7", false, 40)
	if _, err := g.Admit("win-main", "f-7", true, 41); !errors.Is(err, impl.ErrFrameDuplicate) {
		t.Fatalf("Admit with the same frame identifier = %v, want ErrFrameDuplicate", err)
	}
	if _, err := g.Admit("win-main", "", false, 41); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Admit with an empty frame identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("win-main", "f-8", false, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Admit with a zero due frame = %v, want ErrInvalidArgument", err)
	}
	other := admitFrame(t, g, "win-alt", "f-7", false, 42)
	if other.QueueID != "win-alt" || other.Position != 1 {
		t.Fatalf("Admit on a second window = %+v, want its own queue at position one", other)
	}
	view, ok := g.QueueInfo("win-main")
	if !ok || view.Pending != 1 || view.Position != 1 {
		t.Fatalf("QueueInfo after rejected frames = %+v/%v, want the untouched queue", view, ok)
	}
	if stats := g.Stats(); stats.Admitted != 2 || stats.Rejected != 3 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and three rejected tickets", stats)
	}
	if head, ok := g.OldestFrame("win-main"); !ok || head != first.FrameID {
		t.Fatalf("OldestFrame = %q/%v, want %q", head, ok, first.FrameID)
	}
}

func TestAdmitBatchReservesWholeQueue(t *testing.T) {
	policy := framePolicy()
	policy.Watermark = 4
	g := impl.NewFrameDropGate(policy)
	tickets, err := g.AdmitBatch("win-main", []string{"f-1", "f-2", "f-3"}, 1, 60)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(tickets) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(tickets))
	}
	for i, ticket := range tickets {
		if ticket.Position != i+1 || ticket.TicketID != fmt.Sprintf("win-main:f-%d", i+1) {
			t.Fatalf("ticket %d = %+v, want position %d", i, ticket, i+1)
		}
	}
	if !tickets[0].Keyframe || tickets[2].Keyframe {
		t.Fatalf("AdmitBatch keyframe mask = %+v, want only the first ticket marked", tickets)
	}
	if _, err := g.AdmitBatch("win-main", []string{"f-4", "f-5", "f-6"}, 0, 60); !errors.Is(err, impl.ErrQueueCap) {
		t.Fatalf("oversized batch = %v, want ErrQueueCap", err)
	}
	pending, err := g.Pending("win-main")
	if err != nil || len(pending) != 3 {
		t.Fatalf("Pending after a rejected batch = %+v/%v, want the three accepted tickets", pending, err)
	}
	if _, err := g.AdmitBatch("win-main", nil, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
}

// Watermark scenarios: the head of the queue is settled when the gate runs past
// the waterline, and expiry follows the due frame of each ticket.
func TestAdmitOverWatermarkDropsOldest(t *testing.T) {
	policy := framePolicy()
	policy.Watermark = 2
	g := impl.NewFrameDropGate(policy)
	admitFrame(t, g, "win-main", "f-1", false, 30)
	admitFrame(t, g, "win-main", "f-2", false, 31)
	admitFrame(t, g, "win-main", "f-3", false, 32)
	view, ok := g.QueueInfo("win-main")
	if !ok || view.Pending != 2 || view.Position != 3 {
		t.Fatalf("QueueInfo = %+v/%v, want two pending frames at position three", view, ok)
	}
	if head, ok := g.OldestFrame("win-main"); !ok || head != "f-2" {
		t.Fatalf("OldestFrame = %q/%v, want f-2 after the drop", head, ok)
	}
	if stats := g.Stats(); stats.Dropped != 1 || stats.Admitted != 3 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want one dropped frame and two pending", stats)
	}
	if _, err := g.Settle("win-main:f-1"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on a dropped ticket = %v, want ErrTicketMissing", err)
	}
}

func TestDropOldestSettlesHead(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	admitFrame(t, g, "win-main", "f-1", false, 20)
	admitFrame(t, g, "win-main", "f-2", true, 21)
	receipt, err := g.DropOldest("win-main")
	if err != nil {
		t.Fatalf("DropOldest: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "win-main:f-1",
		QueueID:    "win-main",
		FrameID:    "f-1",
		Position:   1,
		Dropped:    1,
		Generation: 1,
		Pending:    1,
	}
	if receipt != want {
		t.Fatalf("DropOldest = %+v, want %+v", receipt, want)
	}
	if _, err := g.DropOldest("win-ghost"); !errors.Is(err, impl.ErrQueueMissing) {
		t.Fatalf("DropOldest on an unknown queue = %v, want ErrQueueMissing", err)
	}
	if queue, err := g.DropOldest("win-main"); err != nil {
		t.Fatalf("second DropOldest: %v", err)
	} else if queue.Pending != 0 || queue.FrameID != "f-2" {
		t.Fatalf("second DropOldest = %+v, want the keyframe drained last", queue)
	}
}

func TestExpireDropsTicketsAtDue(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	admitFrame(t, g, "win-main", "f-1", false, 10)
	admitFrame(t, g, "win-main", "f-2", false, 20)
	report, err := g.Expire(10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Dropped != 1 || report.Pending != 1 || report.Queues != 1 {
		t.Fatalf("Expire = %+v, want one dropped ticket and one pending", report)
	}
	again, err := g.Expire(10)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Dropped != 0 {
		t.Fatalf("second Expire dropped %d tickets, want 0", again.Dropped)
	}
	final, err := g.Expire(21)
	if err != nil {
		t.Fatalf("final Expire: %v", err)
	}
	if final.Dropped != 1 || final.Pending != 0 {
		t.Fatalf("final Expire = %+v, want every ticket dropped", final)
	}
	if stats := g.Stats(); stats.Expired != 2 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want two expired tickets", stats)
	}
}

// Freeze and rotation scenarios: a frozen gate only keeps keyframes, and a
// rotation retires every ticket of the previous generation.
func TestFreezeStateKeepsKeyframes(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	admitFrame(t, g, "win-main", "f-key", true, 50)
	admitFrame(t, g, "win-main", "f-plain", false, 51)
	view, err := g.FreezeState("gpu reset")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Kept != 1 || view.Dropped != 1 || view.Reason != "gpu reset" {
		t.Fatalf("FreezeState = %+v, want one keyframe kept and one plain frame dropped", view)
	}
	if _, err := g.Admit("win-main", "f-plain-2", false, 52); !errors.Is(err, impl.ErrQueueFrozen) {
		t.Fatalf("Admit of a plain frame on a frozen gate = %v, want ErrQueueFrozen", err)
	}
	key := admitFrame(t, g, "win-main", "f-key-2", true, 53)
	if !key.Keyframe || key.Generation != 1 {
		t.Fatalf("Admit of a keyframe while frozen = %+v, want it accepted at generation one", key)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Dropped != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one freeze, one drop and one rejection", stats)
	}
}

func TestThawStateResumesQueue(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	admitFrame(t, g, "win-main", "f-key", true, 60)
	if _, err := g.FreezeState("resize"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := g.ThawState("resize done")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || view.Generation != 1 {
		t.Fatalf("ThawState = %+v, want an unfrozen gate at generation one", view)
	}
	ticket := admitFrame(t, g, "win-main", "f-2", false, 61)
	if ticket.Position != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want position two of generation one", ticket)
	}
	if _, err := g.ThawState("again"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("ThawState on an unfrozen gate = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	admitFrame(t, g, "win-main", "f-1", false, 70)
	admitFrame(t, g, "win-alt", "f-2", true, 71)
	report, err := g.Rotate(80)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Settled != 2 || report.Pending != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two settled tickets", report)
	}
	if got := g.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := g.Settle("win-main:f-1"); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Settle on a rotated ticket = %v, want ErrGenerationStale", err)
	}
	if _, err := g.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	ticket := admitFrame(t, g, "win-main", "f-3", false, 81)
	if ticket.Position != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want position one of generation two", ticket)
	}
	if stats := g.Stats(); stats.Rotated != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one pending ticket", stats)
	}
}

// Settlement and recovery scenarios: one ticket settles once, and an opaque
// payload restores the complete gate.
func TestSettleConsumesTicketOnce(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	admitFrame(t, g, "win-main", "f-1", false, 90)
	admitFrame(t, g, "win-main", "f-2", false, 91)
	receipt, err := g.Settle("win-main:f-1")
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "win-main:f-1",
		QueueID:    "win-main",
		FrameID:    "f-1",
		Position:   1,
		Dropped:    0,
		Generation: 1,
		Pending:    1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if _, err := g.Settle("win-main:f-1"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := g.Settle("win-main:f-404"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one settled and one pending ticket", stats)
	}
	if budget := g.Budget(); budget.Pending != 1 || budget.PendingLimit != 32 {
		t.Fatalf("Budget() = %+v, want one pending of thirty-two", budget)
	}
}

func TestCaptureRestoreKeepsQueuesAndTickets(t *testing.T) {
	src := impl.NewFrameDropGate(framePolicy())
	admitFrame(t, src, "win-main", "f-1", true, 100)
	admitFrame(t, src, "win-main", "f-2", false, 101)
	admitFrame(t, src, "win-alt", "f-3", false, 102)
	if _, err := src.Settle("win-main:f-2"); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewFrameDropGate(impl.FramePolicy{Watermark: 1, MaxQueues: 1, MaxTickets: 1, MaxBatch: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy() after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, src.Generation())
	}
	main, ok := target.QueueInfo("win-main")
	if !ok || main.Pending != 1 || main.Position != 2 {
		t.Fatalf("QueueInfo after restore = %+v/%v, want one pending frame at position two", main, ok)
	}
	pending, err := target.Pending("win-main")
	if err != nil || len(pending) != 1 || pending[0].FrameID != "f-1" {
		t.Fatalf("Pending after restore = %+v/%v, want f-1", pending, err)
	}
	if stats := target.Stats(); stats.Queues != 2 || stats.Admitted != 3 || stats.Settled != 1 {
		t.Fatalf("Stats() after restore = %+v, want both queues and both counters", stats)
	}
	ticket := admitFrame(t, target, "win-alt", "f-4", false, 103)
	if ticket.Position != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want position two of generation one", ticket)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	g := impl.NewFrameDropGate(framePolicy())
	admitFrame(t, g, "win-keep", "f-1", true, 110)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-frame-gate"),
		[]byte("{"),
		[]byte(`{"queues":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := g.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := g.QueueInfo("win-keep")
		if !ok || view.Pending != 1 || view.Position != 1 {
			t.Fatalf("QueueInfo after payload %d = %+v/%v, want the untouched queue", i, view, ok)
		}
		if stats := g.Stats(); stats.Admitted != 1 || stats.Pending != 1 {
			t.Fatalf("Stats() after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestConcurrentAdmitOnDistinctWindows(t *testing.T) {
	policy := framePolicy()
	policy.MaxQueues = 8
	g := impl.NewFrameDropGate(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("win-%d", n), "f-1", false, 200+n)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		view, ok := g.QueueInfo(fmt.Sprintf("win-%d", i))
		if !ok || view.Position != 1 || view.Pending != 1 {
			t.Fatalf("QueueInfo(win-%d) after the race = %+v/%v, want one admission at position one", i, view, ok)
		}
	}
	if stats := g.Stats(); stats.Queues != writers || stats.Admitted != writers {
		t.Fatalf("Stats() = %+v, want %d queues with one admission each", stats, writers)
	}
}

func TestWideScaleAdmissionMeetsP99Budget(t *testing.T) {
	policy := impl.FramePolicy{
		Watermark:     16,
		MaxQueues:     8,
		MaxTickets:    20000,
		MaxBatch:      16,
		CompareBudget: 96,
	}
	g := impl.NewFrameDropGate(policy)
	const windows = 8
	const perWindow = 10000

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	durations := make([]time.Duration, 0, windows*perWindow)
	for seq := 1; seq <= perWindow; seq++ {
		for w := 0; w < windows; w++ {
			windowID := fmt.Sprintf("win-%d", w)
			start := time.Now()
			ticket, err := g.Admit(windowID, fmt.Sprintf("f-%d", seq), seq%100 == 0, seq+policy.Watermark)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s frame %d: Admit: %v", windowID, seq, err)
			}
			if ticket.Position != seq && seq <= policy.Watermark {
				t.Fatalf("%s frame %d: position = %d, want %d", windowID, seq, ticket.Position, seq)
			}
			budget := g.Budget()
			if budget.CompareUsed <= 0 || budget.CompareUsed > policy.CompareBudget {
				t.Fatalf("%s frame %d: admission compared %d tickets, want 1..%d", windowID, seq, budget.CompareUsed, policy.CompareBudget)
			}
			durations = append(durations, elapsed)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 32<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 32 MiB", windows*perWindow, used)
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 40*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 40us", p99)
	}

	report, err := g.Expire(perWindow + policy.Watermark + 10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Dropped != windows*policy.Watermark || report.Pending != 0 {
		t.Fatalf("Expire = %+v, want every pending ticket dropped", report)
	}
	if stats := g.Stats(); stats.Admitted != windows*perWindow || stats.Pending != 0 || stats.Queues != windows {
		t.Fatalf("Stats() = %+v, want %d admissions across %d queues", stats, windows*perWindow, windows)
	}
	if count := g.CompareCount(); count <= 0 {
		t.Fatalf("CompareCount() = %d, want a positive count", count)
	}
}
