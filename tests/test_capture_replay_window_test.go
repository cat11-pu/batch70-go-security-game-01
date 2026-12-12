package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-capture-replay-window"
)

func capturePolicy() impl.CapturePolicy {
	return impl.CapturePolicy{
		MaxStreams:  8,
		MaxFrames:   32,
		RingFrames:  4,
		FrameBudget: 4000,
		MaxPTS:      900,
		MaxCompares: 64,
	}
}

func captureFrame(t *testing.T, w *impl.CaptureReplayWindow, streamID string, bytes, pts int) impl.CaptureTicket {
	t.Helper()
	ticket, err := w.Admit(streamID, bytes, pts)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", streamID, bytes, pts, err)
	}
	return ticket
}

// Admission scenarios: one frame enters the ring window with the next sequence
// number, repeated or out-of-range requests are rejected, and a burst keeps its
// order.
func TestApplyPolicyReplacesCaptureBounds(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	next := impl.CapturePolicy{
		MaxStreams:  12,
		MaxFrames:   48,
		RingFrames:  6,
		FrameBudget: 6000,
		MaxPTS:      1200,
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
	w := impl.NewCaptureReplayWindow(capturePolicy())
	cases := []impl.CapturePolicy{
		{MaxStreams: 0, MaxFrames: 32, RingFrames: 4, FrameBudget: 4000, MaxPTS: 900, MaxCompares: 64},
		{MaxStreams: 8, MaxFrames: 0, RingFrames: 4, FrameBudget: 4000, MaxPTS: 900, MaxCompares: 64},
		{MaxStreams: 8, MaxFrames: 32, RingFrames: 0, FrameBudget: 4000, MaxPTS: 900, MaxCompares: 64},
		{MaxStreams: 8, MaxFrames: 32, RingFrames: 40, FrameBudget: 4000, MaxPTS: 900, MaxCompares: 64},
		{MaxStreams: 8, MaxFrames: 32, RingFrames: 4, FrameBudget: 0, MaxPTS: 900, MaxCompares: 64},
		{MaxStreams: 8, MaxFrames: 32, RingFrames: 4, FrameBudget: 4000, MaxPTS: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != capturePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitWritesFrameIntoRingWindow(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	ticket := captureFrame(t, w, "desktop", 120, 30)
	if ticket.TicketID == "" || ticket.StreamID != "desktop" || ticket.Seq != 1 || ticket.Generation != 1 || ticket.Replayed {
		t.Fatalf("Admit = %+v, want a live frame at sequence one", ticket)
	}
	if ticket.Bytes != 120 || ticket.PTS != 30 {
		t.Fatalf("Admit = %+v, want the requested byte size and timestamp", ticket)
	}
	stream, ok := w.StreamInfo("desktop")
	if !ok || stream.Frames != 1 || stream.Bytes != 120 || stream.OldestSeq != 1 || stream.NewestSeq != 1 {
		t.Fatalf("StreamInfo = %+v/%v, want one frame in the ring", stream, ok)
	}
	budget := w.Budget()
	if budget.Limit != 4000 || budget.Used != 120 || budget.Remaining != 3880 || budget.Frames != 1 {
		t.Fatalf("Budget = %+v, want one hundred twenty bytes reserved", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Streams != 1 || stats.Frames != 1 {
		t.Fatalf("Stats = %+v, want one admitted frame", stats)
	}
}

func TestAdmitRejectsBadRangesAndFrozenStream(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	captureFrame(t, w, "camera", 80, 10)
	if _, err := w.Admit("", 40, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty stream identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("camera", 0, 10); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero frame size = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("camera", 40, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative timestamp = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("camera", 40, 901); !errors.Is(err, impl.ErrPTSCeiling) {
		t.Fatalf("timestamp over the policy window = %v, want ErrPTSCeiling", err)
	}
	if _, err := w.FreezeState("camera", "scene-cut"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := w.Admit("camera", 40, 20); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("frame on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if stream, ok := w.StreamInfo("camera"); !ok || stream.Frames != 1 || stream.Bytes != 80 {
		t.Fatalf("StreamInfo after rejected frames = %+v/%v, want the single live frame", stream, ok)
	}
	if stats := w.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitBurstKeepsRingOrder(t *testing.T) {
	policy := capturePolicy()
	policy.MaxFrames = 16
	policy.RingFrames = 8
	w := impl.NewCaptureReplayWindow(policy)
	group, err := w.AdmitBurst("encoder", 4, 25, 40)
	if err != nil {
		t.Fatalf("AdmitBurst: %v", err)
	}
	if len(group) != 4 {
		t.Fatalf("AdmitBurst returned %d tickets, want 4", len(group))
	}
	for i, ticket := range group {
		if ticket.Seq != uint64(i+1) || ticket.StreamID != "encoder" || ticket.Bytes != 25 {
			t.Fatalf("burst ticket %d = %+v, want ascending sequence numbers", i, ticket)
		}
	}
	if _, err := w.AdmitBurst("encoder", 0, 25, 40); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty burst = %v, want ErrInvalidArgument", err)
	}
	if stream, ok := w.StreamInfo("encoder"); !ok || stream.Frames != 4 || stream.NewestSeq != 4 {
		t.Fatalf("StreamInfo = %+v/%v, want four frames", stream, ok)
	}
}

// Settlement scenarios: a replay reads the recent frames ending at its ticket,
// a ticket replays once, and old-generation tickets stay rejected.
func TestSettleReplaysLatestSegment(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	captureFrame(t, w, "desktop", 30, 10)
	captureFrame(t, w, "desktop", 40, 20)
	ticket := captureFrame(t, w, "desktop", 50, 30)
	receipt, err := w.Settle(ticket.TicketID, 2)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if receipt.Frames != 2 || receipt.Bytes != 90 || receipt.Seq != 3 || receipt.StreamID != "desktop" {
		t.Fatalf("Settle = %+v, want the two newest frames ending at sequence three", receipt)
	}
	if receipt.Compared <= 0 || receipt.Compared > 64 {
		t.Fatalf("Settle compared %d frames, want 1..64", receipt.Compared)
	}
	if budget := w.Budget(); budget.Used != 120 {
		t.Fatalf("Budget = %+v, want the capture bytes unchanged by replay", budget)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one replay and non-zero comparisons", stats)
	}
}

func TestSettleRejectsReplayAndStaleTicket(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	ticket := captureFrame(t, w, "phone", 60, 15)
	if _, err := w.Settle("ghost#1", 1); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("replay of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("replay of zero frames = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle(ticket.TicketID, 1); err != nil {
		t.Fatalf("first replay: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrTicketReplayed) {
		t.Fatalf("replayed ticket again = %v, want ErrTicketReplayed", err)
	}
	if _, err := w.Rotate(60); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("replay of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
}

// Expiry and rotation scenarios: frames leave the ring with their bytes, and a
// rotation flushes the previous generation.
func TestExpireDropsFramesAndReleasesBudget(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	short := captureFrame(t, w, "short", 30, 40)
	long := captureFrame(t, w, "long", 70, 90)
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Frames != 1 || view.Released != 30 || view.Streams != 0 {
		t.Fatalf("Expire = %+v, want one frame and thirty bytes released", view)
	}
	if _, ok := w.FrameInfo("short", short.Seq); ok {
		t.Fatalf("FrameInfo(%q,%d) still reports the expired frame", "short", short.Seq)
	}
	if _, ok := w.FrameInfo("long", long.Seq); !ok {
		t.Fatalf("FrameInfo(%q,%d) lost a frame inside the window", "long", long.Seq)
	}
	if budget := w.Budget(); budget.Used != 70 || budget.Remaining != 3930 || budget.Frames != 1 {
		t.Fatalf("Budget = %+v, want the expired bytes back", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired frame", stats)
	}
}

func TestRotateDropsStreamsAndTickets(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	ticket := captureFrame(t, w, "desktop", 90, 20)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Frames != 1 || view.Released != 90 {
		t.Fatalf("Rotate = %+v, want generation two and one frame released", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, ok := w.StreamInfo("desktop"); ok {
		t.Fatalf("StreamInfo still reports the previous generation stream")
	}
	if _, err := w.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("replay of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 4000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := captureFrame(t, w, "desktop", 50, 10)
	if fresh.Generation != 2 || fresh.Seq != 1 {
		t.Fatalf("Admit after rotation = %+v, want generation two sequence one", fresh)
	}
}

func TestFreezeThawKeepsLastFrame(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	first := captureFrame(t, w, "camera", 40, 10)
	frozen, err := w.FreezeState("camera", "pause-menu")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "pause-menu" || frozen.Frames != 1 || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want one frame kept at generation one", frozen)
	}
	if !w.Frozen("camera") {
		t.Fatalf("Frozen(%q) = false, want true", "camera")
	}
	if _, err := w.Admit("camera", 30, 20); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("frame on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := w.FreezeState("camera", "again"); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("second freeze = %v, want ErrStreamFrozen", err)
	}
	if latest, ok := w.Latest("camera"); !ok || latest.Seq != first.Seq {
		t.Fatalf("Latest = %+v/%v, want the last frame kept through the freeze", latest, ok)
	}
	thawed, err := w.ThawState("camera", "resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running stream", thawed)
	}
	next := captureFrame(t, w, "camera", 40, 30)
	if next.Seq != 2 || next.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want the sequence to continue", next)
	}
	if _, err := w.ThawState("camera", "resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous ring untouched.
func TestSnapshotRestoreKeepsRingState(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	first := captureFrame(t, w, "desktop", 60, 10)
	captureFrame(t, w, "desktop", 40, 20)
	if _, err := w.Settle(first.TicketID, 1); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	target := impl.NewCaptureReplayWindow(impl.CapturePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen("desktop") {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen("desktop"))
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 3900 || budget.Limit != 4000 {
		t.Fatalf("Budget after restore = %+v, want one hundred bytes reserved", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || !ticket.Replayed {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the replayed ticket", ticket, ok)
	}
	if _, err := target.Settle(first.TicketID, 1); !errors.Is(err, impl.ErrTicketReplayed) {
		t.Fatalf("replay after restore = %v, want ErrTicketReplayed", err)
	}
	next := captureFrame(t, target, "desktop", 30, 30)
	if next.Seq != 3 || next.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want sequence three at generation one", next)
	}
}

func TestSnapshotRestoreRejectsBadPayload(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	ticket := captureFrame(t, w, "desktop", 60, 10)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewCaptureReplayWindow(capturePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-capture-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 60 || budget.Frames != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous ring", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Replayed {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Ring window scenarios: the newest frames stay available and the oldest ones
// leave first.
func TestLatestAndSegmentFollowRingEviction(t *testing.T) {
	policy := capturePolicy()
	policy.MaxFrames = 8
	policy.RingFrames = 3
	w := impl.NewCaptureReplayWindow(policy)
	for i := 0; i < 5; i++ {
		captureFrame(t, w, "desktop", 10, i+1)
	}
	latest, ok := w.Latest("desktop")
	if !ok || latest.Seq != 5 || latest.PTS != 5 {
		t.Fatalf("Latest = %+v/%v, want sequence five", latest, ok)
	}
	segment, err := w.Segment("desktop", 10)
	if err != nil {
		t.Fatalf("Segment: %v", err)
	}
	if len(segment) != 3 {
		t.Fatalf("Segment returned %d frames, want the ring to keep 3", len(segment))
	}
	if segment[0].Seq != 3 || segment[2].Seq != 5 {
		t.Fatalf("Segment = %+v, want sequences three through five", segment)
	}
	if _, ok := w.FrameInfo("desktop", 1); ok {
		t.Fatalf("FrameInfo(1) still reports a frame evicted from the ring")
	}
	if _, err := w.Segment("desktop", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("segment of zero frames = %v, want ErrInvalidArgument", err)
	}
	if stream, ok := w.StreamInfo("desktop"); !ok || stream.Frames != 3 || stream.NewestSeq != 5 {
		t.Fatalf("StreamInfo = %+v/%v, want the three newest frames", stream, ok)
	}
}

func TestFrameAndTicketQueries(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	first := captureFrame(t, w, "phone", 20, 5)
	captureFrame(t, w, "phone", 30, 8)
	if view, ok := w.FrameInfo("phone", 1); !ok || view.Bytes != 20 || view.Seq != 1 {
		t.Fatalf("FrameInfo = %+v/%v, want the first frame", view, ok)
	}
	frames, err := w.FramesFor("phone")
	if err != nil {
		t.Fatalf("FramesFor: %v", err)
	}
	if len(frames) != 2 || frames[1].Seq != 2 {
		t.Fatalf("FramesFor = %+v, want two ascending frames", frames)
	}
	if ticket, ok := w.TicketInfo(first.TicketID); !ok || ticket.Replayed || ticket.StreamID != "phone" {
		t.Fatalf("TicketInfo = %+v/%v, want the live ticket", ticket, ok)
	}
	if _, err := w.Settle(first.TicketID, 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	compared, ceiling := w.CompareBudget()
	if compared <= 0 || compared > 64 || ceiling != 64 {
		t.Fatalf("CompareBudget = %d/%d, want 1..64 over a ceiling of 64", compared, ceiling)
	}
}

// Concurrency scenarios use different stream keys and different tickets; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctStreamsAdmitIndependently(t *testing.T) {
	w := impl.NewCaptureReplayWindow(capturePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("stream-%02d", n), 10, 20)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if streams := w.ListStreams(); len(streams) != writers {
		t.Fatalf("ListStreams = %+v, want %d streams", streams, writers)
	}
	if budget := w.Budget(); budget.Frames != writers || budget.Used != writers*10 {
		t.Fatalf("Budget = %+v, want %d frames and %d bytes", budget, writers, writers*10)
	}
}

func TestConcurrentDistinctTicketsReplayOnce(t *testing.T) {
	policy := capturePolicy()
	policy.MaxFrames = 8
	policy.RingFrames = 8
	w := impl.NewCaptureReplayWindow(policy)
	group, err := w.AdmitBurst("encoder", 8, 10, 10)
	if err != nil {
		t.Fatalf("AdmitBurst: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = w.Settle(ticketID, 1)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("replayer %d: Settle: %v", i, err)
		}
	}
	if stats := w.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight replayed tickets", stats)
	}
	for i, ticket := range group {
		if info, ok := w.TicketInfo(ticket.TicketID); !ok || !info.Replayed {
			t.Fatalf("TicketInfo %d = %+v/%v, want a replayed ticket", i, info, ok)
		}
	}
}

// Wide scale: capture admission and replay settlement must stay inside the
// p99, memory and comparison budgets at both target sizes.
func TestWideCaptureReplayMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 48
	for _, total := range []int{50000, 100000} {
		policy := impl.CapturePolicy{
			MaxStreams:  total,
			MaxFrames:   total,
			RingFrames:  4,
			FrameBudget: total * 4,
			MaxPTS:      1 << 30,
			MaxCompares: maxCompare,
		}
		w := impl.NewCaptureReplayWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			streamID := fmt.Sprintf("stream-%07d", i)
			if _, err := w.Admit(streamID, 2, 1000); err != nil {
				t.Fatalf("%d frames: Admit(%q): %v", total, streamID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d frames use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("stream-%07d#1", i%total)
			start := time.Now()
			receipt, err := w.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d frames: Settle(%q): %v", total, ticketID, err)
			}
			if receipt.Compared <= 0 || receipt.Compared > maxCompare {
				t.Fatalf("%d frames: Settle compared %d frames, want 1..%d", total, receipt.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 250*time.Microsecond {
			t.Fatalf("%d frames p99 replay = %v, want at most 250us", total, p99)
		}
		if stats := w.Stats(); stats.Frames != total || stats.Admitted != int64(total) {
			t.Fatalf("%d frames: Stats = %+v, want every frame counted", total, stats)
		}
	}
}
