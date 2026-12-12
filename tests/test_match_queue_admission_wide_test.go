package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-match-queue-admission"
)

// Expiry and rotation scenarios: timed-out seats are requeued and a new
// generation drops every old-generation seat.
func TestExpireRequeuesTimedOutSeats(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	short := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	long := enqueuePlayer(t, g, "player-b", "duel", 1100)
	view := g.Expire(1100)
	if view.Now != 1100 || view.Seats != 1 || view.Segments != 1 || view.Requeued != 1 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one seat requeued at generation one", view)
	}
	if _, ok := g.SeatInfo(short.SeatID); ok {
		t.Fatalf("SeatInfo(%q) still reports the expired seat", short.SeatID)
	}
	if _, ok := g.SeatInfo(long.SeatID); !ok {
		t.Fatalf("SeatInfo(%q) lost a seat inside its lease", long.SeatID)
	}
	if segment, ok := g.SegmentInfo("ranked"); !ok || segment.Queued != 1 || segment.Seats != 0 {
		t.Fatalf("SegmentInfo = %+v/%v, want the player still queued without a seat", segment, ok)
	}
	if budget := g.Budget(); budget.Used != 2 || budget.Seats != 1 {
		t.Fatalf("Budget = %+v, want two queued players and one live seat", budget)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired seat", stats)
	}
}

func TestRotateDropsOldGenerationSeats(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	seat := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	view := g.Rotate(2000)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released seat", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(seat.SeatID, 2000); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation seat = %v, want ErrStaleGeneration", err)
	}
	if _, ok := g.SegmentInfo("ranked"); ok {
		t.Fatalf("SegmentInfo still reports the old-generation segment")
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two capacity", budget)
	}
	fresh := enqueuePlayer(t, g, "player-a", "ranked", 2000)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

// Recovery scenarios: a frozen gate admits no entries but still lets queued
// players exit, and a snapshot resumes on another instance.
func TestFreezeThawStopsEntriesButAllowsExits(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	seat := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	frozen, err := g.FreezeState("season-rollover")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "season-rollover" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if _, err := g.Admit(impl.QueueRequest{PlayerID: "player-b", SegmentID: "ranked"}, 1010); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("entry on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(seat.SeatID, 1030); err != nil {
		t.Fatalf("settlement on a frozen gate: %v", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running gate", thawed)
	}
	entry := enqueuePlayer(t, g, "player-b", "ranked", 1040)
	if entry.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", entry)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Settled != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw, one settlement and two entries", stats)
	}
}

func TestSnapshotRestoreKeepsQueueAndSeats(t *testing.T) {
	policy := queuePolicy()
	policy.MaxPerPlayer = 2
	g := impl.NewMatchQueueGate(policy)
	first := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	second := enqueuePlayer(t, g, "player-b", "duel", 1000)
	if _, err := g.Settle(first.SeatID, 1030); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewMatchQueueGate(impl.QueuePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 1 || budget.Remaining != 999 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want one queued player", budget)
	}
	if seat, ok := target.SeatInfo(second.SeatID); !ok || seat.State != impl.SeatPending || seat.PlayerID != "player-b" {
		t.Fatalf("SeatInfo after restore = %+v/%v, want the pending seat", seat, ok)
	}
	if queue, ok := target.QueueInfo("ranked"); !ok || queue.Queued != 0 || queue.Settled != 1 {
		t.Fatalf("QueueInfo after restore = %+v/%v, want the settled ranked queue", queue, ok)
	}
	if _, err := target.Settle(second.SeatID, 1040); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget after restoring settlement = %+v, want the capacity released", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayload(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	seat := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewMatchQueueGate(queuePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-match-queue"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 1 || budget.Seats != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous queue", i, budget)
		}
		if current, ok := target.SeatInfo(seat.SeatID); !ok || current.State != impl.SeatPending {
			t.Fatalf("SeatInfo after rejected payload %d = %+v/%v, want the pending seat", i, current, ok)
		}
	}
}

// Concurrency scenarios use different players; the same player is exercised
// only by sequential admission tests.
func TestConcurrentDistinctPlayersEnqueueIndependently(t *testing.T) {
	policy := queuePolicy()
	policy.MaxSeats = 8
	policy.QueueCapacity = 8
	policy.MaxWatermark = 8
	policy.MaxPerPlayer = 1
	g := impl.NewMatchQueueGate(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(impl.QueueRequest{PlayerID: fmt.Sprintf("player-%02d", n), SegmentID: "ranked"}, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if queue, ok := g.QueueInfo("ranked"); !ok || queue.Queued != writers || queue.Seats != writers {
		t.Fatalf("QueueInfo = %+v/%v, want %d queued players", queue, ok, writers)
	}
	if budget := g.Budget(); budget.Used != writers || budget.Seats != writers {
		t.Fatalf("Budget = %+v, want %d reserved seats", budget, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideMatchQueueMeetsMemoryAndLatencyBudget(t *testing.T) {
	const maxCompare = 36
	for _, total := range []int{50000, 100000} {
		policy := impl.QueuePolicy{
			MaxSegments:   1,
			MaxSeats:      total,
			MaxPerPlayer:  1,
			QueueCapacity: total * 2,
			SeatTTL:       1 << 30,
			MaxWatermark:  total,
			MaxCompare:    maxCompare,
		}
		g := impl.NewMatchQueueGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		admitDurations := make([]time.Duration, 0, total)
		seatIDs := make([]string, 0, total)
		for i := 0; i < total; i++ {
			req := impl.QueueRequest{PlayerID: fmt.Sprintf("player-%07d", i), SegmentID: "ranked"}
			start := time.Now()
			seat, err := g.Admit(req, 1000)
			admitDurations = append(admitDurations, time.Since(start))
			if err != nil {
				t.Fatalf("%d seats: Admit(%q): %v", total, req.PlayerID, err)
			}
			seatIDs = append(seatIDs, seat.SeatID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 80<<20 {
			t.Fatalf("%d seats use %d bytes, want at most 80 MiB", total, used)
		}
		sort.Slice(admitDurations, func(i, j int) bool { return admitDurations[i] < admitDurations[j] })
		admitP99 := admitDurations[len(admitDurations)*99/100-1]
		if admitP99 > 320*time.Microsecond {
			t.Fatalf("%d seats p99 admit = %v, want at most 320us", total, admitP99)
		}

		const probes = 2000
		settleDurations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := g.Settle(seatIDs[i], 1030)
			settleDurations = append(settleDurations, time.Since(start))
			if err != nil {
				t.Fatalf("%d seats: Settle(%q): %v", total, seatIDs[i], err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d seats: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
		}
		sort.Slice(settleDurations, func(i, j int) bool { return settleDurations[i] < settleDurations[j] })
		settleP99 := settleDurations[len(settleDurations)*99/100-1]
		if settleP99 > 320*time.Microsecond {
			t.Fatalf("%d seats p99 settle = %v, want at most 320us", total, settleP99)
		}
		if stats := g.Stats(); stats.Queued != total-probes || stats.Admitted != int64(total) {
			t.Fatalf("%d seats: Stats = %+v, want every seat counted", total, stats)
		}
	}
}
