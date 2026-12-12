package task

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-animation-blend-window"
)

func blendPolicy() impl.BlendPolicy {
	return impl.BlendPolicy{
		WindowFrames:  12,
		MaxTracks:     8,
		MaxClips:      64,
		WeightLimit:   1,
		WeightEpsilon: 1e-9,
		CompareBudget: 96,
	}
}

func admitClip(t *testing.T, w *impl.AnimationBlendWindow, track, clip string, weight float64) impl.BlendTicket {
	t.Helper()
	ticket, err := w.Admit(track, clip, weight)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%v): %v", track, clip, weight, err)
	}
	return ticket
}

func settleClip(t *testing.T, w *impl.AnimationBlendWindow, ticketID string) impl.BlendReceipt {
	t.Helper()
	receipt, err := w.Settle(ticketID)
	if err != nil {
		t.Fatalf("Settle(%q): %v", ticketID, err)
	}
	return receipt
}

func closeEnough(got, want float64) bool {
	return math.Abs(got-want) <= 1e-9
}

func TestApplyPolicyAdoptsBlendBounds(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	want := impl.BlendPolicy{
		WindowFrames:  20,
		MaxTracks:     12,
		MaxClips:      128,
		WeightLimit:   2,
		WeightEpsilon: 1e-6,
		CompareBudget: 48,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	noEpsilon := want
	noEpsilon.WeightEpsilon = 0
	if err := w.ApplyPolicy(noEpsilon); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero epsilon = %v, want ErrInvalidArgument", err)
	}
	noWeight := want
	noWeight.WeightLimit = 0
	if err := w.ApplyPolicy(noWeight); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero weight limit = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := w.ListWindows(); len(list) != 0 {
		t.Fatalf("ListWindows() = %+v, want none", list)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitIssuesBlendTicket(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	ticket := admitClip(t, w, "locomotion", "run", 0.6)
	want := impl.BlendTicket{
		TicketID:   "locomotion/run",
		TrackID:    "locomotion",
		ClipID:     "run",
		Weight:     0.6,
		Frame:      1,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := w.TicketInfo("locomotion/run")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	view, ok := w.WindowInfo("locomotion")
	if !ok || view.Clips != 1 || view.Frame != 1 || view.Generation != 1 || view.Closed || view.Frozen {
		t.Fatalf("WindowInfo = %+v/%v, want one open clip on frame one", view, ok)
	}
	if list := w.ListWindows(); len(list) != 1 || list[0].TrackID != "locomotion" {
		t.Fatalf("ListWindows() = %+v, want the locomotion window", list)
	}
}

func TestAdmitRejectsDuplicateClipOnTrack(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "run", 0.5)
	if _, err := w.Admit("locomotion", "run", 0.2); !errors.Is(err, impl.ErrClipExists) {
		t.Fatalf("repeated clip = %v, want ErrClipExists", err)
	}
	if _, err := w.Admit("locomotion", "idle", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero weight = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("locomotion", "walk", -0.25); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative weight = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("locomotion", "dash", 1.5); !errors.Is(err, impl.ErrWeightLimit) {
		t.Fatalf("weight above the limit = %v, want ErrWeightLimit", err)
	}
	if _, err := w.Admit("upper", "run", 0.5); err != nil {
		t.Fatalf("the same clip on another track = %v, want no error", err)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 4 || stats.Windows != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and four rejected", stats)
	}
}

func TestWeightsNormalizePerTrack(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "walk", 0.5)
	admitClip(t, w, "locomotion", "run", 0.25)
	settleClip(t, w, "locomotion/walk")
	settleClip(t, w, "locomotion/run")
	weights, err := w.Weights("locomotion")
	if err != nil {
		t.Fatalf("Weights: %v", err)
	}
	if len(weights) != 2 || weights[0].ClipID != "run" || weights[1].ClipID != "walk" {
		t.Fatalf("Weights = %+v, want run and walk ordered by clip identifier", weights)
	}
	if !closeEnough(weights[0].Weight, 0.25) || !closeEnough(weights[1].Weight, 0.5) {
		t.Fatalf("Weights = %+v, want the settled weights 0.25 and 0.5", weights)
	}
	if !closeEnough(weights[0].Share, 1.0/3.0) || !closeEnough(weights[1].Share, 2.0/3.0) {
		t.Fatalf("Weights = %+v, want shares of one third and two thirds", weights)
	}
	view, ok := w.WindowInfo("locomotion")
	if !ok || !closeEnough(view.TotalWeight, 0.75) {
		t.Fatalf("WindowInfo = %+v/%v, want a settled total of 0.75", view, ok)
	}
	remaining, ok := w.RemainingWeight("locomotion")
	if !ok || !closeEnough(remaining, 0.25) {
		t.Fatalf("RemainingWeight = %v/%v, want 0.25", remaining, ok)
	}
}

func TestRemainingWeightTracksSettledClips(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "walk", 0.4)
	if remaining, ok := w.RemainingWeight("locomotion"); !ok || !closeEnough(remaining, 1.0) {
		t.Fatalf("RemainingWeight before settlement = %v/%v, want 1", remaining, ok)
	}
	settleClip(t, w, "locomotion/walk")
	if remaining, ok := w.RemainingWeight("locomotion"); !ok || !closeEnough(remaining, 0.6) {
		t.Fatalf("RemainingWeight after settlement = %v/%v, want 0.6", remaining, ok)
	}
	if _, ok := w.RemainingWeight("ghost"); ok {
		t.Fatal("RemainingWeight reported a weight for an unknown track")
	}
}

func TestSettleConsumesTicketOnce(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "run", 0.4)
	receipt := settleClip(t, w, "locomotion/run")
	want := impl.BlendReceipt{
		TicketID:    "locomotion/run",
		TrackID:     "locomotion",
		ClipID:      "run",
		Weight:      0.4,
		TotalWeight: 0.4,
		Generation:  1,
		Settled:     1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if _, err := w.Settle("locomotion/run"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle("locomotion/missing"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	tickets, err := w.TicketsFor("locomotion")
	if err != nil || len(tickets) != 1 || !tickets[0].Settled {
		t.Fatalf("TicketsFor = %+v/%v, want one settled ticket", tickets, err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Clips != 1 {
		t.Fatalf("Stats() = %+v, want one settled clip", stats)
	}
}

func TestSettleRejectsOverLimitWeight(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "a", 0.6)
	admitClip(t, w, "locomotion", "b", 0.4)
	admitClip(t, w, "locomotion", "c", 0.3)
	settleClip(t, w, "locomotion/a")
	settleClip(t, w, "locomotion/b")
	if _, err := w.Settle("locomotion/c"); !errors.Is(err, impl.ErrWeightLimit) {
		t.Fatalf("Settle above the weight limit = %v, want ErrWeightLimit", err)
	}
	weights, err := w.Weights("locomotion")
	if err != nil || len(weights) != 2 {
		t.Fatalf("Weights = %+v/%v, want two settled clips", weights, err)
	}
	pending, err := w.Pending("locomotion")
	if err != nil || len(pending) != 1 || pending[0].ClipID != "c" {
		t.Fatalf("Pending = %+v/%v, want the rejected clip still pending", pending, err)
	}
	view, ok := w.WindowInfo("locomotion")
	if !ok || !closeEnough(view.TotalWeight, 1.0) {
		t.Fatalf("WindowInfo = %+v/%v, want a settled total of one", view, ok)
	}
	if stats := w.Stats(); stats.Settled != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want two settled and one rejected", stats)
	}
}

func TestWindowInfoReportsClipCountAndWeight(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "walk", 0.2)
	admitClip(t, w, "locomotion", "run", 0.3)
	admitClip(t, w, "locomotion", "turn", 0.1)
	settleClip(t, w, "locomotion/walk")
	settleClip(t, w, "locomotion/run")
	view, ok := w.WindowInfo("locomotion")
	if !ok || view.Clips != 3 || !closeEnough(view.TotalWeight, 0.5) || view.Frame != 3 {
		t.Fatalf("WindowInfo = %+v/%v, want three clips and a settled total of 0.5", view, ok)
	}
	if _, ok := w.WindowInfo("ghost"); ok {
		t.Fatal("WindowInfo reported an unknown track")
	}
}

func TestListWindowsOrdersTracks(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "upper", "wave", 0.2)
	admitClip(t, w, "locomotion", "run", 0.5)
	admitClip(t, w, "additive", "bob", 0.1)
	list := w.ListWindows()
	if len(list) != 3 {
		t.Fatalf("ListWindows returned %d windows, want 3", len(list))
	}
	want := []string{"additive", "locomotion", "upper"}
	for i, id := range want {
		if list[i].TrackID != id {
			t.Fatalf("ListWindows[%d] = %q, want %q", i, list[i].TrackID, id)
		}
	}
}

func TestExpireDropsPendingClips(t *testing.T) {
	policy := blendPolicy()
	policy.WindowFrames = 4
	w := impl.NewAnimationBlendWindow(policy)
	admitClip(t, w, "locomotion", "a", 0.2)
	admitClip(t, w, "locomotion", "b", 0.2)
	admitClip(t, w, "locomotion", "c", 0.2)
	report, err := w.Expire(10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 3 || report.Closed != 1 || report.Windows != 0 || report.Clips != 0 {
		t.Fatalf("Expire = %+v, want three expired clips and one closed window", report)
	}
	again, err := w.Expire(10)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 0 || again.Windows != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to drop", again)
	}
	if stats := w.Stats(); stats.Expired != 3 || stats.Clips != 0 {
		t.Fatalf("Stats() = %+v, want three expired clips", stats)
	}
}

func TestExpireKeepsActiveWindows(t *testing.T) {
	policy := blendPolicy()
	policy.WindowFrames = 8
	w := impl.NewAnimationBlendWindow(policy)
	admitClip(t, w, "locomotion", "a", 0.2)
	admitClip(t, w, "locomotion", "b", 0.3)
	settleClip(t, w, "locomotion/a")
	kept, err := w.Expire(9)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if kept.Expired != 0 || kept.Windows != 1 || kept.Clips != 2 {
		t.Fatalf("Expire = %+v, want the active window kept with two clips", kept)
	}
	closed, err := w.Expire(12)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if closed.Expired != 1 || closed.Closed != 1 || closed.Windows != 0 || closed.Clips != 0 {
		t.Fatalf("second Expire = %+v, want the idle window closed", closed)
	}
}

func TestFreezeStateRejectsAdmission(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "run", 0.5)
	view, err := w.FreezeState("locomotion")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Clips != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window with one clip", view)
	}
	if _, err := w.Admit("locomotion", "walk", 0.2); !errors.Is(err, impl.ErrTrackFrozen) {
		t.Fatalf("Admit on a frozen window = %v, want ErrTrackFrozen", err)
	}
	if _, err := w.FreezeState("ghost"); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("FreezeState on an unknown track = %v, want ErrTrackMissing", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one freeze and one rejection", stats)
	}
}

func TestThawStateResumesAdmission(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "run", 0.5)
	if _, err := w.FreezeState("locomotion"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := w.ThawState("locomotion")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen {
		t.Fatalf("ThawState = %+v, want an unfrozen window", view)
	}
	ticket := admitClip(t, w, "locomotion", "walk", 0.2)
	if ticket.Frame != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want frame two of generation one", ticket)
	}
	if _, err := w.ThawState("locomotion"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen window = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Thawed != 1 || stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestRotateAdvancesGenerationAndFlushes(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "locomotion", "run", 0.5)
	admitClip(t, w, "locomotion", "walk", 0.25)
	admitClip(t, w, "upper", "wave", 0.2)
	settleClip(t, w, "locomotion/run")
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Closed != 2 || report.Clips != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two closed windows", report)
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
	ticket := admitClip(t, w, "locomotion", "dash", 0.3)
	if ticket.Frame != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want frame one of generation two", ticket)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Clips != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one live clip", stats)
	}
}

func TestConcurrentSettleDistinctTickets(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	const writers = 8
	const clipWeight = 0.1
	for i := 0; i < writers; i++ {
		admitClip(t, w, "locomotion", fmt.Sprintf("clip-%d", i), clipWeight)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Settle(fmt.Sprintf("locomotion/clip-%d", n))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Settle: %v", i, err)
		}
	}
	view, ok := w.WindowInfo("locomotion")
	if !ok || !closeEnough(view.TotalWeight, float64(writers)*clipWeight) {
		t.Fatalf("WindowInfo after the race = %+v/%v, want a settled total of %v", view, ok, float64(writers)*clipWeight)
	}
	weights, err := w.Weights("locomotion")
	if err != nil || len(weights) != writers {
		t.Fatalf("Weights after the race = %+v/%v, want %d settled clips", weights, err, writers)
	}
	if stats := w.Stats(); stats.Settled != writers || stats.Clips != writers {
		t.Fatalf("Stats() = %+v, want %d settled clips", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsWeights(t *testing.T) {
	src := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, src, "locomotion", "run", 0.5)
	admitClip(t, src, "locomotion", "walk", 0.25)
	settleClip(t, src, "locomotion/run")
	admitClip(t, src, "upper", "wave", 0.3)
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewAnimationBlendWindow(impl.BlendPolicy{WindowFrames: 1, MaxTracks: 1, MaxClips: 1, WeightLimit: 1, WeightEpsilon: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	view, ok := target.WindowInfo("locomotion")
	if !ok || view.Clips != 2 || !closeEnough(view.TotalWeight, 0.5) {
		t.Fatalf("WindowInfo after restore = %+v/%v, want two clips and a settled total of 0.5", view, ok)
	}
	weights, err := target.Weights("locomotion")
	if err != nil || len(weights) != 1 || weights[0].ClipID != "run" {
		t.Fatalf("Weights after restore = %+v/%v, want the settled run clip", weights, err)
	}
	if remaining, ok := target.RemainingWeight("locomotion"); !ok || !closeEnough(remaining, 0.5) {
		t.Fatalf("RemainingWeight after restore = %v/%v, want 0.5", remaining, ok)
	}
	if stats := target.Stats(); stats.Admitted != 3 || stats.Settled != 1 || stats.Clips != 3 {
		t.Fatalf("Stats after restore = %+v, want three admissions and one settlement", stats)
	}
	ticket := admitClip(t, target, "locomotion", "dash", 0.2)
	if ticket.Frame != 3 || ticket.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want frame three of generation one", ticket)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewAnimationBlendWindow(blendPolicy())
	admitClip(t, w, "keep", "run", 0.5)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-blend-window"),
		[]byte("{"),
		[]byte(`{"tracks":[],"weights":{}}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := w.WindowInfo("keep")
		if !ok || view.Clips != 1 || view.Frame != 1 {
			t.Fatalf("WindowInfo after payload %d = %+v/%v, want the untouched window", i, view, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Clips != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleBlendCompareBudget(t *testing.T) {
	policy := impl.BlendPolicy{
		WindowFrames:  4096,
		MaxTracks:     16,
		MaxClips:      4096,
		WeightLimit:   1,
		WeightEpsilon: 1e-9,
		CompareBudget: 96,
	}
	w := impl.NewAnimationBlendWindow(policy)
	const tracks = 16
	const perTrack = 4000
	const clipWeight = 1.0 / 4096.0

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	for track := 0; track < tracks; track++ {
		trackID := fmt.Sprintf("track-%02d", track)
		for i := 0; i < perTrack; i++ {
			admitClip(t, w, trackID, fmt.Sprintf("clip-%04d", i), clipWeight)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 24<<20 {
		t.Fatalf("%d clips use %d bytes, want at most 24 MiB", tracks*perTrack, used)
	}

	durations := make([]time.Duration, 0, tracks*perTrack)
	for track := 0; track < tracks; track++ {
		trackID := fmt.Sprintf("track-%02d", track)
		for i := 0; i < perTrack; i++ {
			ticketID := fmt.Sprintf("%s/clip-%04d", trackID, i)
			start := time.Now()
			receipt, err := w.Settle(ticketID)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s: Settle: %v", ticketID, err)
			}
			if !closeEnough(receipt.Weight, clipWeight) {
				t.Fatalf("%s: settled weight = %v, want %v", ticketID, receipt.Weight, clipWeight)
			}
			used, limit := w.CompareBudget()
			if limit != int64(policy.CompareBudget) {
				t.Fatalf("%s: compare limit = %d, want %d", ticketID, limit, policy.CompareBudget)
			}
			if used <= 0 || used > limit {
				t.Fatalf("%s: settlement compared %d clips, want 1..%d", ticketID, used, limit)
			}
			durations = append(durations, elapsed)
		}
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 90*time.Microsecond {
		t.Fatalf("p99 settlement = %v, want at most 90us", p99)
	}

	if stats := w.Stats(); stats.Admitted != tracks*perTrack || stats.Settled != tracks*perTrack || stats.Clips != tracks*perTrack || stats.Windows != tracks {
		t.Fatalf("Stats() = %+v, want %d clips on %d tracks", stats, tracks*perTrack, tracks)
	}
	weights, err := w.Weights("track-00")
	if err != nil || len(weights) != perTrack {
		t.Fatalf("Weights(track-00) = %d/%v, want %d weights", len(weights), err, perTrack)
	}
	remaining, ok := w.RemainingWeight("track-00")
	if !ok || !closeEnough(remaining, 1.0-float64(perTrack)*clipWeight) {
		t.Fatalf("RemainingWeight(track-00) = %v/%v, want %v", remaining, ok, 1.0-float64(perTrack)*clipWeight)
	}
}
