package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-spectator-replay-gate"
)

func replayPolicy() impl.ReplayPolicy {
	return impl.ReplayPolicy{
		WindowFrames:  90,
		MaxStreams:    8,
		MaxTickets:    64,
		CompareBudget: 64,
	}
}

func admitFrame(t *testing.T, g *impl.SpectatorReplayGate, streamID string, seq int, keyframe bool) impl.FrameTicket {
	t.Helper()
	ticket, err := g.Admit(streamID, seq, keyframe)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%v): %v", streamID, seq, keyframe, err)
	}
	return ticket
}

func settleFrame(t *testing.T, g *impl.SpectatorReplayGate, ticketID string) impl.FrameReceipt {
	t.Helper()
	receipt, err := g.Settle(ticketID)
	if err != nil {
		t.Fatalf("Settle(%q): %v", ticketID, err)
	}
	return receipt
}

func TestApplyPolicyAdoptsReplayBounds(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	want := impl.ReplayPolicy{
		WindowFrames:  120,
		MaxStreams:    12,
		MaxTickets:    8192,
		CompareBudget: 32,
	}
	if err := g.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	noWindow := want
	noWindow.WindowFrames = 0
	if err := g.ApplyPolicy(noWindow); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero window = %v, want ErrInvalidArgument", err)
	}
	noBudget := want
	noBudget.CompareBudget = 0
	if err := g.ApplyPolicy(noBudget); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := g.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := g.ListStreams(); len(list) != 0 {
		t.Fatalf("ListStreams() = %+v, want none", list)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitStartsStreamOnKeyframe(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	ticket := admitFrame(t, g, "match-1/viewer-7", 100, true)
	want := impl.FrameTicket{
		TicketID:   "match-1/viewer-7#100",
		StreamID:   "match-1/viewer-7",
		Seq:        100,
		Keyframe:   true,
		Aligned:    100,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := g.TicketInfo("match-1/viewer-7#100")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted frame", stored, ok)
	}
	view, ok := g.StreamInfo("match-1/viewer-7")
	if !ok || view.Live != 100 || view.Aligned != 100 || view.Pending != 1 || view.Keyframes != 1 || view.Frozen || view.Generation != 1 {
		t.Fatalf("StreamInfo = %+v/%v, want one pending keyframe at frame 100", view, ok)
	}
	if aligned, ok := g.Aligned("match-1/viewer-7"); !ok || aligned != 100 {
		t.Fatalf("Aligned = %d/%v, want 100", aligned, ok)
	}
	if list := g.ListStreams(); len(list) != 1 || list[0].StreamID != "match-1/viewer-7" {
		t.Fatalf("ListStreams() = %+v, want the spectator stream", list)
	}
}

func TestAdmitRejectsDuplicateFrameAndBadArgs(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	admitFrame(t, g, "match-1/viewer-7", 100, true)
	if _, err := g.Admit("match-1/viewer-7", 100, false); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("repeated frame sequence = %v, want ErrTicketExists", err)
	}
	if _, err := g.Admit("match-1/viewer-7", 0, true); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("sequence at zero = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("match-1/viewer-7", -1, true); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative sequence = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("", 100, true); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty stream identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("match-2/viewer-1", 10, false); !errors.Is(err, impl.ErrNoKeyframe) {
		t.Fatalf("first frame without a keyframe = %v, want ErrNoKeyframe", err)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Rejected != 5 || stats.Streams != 1 {
		t.Fatalf("Stats() = %+v, want one admitted and five rejected", stats)
	}
}

func TestAdmitJumpsToKeyframeOutsideWindow(t *testing.T) {
	policy := replayPolicy()
	policy.WindowFrames = 20
	g := impl.NewSpectatorReplayGate(policy)
	for _, seq := range []int{10, 20, 30, 40, 50} {
		admitFrame(t, g, "match-1/viewer-7", seq, true)
	}
	settleFrame(t, g, "match-1/viewer-7#50")
	ticket := admitFrame(t, g, "match-1/viewer-7", 5, false)
	if ticket.Seq != 5 || ticket.Aligned != 10 {
		t.Fatalf("Admit behind the window = %+v, want frame five aligned to keyframe ten", ticket)
	}
	view, ok := g.StreamInfo("match-1/viewer-7")
	if !ok || view.Aligned != 10 || view.Jumped != 1 {
		t.Fatalf("StreamInfo = %+v/%v, want the alignment jumped to keyframe ten", view, ok)
	}
	if _, err := g.Admit("match-1/viewer-7", 100, true); !errors.Is(err, impl.ErrFrameAhead) {
		t.Fatalf("frame ahead of the live window = %v, want ErrFrameAhead", err)
	}
	if _, err := g.Admit("match-2/viewer-1", 10, false); !errors.Is(err, impl.ErrNoKeyframe) {
		t.Fatalf("stream without a keyframe = %v, want ErrNoKeyframe", err)
	}
	if stats := g.Stats(); stats.Admitted != 6 || stats.Rejected != 2 || stats.Jumped != 1 {
		t.Fatalf("Stats() = %+v, want six admitted and one jump", stats)
	}
}

func TestSettleAdvancesAlignedCursor(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	admitFrame(t, g, "match-1/viewer-7", 100, true)
	admitFrame(t, g, "match-1/viewer-7", 95, false)
	admitFrame(t, g, "match-1/viewer-7", 101, true)
	receipt := settleFrame(t, g, "match-1/viewer-7#95")
	want := impl.FrameReceipt{
		TicketID:   "match-1/viewer-7#95",
		StreamID:   "match-1/viewer-7",
		Seq:        95,
		Aligned:    100,
		Lag:        1,
		Generation: 1,
		Settled:    1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	receipt = settleFrame(t, g, "match-1/viewer-7#101")
	if receipt.Aligned != 101 || receipt.Lag != 0 {
		t.Fatalf("Settle at the live edge = %+v, want alignment at frame 101", receipt)
	}
	receipt = settleFrame(t, g, "match-1/viewer-7#100")
	if receipt.Aligned != 101 || receipt.Lag != 0 {
		t.Fatalf("Settle behind the cursor = %+v, want the cursor kept at 101", receipt)
	}
	view, ok := g.StreamInfo("match-1/viewer-7")
	if !ok || view.Pending != 0 || view.Aligned != 101 || view.Live != 101 {
		t.Fatalf("StreamInfo = %+v/%v, want the aligned cursor at 101", view, ok)
	}
	if stats := g.Stats(); stats.Settled != 3 || stats.Tickets != 3 {
		t.Fatalf("Stats() = %+v, want three settled frames", stats)
	}
}

func TestSettleRejectsReplayAndUnknown(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	admitFrame(t, g, "match-1/viewer-7", 100, true)
	settleFrame(t, g, "match-1/viewer-7#100")
	if _, err := g.Settle("match-1/viewer-7#100"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := g.Settle("match-1/viewer-7#404"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown frame = %v, want ErrTicketMissing", err)
	}
	if stats := g.Stats(); stats.Settled != 1 {
		t.Fatalf("Stats() = %+v, want one settlement", stats)
	}
}

func TestSettleStreamCoversPendingFrames(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	admitFrame(t, g, "match-1/viewer-7", 100, true)
	admitFrame(t, g, "match-1/viewer-7", 110, true)
	admitFrame(t, g, "match-1/viewer-7", 105, false)
	report, err := g.SettleStream("match-1/viewer-7")
	if err != nil {
		t.Fatalf("SettleStream: %v", err)
	}
	if report.Settled != 3 || report.Streams != 1 || report.Generation != 1 {
		t.Fatalf("SettleStream = %+v, want three settled frames", report)
	}
	view, ok := g.StreamInfo("match-1/viewer-7")
	if !ok || view.Pending != 0 || view.Aligned != 110 {
		t.Fatalf("StreamInfo = %+v/%v, want the cursor at frame 110", view, ok)
	}
	if _, err := g.SettleStream("match-1/viewer-7"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("second SettleStream = %v, want ErrTicketMissing", err)
	}
	if _, err := g.SettleStream("ghost"); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("SettleStream on an unknown stream = %v, want ErrStreamMissing", err)
	}
}

func TestAdvanceCatchesUpOrJumpsToKeyframe(t *testing.T) {
	policy := replayPolicy()
	policy.WindowFrames = 20
	g := impl.NewSpectatorReplayGate(policy)
	for _, seq := range []int{10, 20, 30, 40, 50} {
		admitFrame(t, g, "match-1/viewer-7", seq, true)
	}
	view, err := g.Advance("match-1/viewer-7", 45)
	if err != nil {
		t.Fatalf("Advance inside the window: %v", err)
	}
	if view.Aligned != 45 || view.Jumped != 0 {
		t.Fatalf("Advance inside the window = %+v, want alignment at frame 45", view)
	}
	view, err = g.Advance("match-1/viewer-7", 5)
	if err != nil {
		t.Fatalf("Advance behind the window: %v", err)
	}
	if view.Aligned != 10 || view.Jumped != 1 {
		t.Fatalf("Advance behind the window = %+v, want a jump to keyframe ten", view)
	}
	if _, err := g.Advance("match-1/viewer-7", 60); !errors.Is(err, impl.ErrFrameAhead) {
		t.Fatalf("Advance past the live edge = %v, want ErrFrameAhead", err)
	}
	if _, err := g.Advance("ghost", 10); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("Advance on an unknown stream = %v, want ErrStreamMissing", err)
	}
}

func TestExpireDropsFramesOutsideWindow(t *testing.T) {
	policy := replayPolicy()
	policy.WindowFrames = 10
	g := impl.NewSpectatorReplayGate(policy)
	admitFrame(t, g, "match-1/viewer-7", 10, true)
	admitFrame(t, g, "match-1/viewer-7", 20, true)
	admitFrame(t, g, "match-1/viewer-7", 30, true)
	admitFrame(t, g, "match-1/viewer-7", 25, false)
	report, err := g.Expire(40)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 3 || report.Streams != 1 || report.Jumped != 1 {
		t.Fatalf("Expire = %+v, want three expired frames and one jump", report)
	}
	view, ok := g.StreamInfo("match-1/viewer-7")
	if !ok || view.Pending != 1 || view.Aligned != 30 || view.Live != 30 {
		t.Fatalf("StreamInfo = %+v/%v, want the cursor at frame 30", view, ok)
	}
	again, err := g.Expire(40)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 0 || again.Jumped != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to drop", again)
	}
	admitFrame(t, g, "held", 10, true)
	if _, err := g.FreezeState("held"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	held, err := g.Expire(100)
	if err != nil {
		t.Fatalf("Expire over a frozen stream: %v", err)
	}
	if held.Expired != 0 || held.Jumped != 0 {
		t.Fatalf("Expire over a frozen stream = %+v, want the frozen stream kept", held)
	}
	if view, ok := g.StreamInfo("held"); !ok || !view.Frozen || view.Pending != 1 || view.Aligned != 10 {
		t.Fatalf("StreamInfo = %+v/%v, want the frozen stream untouched", view, ok)
	}
	if stats := g.Stats(); stats.Expired != 3 || stats.Jumped != 1 {
		t.Fatalf("Stats() = %+v, want three expired frames", stats)
	}
}

func TestRotateDropsOldGenerationFrames(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	ticket := admitFrame(t, g, "match-1/viewer-7", 100, true)
	admitFrame(t, g, "match-1/viewer-7", 105, false)
	report, err := g.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Streams != 0 || report.Expired != 2 {
		t.Fatalf("Rotate = %+v, want generation two with two dropped frames", report)
	}
	if list := g.ListStreams(); len(list) != 0 {
		t.Fatalf("ListStreams() after rotate = %+v, want none", list)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports an old-generation frame", ticket.TicketID)
	}
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an old-generation frame = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := g.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	fresh := admitFrame(t, g, "match-1/viewer-7", 100, true)
	if fresh.Generation != 2 || fresh.Aligned != 100 {
		t.Fatalf("Admit after rotate = %+v, want generation two aligned at frame 100", fresh)
	}
	if stats := g.Stats(); stats.Rotated != 1 || stats.Streams != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one live stream", stats)
	}
}

func TestFreezeStatePausesAlignment(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	admitFrame(t, g, "match-1/viewer-7", 100, true)
	ticket := admitFrame(t, g, "match-1/viewer-7", 105, false)
	view, err := g.FreezeState("match-1/viewer-7")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Pending != 2 {
		t.Fatalf("FreezeState = %+v, want a frozen stream with two pending frames", view)
	}
	if _, err := g.Admit("match-1/viewer-7", 106, false); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("Admit on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("Settle on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := g.SettleStream("match-1/viewer-7"); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("SettleStream on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := g.Advance("match-1/viewer-7", 101); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("Advance on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := g.FreezeState("match-1/viewer-7"); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("second FreezeState = %v, want ErrStreamFrozen", err)
	}
	if _, err := g.FreezeState("ghost"); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("FreezeState on an unknown stream = %v, want ErrStreamMissing", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze and two admissions", stats)
	}
}

func TestThawStateResumesAlignment(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	admitFrame(t, g, "match-1/viewer-7", 100, true)
	if _, err := g.FreezeState("match-1/viewer-7"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := g.Advance("match-1/viewer-7", 100); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("Advance while frozen = %v, want ErrStreamFrozen", err)
	}
	view, err := g.ThawState("match-1/viewer-7")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || view.Aligned != 100 || view.Live != 100 || view.Pending != 1 {
		t.Fatalf("ThawState = %+v, want the stream resumed at frame 100", view)
	}
	if _, err := g.ThawState("match-1/viewer-7"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen stream = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.ThawState("ghost"); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("ThawState on an unknown stream = %v, want ErrStreamMissing", err)
	}
	ticket := admitFrame(t, g, "match-1/viewer-7", 105, true)
	if ticket.Aligned != 100 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want alignment at frame 100 of generation one", ticket)
	}
	if stats := g.Stats(); stats.Thawed != 1 || stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestCaptureRestoreKeepsStreamState(t *testing.T) {
	src := impl.NewSpectatorReplayGate(replayPolicy())
	admitFrame(t, src, "match-1/viewer-7", 100, true)
	admitFrame(t, src, "match-1/viewer-7", 105, false)
	settleFrame(t, src, "match-1/viewer-7#100")
	admitFrame(t, src, "match-1/viewer-7", 110, true)
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewSpectatorReplayGate(impl.ReplayPolicy{WindowFrames: 1, MaxStreams: 1, MaxTickets: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	view, ok := target.StreamInfo("match-1/viewer-7")
	if !ok || view.Live != 110 || view.Aligned != 100 || view.Pending != 2 || view.Keyframes != 2 {
		t.Fatalf("StreamInfo after restore = %+v/%v, want the cursor at frame 100", view, ok)
	}
	if aligned, ok := target.Aligned("match-1/viewer-7"); !ok || aligned != 100 {
		t.Fatalf("Aligned after restore = %d/%v, want 100", aligned, ok)
	}
	if lag, ok := target.LagFrames("match-1/viewer-7"); !ok || lag != 10 {
		t.Fatalf("LagFrames after restore = %d/%v, want 10", lag, ok)
	}
	receipt, err := target.Settle("match-1/viewer-7#105")
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if receipt.Aligned != 105 || receipt.Lag != 5 {
		t.Fatalf("Settle after restore = %+v, want alignment at frame 105", receipt)
	}
	if stats := target.Stats(); stats.Admitted != 3 || stats.Settled != 2 || stats.Tickets != 3 {
		t.Fatalf("Stats after restore = %+v, want three admissions and two settlements", stats)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	admitFrame(t, g, "keep", 100, true)
	admitFrame(t, g, "keep", 105, false)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-spectator-gate"),
		[]byte("{"),
		[]byte(`{"streams":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := g.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := g.StreamInfo("keep")
		if !ok || view.Pending != 2 || view.Live != 105 || view.Aligned != 100 || view.Frozen {
			t.Fatalf("StreamInfo after payload %d = %+v/%v, want the untouched stream", i, view, ok)
		}
		stored, ok := g.TicketInfo("keep#105")
		if !ok || stored.Settled || stored.Expired {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the untouched ticket", i, stored, ok)
		}
		if stats := g.Stats(); stats.Admitted != 2 || stats.Tickets != 2 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestConcurrentDistinctStreamsAlignIndependently(t *testing.T) {
	g := impl.NewSpectatorReplayGate(replayPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			streamID := fmt.Sprintf("match-1/viewer-%02d", n)
			if _, err := g.Admit(streamID, 100, true); err != nil {
				errs[n] = err
				return
			}
			_, errs[n] = g.Admit(streamID, 105, false)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: %v", i, err)
		}
	}
	if list := g.ListStreams(); len(list) != writers {
		t.Fatalf("ListStreams() = %+v, want %d streams", list, writers)
	}
	for i := 0; i < writers; i++ {
		streamID := fmt.Sprintf("match-1/viewer-%02d", i)
		view, ok := g.StreamInfo(streamID)
		if !ok || view.Pending != 2 || view.Live != 105 || view.Aligned != 100 {
			t.Fatalf("StreamInfo(%q) = %+v/%v, want two pending frames at frame 100", streamID, view, ok)
		}
	}
	if stats := g.Stats(); stats.Admitted != writers*2 || stats.Streams != writers {
		t.Fatalf("Stats() = %+v, want %d admitted frames", stats, writers*2)
	}
}

func TestWideReplayMeetsLatencyAndCompareBudget(t *testing.T) {
	const streams = 40000
	const framesPerStream = 3
	policy := impl.ReplayPolicy{
		WindowFrames:  1 << 30,
		MaxStreams:    streams,
		MaxTickets:    streams * framesPerStream,
		CompareBudget: 64,
	}
	g := impl.NewSpectatorReplayGate(policy)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for stream := 0; stream < streams; stream++ {
		streamID := fmt.Sprintf("stream-%05d", stream)
		base := 1000 + stream*10
		for i := 0; i < framesPerStream; i++ {
			if _, err := g.Admit(streamID, base+i, i == 0); err != nil {
				t.Fatalf("%s: Admit(%d): %v", streamID, base+i, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
		t.Fatalf("%d frames use %d bytes, want at most 64 MiB", streams*framesPerStream, used)
	}

	const probes = 2000
	durations := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		stream := i % streams
		seq := 1000 + stream*10 + 1
		ticketID := fmt.Sprintf("stream-%05d#%d", stream, seq)
		start := time.Now()
		receipt, err := g.Settle(ticketID)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("%s: Settle: %v", ticketID, err)
		}
		if receipt.Seq != seq {
			t.Fatalf("%s: settled frame = %d, want %d", ticketID, receipt.Seq, seq)
		}
		used, limit := g.CompareBudget()
		if limit != int64(policy.CompareBudget) {
			t.Fatalf("%s: compare limit = %d, want %d", ticketID, limit, policy.CompareBudget)
		}
		if used <= 0 || used > limit {
			t.Fatalf("%s: settlement compared %d frames, want 1..%d", ticketID, used, limit)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 600*time.Microsecond {
		t.Fatalf("p99 settlement = %v, want at most 600us", p99)
	}

	if stats := g.Stats(); stats.Admitted != streams*framesPerStream || stats.Settled != probes || stats.Streams != streams {
		t.Fatalf("Stats() = %+v, want %d frames on %d streams", stats, streams*framesPerStream, streams)
	}
}
