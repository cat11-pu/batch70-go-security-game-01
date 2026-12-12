package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-path-request-gate"
)

func gatePolicy() impl.GatePolicy {
	return impl.GatePolicy{
		MaxBatches:       8,
		MaxSeatsPerBatch: 4,
		MaxTickets:       32,
		MaxQueue:         16,
		SeatTTL:          8,
		CompareBudget:    32,
	}
}

func admitPath(t *testing.T, g *impl.PathRequestGate, request, batch, grid string, at uint64) impl.PathTicket {
	t.Helper()
	ticket, err := g.Admit(request, batch, grid, at)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%q,%d): %v", request, batch, grid, at, err)
	}
	return ticket
}

func TestApplyPolicyAdoptsGateBounds(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	want := impl.GatePolicy{
		MaxBatches:       12,
		MaxSeatsPerBatch: 6,
		MaxTickets:       512,
		MaxQueue:         64,
		SeatTTL:          16,
		CompareBudget:    96,
	}
	if err := g.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	bad := want
	bad.CompareBudget = 0
	if err := g.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := g.Policy(); got != want {
		t.Fatalf("Policy() after a rejected ApplyPolicy = %+v, want the previous bounds %+v", got, want)
	}
	if list := g.ListBatches(); len(list) != 0 {
		t.Fatalf("ListBatches() = %+v, want none", list)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitGrantsBatchSeat(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	ticket := admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	want := impl.PathTicket{
		TicketID:   "req-1@batch-1",
		BatchID:    "batch-1",
		RequestID:  "req-1",
		Grid:       "grid-7",
		Seat:       1,
		Generation: 1,
		ExpiresAt:  9,
		State:      impl.TicketLeased,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := g.TicketInfo("req-1@batch-1")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	wantBatch := impl.BatchView{
		BatchID:    "batch-1",
		Generation: 1,
		Seats:      4,
		Occupied:   1,
	}
	view, ok := g.BatchInfo("batch-1")
	if !ok || view != wantBatch {
		t.Fatalf("BatchInfo = %+v/%v, want %+v", view, ok, wantBatch)
	}
	if free, ok := g.Free("batch-1"); !ok || free != 3 {
		t.Fatalf("Free = %d/%v, want three free seats", free, ok)
	}
}

func TestAdmitRejectsReplayedRequest(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	if _, err := g.Admit("req-1", "batch-2", "grid-7", 2); !errors.Is(err, impl.ErrRequestAdmitted) {
		t.Fatalf("Admit with the same request = %v, want ErrRequestAdmitted", err)
	}
	if _, err := g.Admit("req-2", "batch-ghost", "grid-7", 2); !errors.Is(err, impl.ErrBatchMissing) {
		t.Fatalf("Admit into an unknown batch = %v, want ErrBatchMissing", err)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one admission and two rejections", stats)
	}
}

func TestAdmitRejectsSeatsBeyondBatchCap(t *testing.T) {
	policy := gatePolicy()
	policy.MaxSeatsPerBatch = 2
	g := impl.NewPathRequestGate(policy)
	admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	admitPath(t, g, "req-2", "batch-1", "grid-7", 2)
	if _, err := g.Admit("req-3", "batch-1", "grid-7", 3); !errors.Is(err, impl.ErrSeatCap) {
		t.Fatalf("Admit beyond the seat cap = %v, want ErrSeatCap", err)
	}
	view, ok := g.BatchInfo("batch-1")
	if !ok || view.Occupied != 2 || view.Seats != 2 {
		t.Fatalf("BatchInfo = %+v/%v, want both seats occupied", view, ok)
	}
	if free, ok := g.Free("batch-1"); !ok || free != 0 {
		t.Fatalf("Free = %d/%v, want no free seats", free, ok)
	}
	if stats := g.Stats(); stats.Admitted != 2 || stats.Rejected != 1 || stats.Occupied != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and one rejected", stats)
	}
}

func TestSeatUsageReportsOccupiedSeats(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	admitPath(t, g, "req-2", "batch-1", "grid-7", 2)
	admitPath(t, g, "req-3", "batch-2", "grid-9", 1)
	first, err := g.SeatUsage("batch-1")
	if err != nil {
		t.Fatalf("SeatUsage: %v", err)
	}
	want := impl.SeatUsageView{BatchID: "batch-1", Occupied: 2, Capacity: 4, Generation: 1}
	if first != want {
		t.Fatalf("SeatUsage(batch-1) = %+v, want %+v", first, want)
	}
	second, err := g.SeatUsage("batch-2")
	if err != nil || second.Occupied != 1 {
		t.Fatalf("SeatUsage(batch-2) = %+v/%v, want one occupied seat", second, err)
	}
	if _, err := g.SeatUsage("batch-ghost"); !errors.Is(err, impl.ErrBatchMissing) {
		t.Fatalf("SeatUsage on an unknown batch = %v, want ErrBatchMissing", err)
	}
	tickets, err := g.TicketsFor("batch-1")
	if err != nil || len(tickets) != 2 || tickets[0].Seat != 1 || tickets[1].Seat != 2 {
		t.Fatalf("TicketsFor = %+v/%v, want two tickets in seat order", tickets, err)
	}
	if list := g.ListBatches(); len(list) != 2 || list[0].BatchID != "batch-1" || list[1].BatchID != "batch-2" {
		t.Fatalf("ListBatches() = %+v, want two batches ordered by identifier", list)
	}
}

func TestCancelReleasesSeatOnce(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	ticket := admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	receipt, err := g.Cancel(ticket.TicketID, "player-left", 2)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "req-1@batch-1",
		BatchID:    "batch-1",
		RequestID:  "req-1",
		Seat:       1,
		Generation: 1,
		Released:   true,
		Occupied:   0,
	}
	if receipt != want {
		t.Fatalf("Cancel = %+v, want %+v", receipt, want)
	}
	if _, err := g.Cancel(ticket.TicketID, "player-left", 2); !errors.Is(err, impl.ErrTicketCancelled) {
		t.Fatalf("second Cancel = %v, want ErrTicketCancelled", err)
	}
	stored, ok := g.TicketInfo(ticket.TicketID)
	if !ok || stored.State != impl.TicketCancelled {
		t.Fatalf("TicketInfo after cancel = %+v/%v, want a cancelled ticket", stored, ok)
	}
	next := admitPath(t, g, "req-2", "batch-1", "grid-7", 3)
	if next.Seat != 1 {
		t.Fatalf("Admit after cancel = %+v, want the freed seat reused", next)
	}
	if stats := g.Stats(); stats.Cancelled != 1 || stats.Occupied != 1 {
		t.Fatalf("Stats() = %+v, want one cancellation and one occupied seat", stats)
	}
}

func TestCancelRejectsSettledTicket(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	ticket := admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	if _, err := g.Settle(ticket.TicketID, 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := g.Cancel(ticket.TicketID, "player-left", 3); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("Cancel after settle = %v, want ErrTicketSettled", err)
	}
	if _, err := g.Cancel("req-ghost@batch-1", "player-left", 3); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Cancel on an unknown ticket = %v, want ErrTicketMissing", err)
	}
}

func TestSettleReleasesSeatOnce(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	ticket := admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	receipt, err := g.Settle(ticket.TicketID, 5)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if !receipt.Released || receipt.Occupied != 0 || receipt.Seat != 1 {
		t.Fatalf("Settle = %+v, want the seat released", receipt)
	}
	if _, err := g.Settle(ticket.TicketID, 5); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if got, ok := g.SettlementOf(ticket.TicketID); !ok || !got.Released {
		t.Fatalf("SettlementOf = %+v/%v, want the recorded release", got, ok)
	}
	if view, ok := g.BatchInfo("batch-1"); !ok || view.Occupied != 0 {
		t.Fatalf("BatchInfo after settle = %+v/%v, want the seat released", view, ok)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Occupied != 0 {
		t.Fatalf("Stats() = %+v, want one settlement and no occupied seat", stats)
	}
}

func TestSettleRejectsCancelledTicket(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	ticket := admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	if _, err := g.Cancel(ticket.TicketID, "player-left", 2); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 3); !errors.Is(err, impl.ErrTicketCancelled) {
		t.Fatalf("Settle after cancel = %v, want ErrTicketCancelled", err)
	}
	if _, err := g.Settle("req-ghost@batch-1", 3); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
}

func TestExpireReclaimsOverdueSeats(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	first := admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	second := admitPath(t, g, "req-2", "batch-1", "grid-7", 5)
	report, err := g.Expire(9)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 1 || report.Batches != 1 || report.Released != 1 {
		t.Fatalf("Expire = %+v, want the first seat reclaimed", report)
	}
	if stored, ok := g.TicketInfo(first.TicketID); !ok || stored.State != impl.TicketExpired {
		t.Fatalf("TicketInfo(first) = %+v/%v, want an expired ticket", stored, ok)
	}
	if stored, ok := g.TicketInfo(second.TicketID); !ok || stored.State != impl.TicketLeased {
		t.Fatalf("TicketInfo(second) = %+v/%v, want the second seat kept", stored, ok)
	}
	again, err := g.Expire(30)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 1 || again.Released != 1 {
		t.Fatalf("second Expire = %+v, want the remaining seat reclaimed", again)
	}
	third, err := g.Expire(30)
	if err != nil {
		t.Fatalf("third Expire: %v", err)
	}
	if third.Expired != 0 {
		t.Fatalf("third Expire reclaimed %d seats, want 0", third.Expired)
	}
	if stats := g.Stats(); stats.Expired != 2 || stats.Occupied != 0 {
		t.Fatalf("Stats() = %+v, want two expired tickets", stats)
	}
}

func TestFreezeStateQueuesRequestsWithoutSeats(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	view, err := g.FreezeState("batch-1")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Occupied != 0 {
		t.Fatalf("FreezeState = %+v, want a frozen empty batch", view)
	}
	if _, err := g.Admit("req-1", "batch-1", "grid-7", 1); !errors.Is(err, impl.ErrBatchFrozen) {
		t.Fatalf("Admit on a frozen batch = %v, want ErrBatchFrozen", err)
	}
	if _, err := g.Enqueue("req-1", "batch-1", "grid-7", 2); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if _, err := g.Enqueue("req-2", "batch-1", "grid-8", 3); err != nil {
		t.Fatalf("second Enqueue: %v", err)
	}
	usage, err := g.SeatUsage("batch-1")
	if err != nil || usage.Occupied != 0 {
		t.Fatalf("SeatUsage = %+v/%v, want no occupied seat while frozen", usage, err)
	}
	queued, err := g.Queue("batch-1")
	if err != nil || len(queued) != 2 || queued[0].RequestID != "req-1" {
		t.Fatalf("Queue = %+v/%v, want two parked requests in arrival order", queued, err)
	}
	if length, err := g.QueueLen("batch-1"); err != nil || length != 2 {
		t.Fatalf("QueueLen = %d/%v, want 2", length, err)
	}
	stored, ok := g.BatchInfo("batch-1")
	if !ok || !stored.Frozen || stored.Queued != 2 || stored.Occupied != 0 {
		t.Fatalf("BatchInfo after freeze = %+v/%v, want two parked requests without seats", stored, ok)
	}
	if _, err := g.FreezeState("batch-ghost"); !errors.Is(err, impl.ErrBatchMissing) {
		t.Fatalf("FreezeState on an unknown batch = %v, want ErrBatchMissing", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Queued != 2 || stats.Occupied != 0 {
		t.Fatalf("Stats() = %+v, want one frozen batch with two parked requests", stats)
	}
}

func TestThawStateDispatchesQueuedRequests(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	if _, err := g.FreezeState("batch-1"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := g.Enqueue("req-1", "batch-1", "grid-7", 1); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if _, err := g.Enqueue("req-2", "batch-1", "grid-8", 2); err != nil {
		t.Fatalf("second Enqueue: %v", err)
	}
	view, err := g.ThawState("batch-1")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || view.Queued != 2 {
		t.Fatalf("ThawState = %+v, want an unfrozen batch with two parked requests", view)
	}
	dispatched, err := g.Dispatch("batch-1", 2)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if len(dispatched) != 2 || dispatched[0].RequestID != "req-1" || dispatched[1].RequestID != "req-2" {
		t.Fatalf("Dispatch = %+v, want the two parked requests in arrival order", dispatched)
	}
	if length, err := g.QueueLen("batch-1"); err != nil || length != 0 {
		t.Fatalf("QueueLen after dispatch = %d/%v, want an empty queue", length, err)
	}
	stored, ok := g.BatchInfo("batch-1")
	if !ok || stored.Occupied != 2 || stored.Queued != 0 {
		t.Fatalf("BatchInfo after dispatch = %+v/%v, want two occupied seats", stored, ok)
	}
	if _, err := g.ThawState("batch-1"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen batch = %v, want ErrInvalidArgument", err)
	}
	if stats := g.Stats(); stats.Thawed != 1 || stats.Dispatched != 2 || stats.Occupied != 2 {
		t.Fatalf("Stats() = %+v, want one thaw and two dispatched requests", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	first := admitPath(t, g, "req-1", "batch-1", "grid-7", 1)
	admitPath(t, g, "req-2", "batch-2", "grid-9", 1)
	report, err := g.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Released != 2 || report.Admitted != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two released seats", report)
	}
	if got := g.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := g.Settle(first.TicketID, 2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Settle across generations = %v, want ErrGenerationStale", err)
	}
	if _, err := g.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := g.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	ticket := admitPath(t, g, "req-3", "batch-1", "grid-7", 3)
	if ticket.Seat != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want seat one of generation two", ticket)
	}
	if stats := g.Stats(); stats.Rotated != 1 || stats.Occupied != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one occupied seat", stats)
	}
}

func TestConcurrentAdmitOnDistinctBatches(t *testing.T) {
	policy := gatePolicy()
	policy.MaxBatches = 8
	g := impl.NewPathRequestGate(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("req-%d", n), fmt.Sprintf("batch-%d", n), "grid-7", 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		view, ok := g.BatchInfo(fmt.Sprintf("batch-%d", i))
		if !ok || view.Occupied != 1 || view.Seats != policy.MaxSeatsPerBatch {
			t.Fatalf("BatchInfo(batch-%d) after the race = %+v/%v, want one occupied seat", i, view, ok)
		}
	}
	if stats := g.Stats(); stats.Batches != writers || stats.Admitted != writers || stats.Occupied != writers {
		t.Fatalf("Stats() = %+v, want %d batches with one seat each", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsSeats(t *testing.T) {
	src := impl.NewPathRequestGate(gatePolicy())
	first := admitPath(t, src, "req-1", "batch-1", "grid-7", 1)
	admitPath(t, src, "req-2", "batch-1", "grid-7", 2)
	admitPath(t, src, "req-3", "batch-2", "grid-9", 1)
	if _, err := src.Settle(first.TicketID, 3); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewPathRequestGate(impl.GatePolicy{MaxBatches: 1, MaxSeatsPerBatch: 1, MaxTickets: 1, MaxQueue: 1, SeatTTL: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	firstBatch, ok := target.BatchInfo("batch-1")
	if !ok || firstBatch.Occupied != 1 || firstBatch.Seats != 4 {
		t.Fatalf("BatchInfo after restore = %+v/%v, want one occupied of four seats", firstBatch, ok)
	}
	if stats := target.Stats(); stats.Batches != 2 || stats.Admitted != 3 || stats.Settled != 1 {
		t.Fatalf("Stats after restore = %+v, want both batches and both counters", stats)
	}
	ticket := admitPath(t, target, "req-4", "batch-1", "grid-7", 4)
	if ticket.Seat != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want seat two of generation one", ticket)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	g := impl.NewPathRequestGate(gatePolicy())
	ticket := admitPath(t, g, "keep", "batch-1", "grid-7", 1)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-path-gate"),
		[]byte("{"),
		[]byte(`{"batches":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := g.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		stored, ok := g.TicketInfo(ticket.TicketID)
		if !ok || stored.State != impl.TicketLeased || stored.Seat != 1 {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the untouched ticket", i, stored, ok)
		}
		if stats := g.Stats(); stats.Admitted != 1 || stats.Occupied != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleAdmitMeetsP99Budget(t *testing.T) {
	policy := impl.GatePolicy{
		MaxBatches:       8,
		MaxSeatsPerBatch: 9000,
		MaxTickets:       72000,
		MaxQueue:         72000,
		SeatTTL:          1 << 20,
		CompareBudget:    32,
	}
	g := impl.NewPathRequestGate(policy)
	const batches = 8
	const perBatch = 9000

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	durations := make([]time.Duration, 0, batches*perBatch)
	for n := 0; n < perBatch; n++ {
		for b := 0; b < batches; b++ {
			batch := fmt.Sprintf("batch-%d", b)
			start := time.Now()
			ticket, err := g.Admit(fmt.Sprintf("req-%d-%d", b, n), batch, "grid-7", uint64(n+1))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s request %d: Admit: %v", batch, n, err)
			}
			if ticket.Seat != n+1 {
				t.Fatalf("%s request %d: seat = %d, want %d", batch, n, ticket.Seat, n+1)
			}
			budget := g.Budget()
			if budget.CompareUsed <= 0 || budget.CompareUsed > policy.CompareBudget {
				t.Fatalf("%s request %d: admission compared %d seats, want 1..%d", batch, n, budget.CompareUsed, policy.CompareBudget)
			}
			durations = append(durations, elapsed)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 40<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 40 MiB", batches*perBatch, used)
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 45*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 45us", p99)
	}

	report, err := g.Expire(uint64(perBatch + policy.SeatTTL + 10))
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != batches*perBatch || report.Released != batches*perBatch {
		t.Fatalf("Expire = %+v, want every seat released", report)
	}
	if stats := g.Stats(); stats.Admitted != batches*perBatch || stats.Occupied != 0 || stats.Batches != batches {
		t.Fatalf("Stats() = %+v, want %d admissions across %d batches", stats, batches*perBatch, batches)
	}
	if count := g.CompareCount(); count <= 0 {
		t.Fatalf("CompareCount() = %d, want a positive count", count)
	}
}
