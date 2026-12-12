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

	impl "gsb/batch70-go-game-weather-transition-window"
)

func weatherPolicy() impl.TransitionPolicy {
	return impl.TransitionPolicy{
		WindowFrames:  12,
		MaxZones:      8,
		MaxTickets:    64,
		WeightLimit:   1,
		WeightEpsilon: 1e-9,
		CompareBudget: 64,
	}
}

func admitWeather(t *testing.T, w *impl.WeatherTransitionWindow, zone, weather string, weight float64) impl.SwitchTicket {
	t.Helper()
	ticket, err := w.Admit(zone, weather, weight)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%v): %v", zone, weather, weight, err)
	}
	return ticket
}

func settleWeather(t *testing.T, w *impl.WeatherTransitionWindow, ticketID string) impl.TransitionReceipt {
	t.Helper()
	receipt, err := w.Settle(ticketID)
	if err != nil {
		t.Fatalf("Settle(%q): %v", ticketID, err)
	}
	return receipt
}

func weatherClose(got, want float64) bool {
	return math.Abs(got-want) <= 1e-9
}

func TestApplyPolicyAdoptsTransitionBounds(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	want := impl.TransitionPolicy{
		WindowFrames:  18,
		MaxZones:      10,
		MaxTickets:    96,
		WeightLimit:   2,
		WeightEpsilon: 1e-6,
		CompareBudget: 32,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	badEpsilon := want
	badEpsilon.WeightEpsilon = 0
	if err := w.ApplyPolicy(badEpsilon); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero epsilon = %v, want ErrInvalidArgument", err)
	}
	badWeight := want
	badWeight.WeightLimit = 0
	if err := w.ApplyPolicy(badWeight); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero weight limit = %v, want ErrInvalidArgument", err)
	}
	badFrames := want
	badFrames.WindowFrames = -1
	if err := w.ApplyPolicy(badFrames); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with negative frames = %v, want ErrInvalidArgument", err)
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

func TestAdmitStartsWeatherWindow(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	ticket := admitWeather(t, w, "valley", "rain", 0.4)
	want := impl.SwitchTicket{
		TicketID:   "valley/rain#1",
		ZoneID:     "valley",
		WeatherID:  "rain",
		Weight:     0.4,
		Frame:      1,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := w.TicketInfo("valley/rain#1")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	view, ok := w.WindowInfo("valley")
	if !ok || view.ZoneID != "valley" || view.Target != "rain" || view.Tickets != 1 || view.Frame != 1 || view.Generation != 1 {
		t.Fatalf("WindowInfo = %+v/%v, want one live valley window targeting rain", view, ok)
	}
	if view.Locked || view.Frozen || !weatherClose(view.TotalWeight, 0) || !weatherClose(view.Progress, 0) {
		t.Fatalf("WindowInfo = %+v, want an unlocked window with no settled progress", view)
	}
	if list := w.ListWindows(); len(list) != 1 || list[0].ZoneID != "valley" {
		t.Fatalf("ListWindows() = %+v, want the valley window", list)
	}
}

func TestAdmitRejectsConflictingTargetWeather(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "valley", "rain", 0.3)
	if _, err := w.Admit("valley", "snow", 0.2); !errors.Is(err, impl.ErrWeatherConflict) {
		t.Fatalf("conflicting target weather = %v, want ErrWeatherConflict", err)
	}
	if _, err := w.Admit("valley", "rain", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero weight = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("valley", "rain", -0.25); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative weight = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("valley", "rain", 1.5); !errors.Is(err, impl.ErrWeightLimit) {
		t.Fatalf("weight above the limit = %v, want ErrWeightLimit", err)
	}
	if _, err := w.Admit("ridge", "snow", 0.3); err != nil {
		t.Fatalf("the same weather on another zone = %v, want no error", err)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 4 || stats.Zones != 2 || stats.Tickets != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and four rejected", stats)
	}
}

func TestProgressAdvancesWithSettledWeight(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "valley", "rain", 0.5)
	admitWeather(t, w, "valley", "rain", 0.25)
	settleWeather(t, w, "valley/rain#1")
	settleWeather(t, w, "valley/rain#2")
	progress, ok := w.Progress("valley")
	if !ok || !weatherClose(progress, 0.75) {
		t.Fatalf("Progress = %v/%v, want 0.75", progress, ok)
	}
	view, ok := w.WindowInfo("valley")
	if !ok || view.Tickets != 2 || !weatherClose(view.TotalWeight, 0.75) || view.Locked {
		t.Fatalf("WindowInfo = %+v/%v, want two tickets and a settled total of 0.75", view, ok)
	}
	tickets, err := w.SettledTickets("valley")
	if err != nil || len(tickets) != 2 || tickets[0].TicketID != "valley/rain#1" || tickets[1].TicketID != "valley/rain#2" {
		t.Fatalf("SettledTickets = %+v/%v, want both tickets in identifier order", tickets, err)
	}
	remaining, ok := w.RemainingWeight("valley")
	if !ok || !weatherClose(remaining, 0.25) {
		t.Fatalf("RemainingWeight = %v/%v, want 0.25", remaining, ok)
	}
	if pending, err := w.Pending("valley"); err != nil || len(pending) != 0 {
		t.Fatalf("Pending = %+v/%v, want none", pending, err)
	}
}

func TestSettleConsumesTicketOnce(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "valley", "rain", 0.4)
	receipt := settleWeather(t, w, "valley/rain#1")
	want := impl.TransitionReceipt{
		TicketID:    "valley/rain#1",
		ZoneID:      "valley",
		WeatherID:   "rain",
		Weight:      0.4,
		TotalWeight: 0.4,
		Progress:    0.4,
		Generation:  1,
		Settled:     1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if _, err := w.Settle("valley/rain#1"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle("valley/missing"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	tickets, err := w.TicketsFor("valley")
	if err != nil || len(tickets) != 1 || !tickets[0].Settled {
		t.Fatalf("TicketsFor = %+v/%v, want one settled ticket", tickets, err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats() = %+v, want one settled ticket", stats)
	}
}

func TestSettleRejectsOverLimitWeight(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "valley", "rain", 0.6)
	admitWeather(t, w, "valley", "rain", 0.5)
	admitWeather(t, w, "valley", "rain", 0.3)
	settleWeather(t, w, "valley/rain#1")
	if _, err := w.Settle("valley/rain#2"); !errors.Is(err, impl.ErrWeightLimit) {
		t.Fatalf("Settle above the weight limit = %v, want ErrWeightLimit", err)
	}
	settled, err := w.SettledTickets("valley")
	if err != nil || len(settled) != 1 {
		t.Fatalf("SettledTickets = %+v/%v, want one settled ticket", settled, err)
	}
	pending, err := w.Pending("valley")
	if err != nil || len(pending) != 2 || pending[0].TicketID != "valley/rain#2" || pending[1].TicketID != "valley/rain#3" {
		t.Fatalf("Pending = %+v/%v, want the rejected tickets still pending", pending, err)
	}
	view, ok := w.WindowInfo("valley")
	if !ok || !weatherClose(view.TotalWeight, 0.6) || !weatherClose(view.Progress, 0.6) {
		t.Fatalf("WindowInfo = %+v/%v, want a settled total of 0.6", view, ok)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one settled and one rejected", stats)
	}
}

func TestFreezeStateKeepsProgress(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "valley", "rain", 0.5)
	settleWeather(t, w, "valley/rain#1")
	admitWeather(t, w, "valley", "rain", 0.2)
	view, err := w.FreezeState("valley")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Tickets != 2 || !weatherClose(view.Progress, 0.5) {
		t.Fatalf("FreezeState = %+v, want a frozen window holding a progress of 0.5", view)
	}
	if _, err := w.Admit("valley", "rain", 0.1); !errors.Is(err, impl.ErrZoneFrozen) {
		t.Fatalf("Admit on a frozen window = %v, want ErrZoneFrozen", err)
	}
	if _, err := w.Settle("valley/rain#2"); !errors.Is(err, impl.ErrZoneFrozen) {
		t.Fatalf("Settle on a frozen window = %v, want ErrZoneFrozen", err)
	}
	if _, err := w.FreezeState("ghost"); !errors.Is(err, impl.ErrZoneMissing) {
		t.Fatalf("FreezeState on an unknown zone = %v, want ErrZoneMissing", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one freeze and two rejections", stats)
	}
}

func TestThawStateResumesTransition(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "valley", "rain", 0.5)
	settleWeather(t, w, "valley/rain#1")
	if _, err := w.FreezeState("valley"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := w.ThawState("valley")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || !weatherClose(view.Progress, 0.5) {
		t.Fatalf("ThawState = %+v, want an unfrozen window holding a progress of 0.5", view)
	}
	ticket := admitWeather(t, w, "valley", "rain", 0.2)
	if ticket.Frame != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want frame two of generation one", ticket)
	}
	receipt := settleWeather(t, w, ticket.TicketID)
	if !weatherClose(receipt.Progress, 0.7) || receipt.Settled != 2 {
		t.Fatalf("Settle after thaw = %+v, want progress 0.7 on the second settlement", receipt)
	}
	if _, err := w.ThawState("valley"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen window = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Thawed != 1 || stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestExpireLocksTargetWeather(t *testing.T) {
	policy := weatherPolicy()
	policy.WindowFrames = 4
	w := impl.NewWeatherTransitionWindow(policy)
	admitWeather(t, w, "valley", "rain", 0.5)
	settleWeather(t, w, "valley/rain#1")
	admitWeather(t, w, "valley", "rain", 0.2)
	report, err := w.Expire(10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 1 || report.Locked != 1 || report.Windows != 1 || report.Tickets != 1 {
		t.Fatalf("Expire = %+v, want one expired ticket and one locked window", report)
	}
	view, ok := w.WindowInfo("valley")
	if !ok || !view.Locked || view.Target != "rain" {
		t.Fatalf("WindowInfo after expiry = %+v/%v, want the window locked on rain", view, ok)
	}
	if pending, err := w.Pending("valley"); err != nil || len(pending) != 0 {
		t.Fatalf("Pending after expiry = %+v/%v, want none", pending, err)
	}
	again, err := w.Expire(10)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 0 || again.Locked != 0 || again.Tickets != 1 {
		t.Fatalf("second Expire = %+v, want nothing left to drop", again)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats() = %+v, want one expired ticket", stats)
	}
}

func TestExpireKeepsRunningTransition(t *testing.T) {
	policy := weatherPolicy()
	policy.WindowFrames = 8
	w := impl.NewWeatherTransitionWindow(policy)
	admitWeather(t, w, "valley", "rain", 0.2)
	settleWeather(t, w, "valley/rain#1")
	admitWeather(t, w, "valley", "rain", 0.2)
	kept, err := w.Expire(9)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if kept.Expired != 0 || kept.Locked != 0 || kept.Windows != 1 || kept.Tickets != 2 {
		t.Fatalf("Expire = %+v, want the running window kept with two tickets", kept)
	}
	locked, err := w.Expire(11)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if locked.Expired != 1 || locked.Locked != 1 || locked.Tickets != 1 {
		t.Fatalf("second Expire = %+v, want the idle window locked", locked)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "valley", "rain", 0.5)
	admitWeather(t, w, "ridge", "snow", 0.5)
	settleWeather(t, w, "valley/rain#1")
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Windows != 2 || report.Tickets != 0 || report.Expired != 1 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed windows", report)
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
	ticket := admitWeather(t, w, "valley", "rain", 0.3)
	if ticket.Frame != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want frame one of generation two", ticket)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one live ticket", stats)
	}
}

func TestListWindowsOrdersZones(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "ridge", "rain", 0.2)
	admitWeather(t, w, "valley", "snow", 0.2)
	admitWeather(t, w, "coast", "fog", 0.2)
	list := w.ListWindows()
	if len(list) != 3 {
		t.Fatalf("ListWindows returned %d windows, want 3", len(list))
	}
	want := []string{"coast", "ridge", "valley"}
	for i, id := range want {
		if list[i].ZoneID != id {
			t.Fatalf("ListWindows[%d] = %q, want %q", i, list[i].ZoneID, id)
		}
	}
	if got := w.WindowCount(); got != 3 {
		t.Fatalf("WindowCount = %d, want 3", got)
	}
	if got := w.TicketCount(); got != 3 {
		t.Fatalf("TicketCount = %d, want 3", got)
	}
	if zones := w.FrozenZones(); len(zones) != 0 {
		t.Fatalf("FrozenZones = %+v, want none", zones)
	}
	if _, ok := w.WindowInfo("ghost"); ok {
		t.Fatal("WindowInfo reported an unknown zone")
	}
}

func TestConcurrentSettleDistinctTickets(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	const writers = 8
	const ticketWeight = 0.1
	for i := 0; i < writers; i++ {
		admitWeather(t, w, fmt.Sprintf("zone-%02d", i), "rain", ticketWeight)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Settle(fmt.Sprintf("zone-%02d/rain#1", n))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Settle: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		progress, ok := w.Progress(fmt.Sprintf("zone-%02d", i))
		if !ok || !weatherClose(progress, ticketWeight) {
			t.Fatalf("zone %d progress = %v/%v, want %v", i, progress, ok, ticketWeight)
		}
	}
	if stats := w.Stats(); stats.Settled != writers || stats.Tickets != writers || stats.Zones != writers {
		t.Fatalf("Stats() = %+v, want %d settled tickets", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsProgress(t *testing.T) {
	src := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, src, "valley", "rain", 0.5)
	settleWeather(t, src, "valley/rain#1")
	admitWeather(t, src, "valley", "rain", 0.25)
	admitWeather(t, src, "ridge", "snow", 0.3)
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewWeatherTransitionWindow(impl.TransitionPolicy{WindowFrames: 1, MaxZones: 1, MaxTickets: 1, WeightLimit: 1, WeightEpsilon: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	view, ok := target.WindowInfo("valley")
	if !ok || view.Tickets != 2 || !weatherClose(view.TotalWeight, 0.5) || !weatherClose(view.Progress, 0.5) || view.Target != "rain" || view.Frame != 2 {
		t.Fatalf("WindowInfo after restore = %+v/%v, want the valley window with a progress of 0.5", view, ok)
	}
	progress, ok := target.Progress("valley")
	if !ok || !weatherClose(progress, 0.5) {
		t.Fatalf("Progress after restore = %v/%v, want 0.5", progress, ok)
	}
	remaining, ok := target.RemainingWeight("valley")
	if !ok || !weatherClose(remaining, 0.5) {
		t.Fatalf("RemainingWeight after restore = %v/%v, want 0.5", remaining, ok)
	}
	if stats := target.Stats(); stats.Admitted != 3 || stats.Settled != 1 || stats.Tickets != 3 {
		t.Fatalf("Stats after restore = %+v, want three admissions and one settlement", stats)
	}
	ticket := admitWeather(t, target, "valley", "rain", 0.2)
	if ticket.Frame != 3 || ticket.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want frame three of generation one", ticket)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewWeatherTransitionWindow(weatherPolicy())
	admitWeather(t, w, "valley", "rain", 0.5)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-weather-window"),
		[]byte("{"),
		[]byte(`{"zones":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := w.WindowInfo("valley")
		if !ok || view.Tickets != 1 || view.Frame != 1 || view.Target != "rain" {
			t.Fatalf("WindowInfo after payload %d = %+v/%v, want the untouched window", i, view, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Tickets != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleTransitionBudget(t *testing.T) {
	policy := impl.TransitionPolicy{
		WindowFrames:  4096,
		MaxZones:      12,
		MaxTickets:    3000,
		WeightLimit:   1,
		WeightEpsilon: 1e-9,
		CompareBudget: 64,
	}
	w := impl.NewWeatherTransitionWindow(policy)
	const zones = 12
	const perZone = 250
	const ticketWeight = 1.0 / 4096.0

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	for zone := 0; zone < zones; zone++ {
		zoneID := fmt.Sprintf("zone-%02d", zone)
		for i := 0; i < perZone; i++ {
			admitWeather(t, w, zoneID, "storm", ticketWeight)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 20<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 20 MiB", zones*perZone, used)
	}

	durations := make([]time.Duration, 0, zones*perZone)
	for zone := 0; zone < zones; zone++ {
		zoneID := fmt.Sprintf("zone-%02d", zone)
		for i := 0; i < perZone; i++ {
			ticketID := fmt.Sprintf("%s/storm#%d", zoneID, i+1)
			start := time.Now()
			receipt, err := w.Settle(ticketID)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s: Settle: %v", ticketID, err)
			}
			if !weatherClose(receipt.Weight, ticketWeight) {
				t.Fatalf("%s: settled weight = %v, want %v", ticketID, receipt.Weight, ticketWeight)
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
	if p99 > 120*time.Microsecond {
		t.Fatalf("p99 settlement = %v, want at most 120us", p99)
	}

	if stats := w.Stats(); stats.Admitted != zones*perZone || stats.Settled != zones*perZone || stats.Tickets != zones*perZone || stats.Zones != zones {
		t.Fatalf("Stats() = %+v, want %d tickets on %d zones", stats, zones*perZone, zones)
	}
	progress, ok := w.Progress("zone-00")
	if !ok || !weatherClose(progress, float64(perZone)*ticketWeight) {
		t.Fatalf("Progress(zone-00) = %v/%v, want %v", progress, ok, float64(perZone)*ticketWeight)
	}
	remaining, ok := w.RemainingWeight("zone-00")
	if !ok || !weatherClose(remaining, 1.0-float64(perZone)*ticketWeight) {
		t.Fatalf("RemainingWeight(zone-00) = %v/%v, want %v", remaining, ok, 1.0-float64(perZone)*ticketWeight)
	}
}
