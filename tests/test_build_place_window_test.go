package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-build-place-window"
)

func placePolicy() impl.PlacementPolicy {
	return impl.PlacementPolicy{
		MaxCells:        12,
		MaxTickets:      48,
		MaxPerCell:      8,
		FootprintBudget: 2000,
		MaxSeq:          100000,
		MaxHold:         600,
		MaxCompares:     192,
	}
}

func admitTicket(t *testing.T, w *impl.BuildPlaceWindow, cellID, ticketID string, footprint, hold int) impl.TicketView {
	t.Helper()
	view, err := w.Admit(cellID, ticketID, footprint, hold)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", cellID, ticketID, footprint, hold, err)
	}
	return view
}

// Admission scenarios: sequence assignment inside a cell window, duplicate and
// footprint rejection, and the per-cell ceiling.
func TestAdmitAssignsSequenceWithinCellWindow(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	first := admitTicket(t, w, "plot-a", "wall-01", 40, 200)
	if first.CellID != "plot-a" || first.TicketID != "wall-01" || first.Seq != 1 || first.Footprint != 40 || first.Generation != 1 || first.Settled {
		t.Fatalf("Admit = %+v, want a live first ticket at generation one", first)
	}
	if first.Hold != 200 {
		t.Fatalf("Admit = %+v, want the requested hold", first)
	}
	second := admitTicket(t, w, "plot-a", "wall-02", 60, 200)
	if second.Seq != 2 {
		t.Fatalf("second Admit = %+v, want sequence two", second)
	}
	cell, ok := w.CellInfo("plot-a")
	if !ok || cell.Tickets != 2 || cell.Seq != 2 || cell.Settled != 0 || cell.Footprint != 0 || cell.Generation != 1 {
		t.Fatalf("CellInfo = %+v/%v, want two live tickets and no settlement", cell, ok)
	}
	if capacity, err := w.SetCellCapacity("plot-a", 3); err != nil {
		t.Fatalf("SetCellCapacity: %v", err)
	} else if capacity.Capacity != 3 || capacity.Tickets != 2 {
		t.Fatalf("SetCellCapacity = %+v, want the ceiling replaced", capacity)
	}
	if budget := w.Budget(); budget.Limit != 2000 || budget.Used != 0 || budget.Remaining != 2000 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want the untouched footprint budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Cells != 1 || stats.Tickets != 2 {
		t.Fatalf("Stats = %+v, want two admitted tickets", stats)
	}
}

func TestAdmitRejectsDuplicateTicketAndBadFootprint(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "plot-a", "wall-01", 40, 200)
	if _, err := w.Admit("plot-a", "wall-01", 20, 200); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate ticket = %v, want ErrTicketExists", err)
	}
	if _, err := w.Admit("plot-a", "wall-02", 0, 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero footprint = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("", "wall-02", 10, 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty cell identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("plot-a", "wall-02", 10, 0); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("hold at frame zero = %v, want ErrHoldRange", err)
	}
	if _, err := w.Admit("plot-a", "wall-02", 10, 601); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("hold past the policy window = %v, want ErrHoldRange", err)
	}
	if cell, ok := w.CellInfo("plot-a"); !ok || cell.Tickets != 1 || cell.Seq != 1 {
		t.Fatalf("CellInfo after rejected tickets = %+v/%v, want the untouched cell", cell, ok)
	}
	if stats := w.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitRejectsOverCellCapacity(t *testing.T) {
	policy := placePolicy()
	policy.MaxCells = 2
	policy.MaxTickets = 3
	policy.MaxPerCell = 2
	w := impl.NewBuildPlaceWindow(policy)
	admitTicket(t, w, "plot-a", "wall-01", 10, 200)
	admitTicket(t, w, "plot-a", "wall-02", 10, 200)
	if _, err := w.Admit("plot-a", "wall-03", 10, 200); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("ticket over the per-cell ceiling = %v, want ErrTicketCap", err)
	}
	admitTicket(t, w, "plot-b", "wall-01", 10, 200)
	if _, err := w.Admit("plot-c", "wall-01", 10, 200); !errors.Is(err, impl.ErrCellCap) {
		t.Fatalf("third cell window = %v, want ErrCellCap", err)
	}
	if _, ok := w.TicketInfo("plot-a", "wall-03"); ok {
		t.Fatal("TicketInfo reports a rejected ticket")
	}
	if _, err := w.CloseCell("plot-b", 220); err != nil {
		t.Fatalf("CloseCell: %v", err)
	}
	if _, err := w.Admit("plot-b", "wall-02", 10, 200); !errors.Is(err, impl.ErrCellClosed) {
		t.Fatalf("ticket into a closed cell = %v, want ErrCellClosed", err)
	}
	if stats := w.Stats(); stats.Rejected != 3 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want three rejections and three admissions", stats)
	}
}

func TestAdmitBatchAllOrNothing(t *testing.T) {
	policy := placePolicy()
	policy.MaxPerCell = 4
	w := impl.NewBuildPlaceWindow(policy)
	batch, err := w.AdmitBatch("plot-a", 3, 25, 200)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 || batch[0].Seq != 1 || batch[2].Seq != 3 {
		t.Fatalf("AdmitBatch = %+v, want three sequentially numbered tickets", batch)
	}
	if cell, ok := w.CellInfo("plot-a"); !ok || cell.Tickets != 3 {
		t.Fatalf("CellInfo = %+v/%v, want three tickets from the batch", cell, ok)
	}
	if budget := w.Budget(); budget.Tickets != 3 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want three reserved tickets with nothing settled", budget)
	}
	if _, err := w.AdmitBatch("plot-a", 2, 25, 200); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-cell ceiling = %v, want ErrTicketCap", err)
	}
	if cell, ok := w.CellInfo("plot-a"); !ok || cell.Tickets != 3 || cell.Seq != 3 {
		t.Fatalf("CellInfo after the rejected batch = %+v/%v, want no partial reservation", cell, ok)
	}
	if _, err := w.AdmitBatch("", 2, 25, 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch on an empty cell id = %v, want ErrInvalidArgument", err)
	}
}

// Settlement scenarios: forward-only sequences, shared budget across cells,
// and unknown-cell rejection.
func TestSettleChargesFootprintUpToSequence(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "plot-a", "wall-01", 40, 200)
	admitTicket(t, w, "plot-a", "wall-02", 60, 200)
	admitTicket(t, w, "plot-a", "wall-03", 25, 200)
	view, err := w.Settle("plot-a", 2)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.Settled != 2 || view.Footprint != 100 || view.Seq != 2 || view.Remaining != 1900 {
		t.Fatalf("Settle = %+v, want two tickets and one hundred footprint", view)
	}
	if view.Compared <= 0 || view.Compared > 192 {
		t.Fatalf("Settle compared %d records, want 1..192", view.Compared)
	}
	cell, ok := w.CellInfo("plot-a")
	if !ok || cell.Settled != 2 || cell.Footprint != 100 || cell.Seq != 2 || cell.Tickets != 3 {
		t.Fatalf("CellInfo = %+v/%v, want two settled tickets", cell, ok)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 1900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if occupancy := w.Occupancy(); occupancy != 100 {
		t.Fatalf("Occupancy() = %d, want 100", occupancy)
	}
	if _, err := w.Settle("ghost", 1); !errors.Is(err, impl.ErrCellMissing) {
		t.Fatalf("settlement on an unknown cell = %v, want ErrCellMissing", err)
	}
	second, err := w.Settle("plot-a", 3)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Settled != 1 || second.Footprint != 25 || second.Remaining != 1875 {
		t.Fatalf("second Settle = %+v, want the last ticket", second)
	}
	if stats := w.Stats(); stats.Settled != 3 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want three settled tickets and comparisons", stats)
	}
}

func TestSettleRejectsStaleSequenceAndReplay(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "plot-a", "wall-01", 40, 200)
	admitTicket(t, w, "plot-a", "wall-02", 60, 200)
	admitTicket(t, w, "plot-a", "wall-03", 25, 200)
	if _, err := w.Settle("plot-a", 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.Settle("plot-a", 2); !errors.Is(err, impl.ErrStaleSeq) {
		t.Fatalf("replayed sequence = %v, want ErrStaleSeq", err)
	}
	if _, err := w.Settle("plot-a", 1); !errors.Is(err, impl.ErrStaleSeq) {
		t.Fatalf("sequence before the window = %v, want ErrStaleSeq", err)
	}
	if _, err := w.Settle("plot-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero sequence = %v, want ErrInvalidArgument", err)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 1900 {
		t.Fatalf("Budget = %+v, want one hundred used after rejected repeats", budget)
	}
	if cell, ok := w.CellInfo("plot-a"); !ok || cell.Footprint != 100 || cell.Seq != 2 {
		t.Fatalf("CellInfo after rejected repeats = %+v/%v, want the first settlement", cell, ok)
	}
}

func TestSettleAllSharesBudgetAcrossCells(t *testing.T) {
	policy := placePolicy()
	policy.FootprintBudget = 150
	w := impl.NewBuildPlaceWindow(policy)
	admitTicket(t, w, "plot-a", "wall-01", 100, 200)
	admitTicket(t, w, "plot-b", "tower-01", 100, 200)
	view, err := w.SettleAll(210)
	if err != nil {
		t.Fatalf("SettleAll: %v", err)
	}
	if view.Settled != 1 || view.Footprint != 100 || view.Remaining != 50 {
		t.Fatalf("SettleAll = %+v, want only the first cell charged", view)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 50 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if occupancy := w.Occupancy(); occupancy != 100 {
		t.Fatalf("Occupancy() = %d, want the first cell footprint only", occupancy)
	}
	if cell, ok := w.CellInfo("plot-b"); !ok || cell.Settled != 0 || cell.Footprint != 0 {
		t.Fatalf("CellInfo(plot-b) = %+v/%v, want no settlement after the budget rejection", cell, ok)
	}
	if ticket, ok := w.TicketInfo("plot-b", "tower-01"); !ok || ticket.Settled {
		t.Fatalf("TicketInfo(plot-b) = %+v/%v, want the ticket still live", ticket, ok)
	}
}

// Expiry and rotation scenarios.
func TestExpireReleasesTicketsAtHold(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "short", "wall-01", 35, 40)
	admitTicket(t, w, "long", "wall-01", 55, 90)
	view := w.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Cells != 1 || view.Released != 35 {
		t.Fatalf("Expire = %+v, want one ticket and thirty-five footprint released", view)
	}
	if _, ok := w.TicketInfo("short", "wall-01"); ok {
		t.Fatal("TicketInfo still reports the expired ticket")
	}
	if _, ok := w.TicketInfo("long", "wall-01"); !ok {
		t.Fatal("TicketInfo lost a ticket inside its hold")
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released footprint back", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestExpireLeavesFrozenWindow(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "short", "wall-01", 35, 40)
	frozen, err := w.FreezeState("build-cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "build-cutscene" {
		t.Fatalf("FreezeState = %+v, want a frozen window", frozen)
	}
	if view := w.Expire(60); view.Tickets != 0 || view.Released != 0 {
		t.Fatalf("Expire on a frozen window = %+v, want nothing released", view)
	}
	if _, ok := w.TicketInfo("short", "wall-01"); !ok {
		t.Fatal("Expire removed a ticket from a frozen window")
	}
	if _, err := w.ThawState("resume"); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view := w.Expire(60); view.Tickets != 1 || view.Released != 35 {
		t.Fatalf("Expire after thaw = %+v, want the expired ticket released", view)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one expiry", stats)
	}
}

func TestRotateAdvancesGenerationAndDropsCells(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "plot-a", "wall-01", 45, 200)
	view := w.Rotate(220)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 2000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle("plot-a", 1); !errors.Is(err, impl.ErrCellMissing) {
		t.Fatalf("settlement of an old cell window = %v, want ErrCellMissing", err)
	}
	if _, ok := w.TicketInfo("plot-a", "wall-01"); ok {
		t.Fatal("TicketInfo still reports a ticket of the old generation")
	}
	fresh := admitTicket(t, w, "plot-a", "wall-02", 55, 190)
	if fresh.Generation != 2 || fresh.Seq != 1 {
		t.Fatalf("Admit after rotation = %+v, want a fresh sequence at generation two", fresh)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 2000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
}

// Maintenance scenarios: hold extension and ticket release.
func TestExtendHoldMovesDeadline(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "plot-a", "wall-01", 30, 60)
	extended, err := w.ExtendHold("plot-a", "wall-01", 200)
	if err != nil {
		t.Fatalf("ExtendHold: %v", err)
	}
	if extended.Hold != 200 || extended.TicketID != "wall-01" {
		t.Fatalf("ExtendHold = %+v, want the hold moved to 200", extended)
	}
	if _, err := w.ExtendHold("plot-a", "wall-01", 601); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("extension past the policy window = %v, want ErrHoldRange", err)
	}
	if _, err := w.ExtendHold("plot-a", "ghost", 200); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("extension of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle("plot-a", 1); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.ExtendHold("plot-a", "wall-01", 200); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("extension of a settled ticket = %v, want ErrTicketSettled", err)
	}
}

func TestReleaseTicketReturnsFootprint(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "plot-a", "wall-01", 40, 200)
	admitTicket(t, w, "plot-a", "wall-02", 20, 200)
	if _, err := w.Settle("plot-a", 1); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.ReleaseTicket("plot-a", "wall-01"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("release of a settled ticket = %v, want ErrTicketSettled", err)
	}
	released, err := w.ReleaseTicket("plot-a", "wall-02")
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != "wall-02" || released.Footprint != 20 {
		t.Fatalf("ReleaseTicket = %+v, want the unsettled ticket", released)
	}
	if _, ok := w.TicketInfo("plot-a", "wall-02"); ok {
		t.Fatal("TicketInfo still reports the released ticket")
	}
	if budget := w.Budget(); budget.Tickets != 1 || budget.Used != 40 {
		t.Fatalf("Budget = %+v, want one live ticket and forty used", budget)
	}
	if _, err := w.ReleaseTicket("plot-a", "wall-02"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("repeated release = %v, want ErrTicketMissing", err)
	}
}

// Recovery scenarios: freeze keeps the grid, and a snapshot resumes on another
// instance.
func TestFreezeThawResumesSettlement(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "plot-a", "wall-01", 40, 200)
	frozen, err := w.FreezeState("build-cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "build-cutscene" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window with one ticket", frozen)
	}
	if !w.Frozen() {
		t.Fatal("Frozen() reports a running window after FreezeState")
	}
	if _, err := w.Admit("plot-a", "wall-02", 10, 200); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle("plot-a", 1); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	if _, err := w.Settle("plot-a", 1); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Settled != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one settlement", stats)
	}
}

func TestSnapshotRestoreKeepsCellsAndBudget(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	admitTicket(t, w, "plot-a", "wall-01", 40, 200)
	admitTicket(t, w, "plot-a", "wall-02", 60, 200)
	admitTicket(t, w, "plot-a", "wall-03", 25, 200)
	if _, err := w.Settle("plot-a", 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewBuildPlaceWindow(impl.PlacementPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1900 || budget.Tickets != 3 {
		t.Fatalf("Budget after restore = %+v, want one hundred used over three tickets", budget)
	}
	cell, ok := target.CellInfo("plot-a")
	if !ok || cell.Settled != 2 || cell.Footprint != 100 || cell.Seq != 2 {
		t.Fatalf("CellInfo after restore = %+v/%v, want the settled cell", cell, ok)
	}
	if ticket, ok := target.TicketInfo("plot-a", "wall-03"); !ok || ticket.Settled || ticket.Seq != 3 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the live third ticket", ticket, ok)
	}
	if _, err := target.Settle("plot-a", 3); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 125 || budget.Remaining != 1875 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred twenty-five used", budget)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-build-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 125 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous state", i, budget)
		}
		if cell, ok := target.CellInfo("plot-a"); !ok || cell.Footprint != 125 {
			t.Fatalf("CellInfo after rejected payload %d = %+v/%v, want the previous cell", i, cell, ok)
		}
	}
}

// Concurrency scenarios use different cells and different tickets; the same
// cell is exercised only by sequential settlement tests.
func TestConcurrentDistinctCellsAdmitIndependently(t *testing.T) {
	w := impl.NewBuildPlaceWindow(placePolicy())
	const cells = 8
	var wg sync.WaitGroup
	errs := make([]error, cells)
	for i := 0; i < cells; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("plot-%02d", n), "wall-01", 10, 200)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("cell %d: Admit: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Tickets != cells {
		t.Fatalf("Budget = %+v, want one ticket per cell", budget)
	}
	if stats := w.Stats(); stats.Admitted != int64(cells) || stats.Cells != cells {
		t.Fatalf("Stats = %+v, want eight admissions over eight cells", stats)
	}
}

func TestConcurrentDistinctTicketsAdmitOnce(t *testing.T) {
	policy := placePolicy()
	policy.MaxPerCell = 8
	w := impl.NewBuildPlaceWindow(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit("plot-a", fmt.Sprintf("wall-%02d", n), 5, 200)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	cell, ok := w.CellInfo("plot-a")
	if !ok || cell.Tickets != writers || cell.Seq != writers {
		t.Fatalf("CellInfo = %+v/%v, want %d tickets with distinct sequences", cell, ok, writers)
	}
	seen := make(map[int]bool, writers)
	for i := 0; i < writers; i++ {
		ticket, ok := w.TicketInfo("plot-a", fmt.Sprintf("wall-%02d", i))
		if !ok {
			t.Fatalf("TicketInfo(wall-%02d) missing", i)
		}
		if seen[ticket.Seq] {
			t.Fatalf("sequence %d assigned twice", ticket.Seq)
		}
		seen[ticket.Seq] = true
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWidePlacementGridMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 192
	const cells = 64
	for _, total := range []int{30000, 60000} {
		perCell := total / cells
		policy := impl.PlacementPolicy{
			MaxCells:        cells,
			MaxTickets:      total,
			MaxPerCell:      perCell,
			FootprintBudget: total * 4,
			MaxSeq:          perCell + 10,
			MaxHold:         1 << 30,
			MaxCompares:     maxCompare,
		}
		w := impl.NewBuildPlaceWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			cellID := fmt.Sprintf("plot-%02d", i%cells)
			ticketID := fmt.Sprintf("ticket-%06d", i)
			if _, err := w.Admit(cellID, ticketID, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q,%q): %v", total, cellID, ticketID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 48 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			cellID := fmt.Sprintf("plot-%02d", i%cells)
			upto := (i/cells + 1) * perCell / 32
			start := time.Now()
			view, err := w.Settle(cellID, upto)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q,%d): %v", total, cellID, upto, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 350*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 350us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
