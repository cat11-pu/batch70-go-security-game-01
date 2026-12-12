package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-spawn-wave-window"
)

func TestWaveInfoAndListWavesOrder(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	admitSpawn(t, w, "crypt-south", "archer", 1)
	admitSpawn(t, w, "crypt-east", "bob", 1)
	admitSpawn(t, w, "crypt-north", "skeleton", 1)
	list := w.ListWaves()
	if len(list) != 3 {
		t.Fatalf("ListWaves returned %d waves, want 3", len(list))
	}
	want := []string{"crypt-east", "crypt-north", "crypt-south"}
	for i, id := range want {
		if list[i].WaveID != id {
			t.Fatalf("ListWaves[%d] = %q, want %q", i, list[i].WaveID, id)
		}
	}
	view, ok := w.WaveInfo("crypt-north")
	if !ok || view.Target != 20 || view.Spawned != 0 || view.Pending != 1 || view.Slice != 0 {
		t.Fatalf("WaveInfo = %+v/%v, want one pending batch at slice zero", view, ok)
	}
	if _, ok := w.WaveInfo("ghost"); ok {
		t.Fatal("WaveInfo reported an unknown wave")
	}
	tickets, err := w.TicketsFor("crypt-north")
	if err != nil || len(tickets) != 1 || tickets[0].MonsterKey != "skeleton" {
		t.Fatalf("TicketsFor = %+v/%v, want the skeleton ticket", tickets, err)
	}
	pending, err := w.Pending("crypt-north")
	if err != nil || len(pending) != 1 || pending[0].Settled {
		t.Fatalf("Pending = %+v/%v, want one unsettled ticket", pending, err)
	}
	if _, err := w.TicketsFor("ghost"); !errors.Is(err, impl.ErrWaveMissing) {
		t.Fatalf("TicketsFor on an unknown wave = %v, want ErrWaveMissing", err)
	}
}

func TestRemainingTargetTracksSettlement(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	admitSpawn(t, w, "wave-1", "a", 12)
	if remaining, ok := w.RemainingTarget("wave-1"); !ok || remaining != 20 {
		t.Fatalf("RemainingTarget before settlement = %d/%v, want 20", remaining, ok)
	}
	if _, err := w.Admit("wave-1", "b", 9); !errors.Is(err, impl.ErrTargetExceeded) {
		t.Fatalf("admission over the remaining target = %v, want ErrTargetExceeded", err)
	}
	settleSpawn(t, w, "wave-1/a")
	if remaining, ok := w.RemainingTarget("wave-1"); !ok || remaining != 8 {
		t.Fatalf("RemainingTarget after settlement = %d/%v, want 8", remaining, ok)
	}
	admitSpawn(t, w, "wave-1", "b", 8)
	settleSpawn(t, w, "wave-1/b")
	if remaining, ok := w.RemainingTarget("wave-1"); !ok || remaining != 0 {
		t.Fatalf("RemainingTarget at the target = %d/%v, want 0", remaining, ok)
	}
	view, ok := w.WaveInfo("wave-1")
	if !ok || !view.Closed || view.Spawned != 20 {
		t.Fatalf("WaveInfo = %+v/%v, want a closed wave at twenty spawned", view, ok)
	}
	if _, ok := w.RemainingTarget("ghost"); ok {
		t.Fatal("RemainingTarget reported a target for an unknown wave")
	}
}

func TestCaptureRestoreKeepsWaveState(t *testing.T) {
	src := impl.NewSpawnWaveWindow(wavePolicy())
	admitSpawn(t, src, "wave-1", "a", 3)
	admitSpawn(t, src, "wave-1", "b", 2)
	settleSpawn(t, src, "wave-1/a")
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewSpawnWaveWindow(impl.WavePolicy{SliceTicks: 1, MaxWaves: 1, MaxTickets: 1, TargetCount: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	view, ok := target.WaveInfo("wave-1")
	if !ok || view.Spawned != 3 || view.Pending != 1 || view.Target != 20 {
		t.Fatalf("WaveInfo after restore = %+v/%v, want three spawned and one pending", view, ok)
	}
	if remaining, ok := target.RemainingTarget("wave-1"); !ok || remaining != 17 {
		t.Fatalf("RemainingTarget after restore = %d/%v, want 17", remaining, ok)
	}
	receipt, err := target.Settle("wave-1/b")
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if receipt.Spawned != 5 || receipt.Remaining != 15 {
		t.Fatalf("Settle after restore = %+v, want five spawned and fifteen remaining", receipt)
	}
	ticket := admitSpawn(t, target, "wave-1", "c", 5)
	if ticket.Slice != 0 || ticket.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want slice zero of generation one", ticket)
	}
	if stats := target.Stats(); stats.Admitted != 3 || stats.Settled != 2 || stats.Tickets != 3 {
		t.Fatalf("Stats after restore = %+v, want three admissions and two settlements", stats)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	admitSpawn(t, w, "keep", "a", 4)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-spawn-wave"),
		[]byte("{"),
		[]byte(`{"waves":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := w.WaveInfo("keep")
		if !ok || view.Pending != 1 || view.Spawned != 0 || view.Slice != 0 {
			t.Fatalf("WaveInfo after payload %d = %+v/%v, want the untouched wave", i, view, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Tickets != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestConcurrentDistinctWavesAdvanceIndependently(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			waveID := fmt.Sprintf("wave-%02d", n)
			if _, err := w.Admit(waveID, "monster-a", 1); err != nil {
				errs[n] = err
				return
			}
			_, errs[n] = w.Advance(waveID, 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		waveID := fmt.Sprintf("wave-%02d", i)
		view, ok := w.WaveInfo(waveID)
		if !ok || view.Slice != 1 || view.Pending != 1 {
			t.Fatalf("WaveInfo(%q) = %+v/%v, want slice one with one pending batch", waveID, view, ok)
		}
	}
	if stats := w.Stats(); stats.Admitted != writers || stats.Waves != writers {
		t.Fatalf("Stats() = %+v, want %d waves admitted", stats, writers)
	}
}

func TestWideSpawnWaveMeetsMemoryAndCompareBudget(t *testing.T) {
	const waves = 48
	const perWave = 2500
	policy := impl.WavePolicy{
		SliceTicks:    1 << 30,
		MaxWaves:      waves,
		MaxTickets:    waves * perWave,
		TargetCount:   perWave,
		CompareBudget: 128,
	}
	w := impl.NewSpawnWaveWindow(policy)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for wave := 0; wave < waves; wave++ {
		waveID := fmt.Sprintf("wave-%02d", wave)
		for i := 0; i < perWave; i++ {
			if _, err := w.Admit(waveID, fmt.Sprintf("monster-%04d", i), 1); err != nil {
				t.Fatalf("%s: Admit(monster-%04d): %v", waveID, i, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 64 MiB", waves*perWave, used)
	}

	const probes = 2000
	durations := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		ticketID := fmt.Sprintf("wave-%02d/monster-%04d", i%waves, i%perWave)
		start := time.Now()
		receipt, err := w.Settle(ticketID)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("%s: Settle: %v", ticketID, err)
		}
		if receipt.Count != 1 {
			t.Fatalf("%s: settled count = %d, want 1", ticketID, receipt.Count)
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
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 800*time.Microsecond {
		t.Fatalf("p99 settlement = %v, want at most 800us", p99)
	}

	if stats := w.Stats(); stats.Admitted != waves*perWave || stats.Settled != probes || stats.Waves != waves {
		t.Fatalf("Stats() = %+v, want %d admissions on %d waves", stats, waves*perWave, waves)
	}
}
