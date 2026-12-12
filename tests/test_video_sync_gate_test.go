package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"testing"
	"time"

	impl "gsb/batch70-go-game-video-sync-gate"
)

func syncPolicy() impl.SyncPolicy {
	return impl.SyncPolicy{
		MaxWindows:   16,
		MaxTickets:   64,
		MaxPerWindow: 4,
		DriftLimit:   5,
		MaxDrift:     12,
		MaxCompares:  20,
	}
}

func admitSync(t *testing.T, g *impl.VideoSyncGate, windowID string, position, drift int) impl.SyncTicket {
	t.Helper()
	ticket, err := g.Admit(windowID, position, drift)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", windowID, position, drift, err)
	}
	return ticket
}

func TestApplyPolicyAdoptsSyncBounds(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	next := impl.SyncPolicy{
		MaxWindows:   24,
		MaxTickets:   96,
		MaxPerWindow: 6,
		DriftLimit:   8,
		MaxDrift:     20,
		MaxCompares:  32,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	for i, bad := range []impl.SyncPolicy{
		{MaxWindows: 0, MaxTickets: 96, MaxPerWindow: 6, DriftLimit: 8, MaxDrift: 20, MaxCompares: 32},
		{MaxWindows: 24, MaxTickets: 96, MaxPerWindow: 6, DriftLimit: 0, MaxDrift: 20, MaxCompares: 32},
		{MaxWindows: 24, MaxTickets: 96, MaxPerWindow: 6, DriftLimit: 8, MaxDrift: 0, MaxCompares: 32},
		{MaxWindows: 24, MaxTickets: 96, MaxPerWindow: 6, DriftLimit: 8, MaxDrift: 20, MaxCompares: 0},
	} {
		if err := g.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("ApplyPolicy case %d = %v, want ErrInvalidPolicy", i, err)
		}
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy after rejected replacements = %+v, want %+v", got, next)
	}
}

func TestAdmitAcceptsCorrectionInsideWindow(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	ticket := admitSync(t, g, "sync-a", 100, -3)
	if ticket.TicketID == "" || ticket.WindowID != "sync-a" || ticket.Position != 100 {
		t.Fatalf("Admit = %+v, want a correction ticket for sync-a at position one hundred", ticket)
	}
	if ticket.Drift != -3 || ticket.Applied != 0 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want two frames of drift still to apply", ticket)
	}
	view, ok := g.WindowInfo("sync-a")
	if !ok || view.Position != 100 || view.Tickets != 1 || view.Generation != 1 {
		t.Fatalf("WindowInfo = %+v/%v, want one open sync window", view, ok)
	}
	if view.Offset != 0 || view.Frames != 0 || view.Rearranged || view.Frozen {
		t.Fatalf("WindowInfo = %+v, want an untouched frame order", view)
	}
	if g.WindowCount() != 1 || g.TicketCount() != 1 {
		t.Fatalf("WindowCount/TicketCount = %d/%d, want 1/1", g.WindowCount(), g.TicketCount())
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Windows != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted correction", stats)
	}
}

func TestAdmitRejectsSecondTicketForWindow(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	first := admitSync(t, g, "sync-b", 200, 2)
	if _, err := g.Admit("sync-b", 200, 3); !errors.Is(err, impl.ErrTicketHeld) {
		t.Fatalf("second ticket for the same window = %v, want ErrTicketHeld", err)
	}
	if _, err := g.Admit("sync-b", 201, 3); !errors.Is(err, impl.ErrPositionConflict) {
		t.Fatalf("window keyed at another position = %v, want ErrPositionConflict", err)
	}
	if _, err := g.Admit("", 200, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty window identifier = %v, want ErrInvalidArgument", err)
	}
	if stored, ok := g.TicketInfo(first.TicketID); !ok || stored.Applied != 0 {
		t.Fatalf("TicketInfo = %+v/%v, want the original ticket untouched", stored, ok)
	}
	if stats := g.Stats(); stats.Rejected != 3 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want three rejections and one admission", stats)
	}
}

func TestAdmitRejectsDriftOutsideLimit(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	for i, drift := range []int{0, 6, -6} {
		if _, err := g.Admit("sync-c", 300, drift); !errors.Is(err, impl.ErrDriftRange) {
			t.Fatalf("case %d: drift %d = %v, want ErrDriftRange", i, drift, err)
		}
	}
	if _, err := g.Admit("sync-c", -1, 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative playback position = %v, want ErrInvalidArgument", err)
	}
	if view, ok := g.WindowInfo("sync-c"); ok && view.Tickets != 0 {
		t.Fatalf("WindowInfo after rejected admissions = %+v/%v, want no live ticket", view, ok)
	}
	if stats := g.Stats(); stats.Rejected != 4 || stats.Admitted != 0 {
		t.Fatalf("Stats = %+v, want four rejections", stats)
	}
}

func TestSettleAccumulatesWindowOffset(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	ticket := admitSync(t, g, "sync-d", 100, -4)
	first, err := g.Settle(ticket.TicketID, 3)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Ticket.Applied != 3 || first.Remaining != 1 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want three of four frames applied", first)
	}
	if first.Compared <= 0 || first.Compared > 20 {
		t.Fatalf("Settle compared %d tickets, want 1..20", first.Compared)
	}
	if first.Offset != -3 {
		t.Fatalf("Settle offset = %d, want minus three", first.Offset)
	}
	second, err := g.Settle(ticket.TicketID, 1)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Offset != -4 {
		t.Fatalf("second Settle = %+v, want the drift fully applied", second)
	}
	view, ok := g.WindowInfo("sync-d")
	if !ok || view.Offset != -4 || view.Frames != 0 || view.Tickets != 1 {
		t.Fatalf("WindowInfo = %+v/%v, want an offset of minus four frames", view, ok)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	ticket := admitSync(t, g, "sync-e", 150, 4)
	if _, err := g.Settle(ticket.TicketID, 5); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket drift = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost#1", 1); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(ticket.TicketID, 4); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if view, ok := g.WindowInfo("sync-e"); !ok || view.Offset != 4 {
		t.Fatalf("WindowInfo = %+v/%v, want four frames of offset after rejected retries", view, ok)
	}
}

func TestSettleRefusesOffsetOverCeiling(t *testing.T) {
	policy := syncPolicy()
	policy.MaxDrift = 6
	g := impl.NewVideoSyncGate(policy)
	first := admitSync(t, g, "sync-f", 400, 5)
	if _, err := g.Settle(first.TicketID, 5); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	second := admitSync(t, g, "sync-f", 400, 5)
	if _, err := g.Settle(second.TicketID, 5); !errors.Is(err, impl.ErrDriftOverflow) {
		t.Fatalf("settlement past the drift ceiling = %v, want ErrDriftOverflow", err)
	}
	view, ok := g.WindowInfo("sync-f")
	if !ok || view.Offset != 5 || view.Tickets != 1 {
		t.Fatalf("WindowInfo = %+v/%v, want the offset held at five frames", view, ok)
	}
	report, err := g.Rearrange("sync-f")
	if err != nil {
		t.Fatalf("Rearrange: %v", err)
	}
	if report.Frames != 5 || report.Dropped != 1 || report.Generation != 1 {
		t.Fatalf("Rearrange = %+v, want five frames folded in and one ticket dropped", report)
	}
	if view, ok := g.WindowInfo("sync-f"); !ok || view.Offset != 0 || view.Frames != 5 || view.Tickets != 0 || !view.Rearranged {
		t.Fatalf("WindowInfo after rearrange = %+v/%v, want a resequenced window", view, ok)
	}
	if _, ok := g.TicketInfo(second.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports a ticket of the old frame order", second.TicketID)
	}
	if _, err := g.Rearrange("sync-f"); !errors.Is(err, impl.ErrNoDrift) {
		t.Fatalf("second rearrange = %v, want ErrNoDrift", err)
	}
}

func TestRearrangeResequencesFrames(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	if _, err := g.Rearrange("sync-g"); !errors.Is(err, impl.ErrWindowMissing) {
		t.Fatalf("rearrange of an unknown window = %v, want ErrWindowMissing", err)
	}
	ticket := admitSync(t, g, "sync-g", 500, 3)
	if _, err := g.Settle(ticket.TicketID, 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	report, err := g.Rearrange("sync-g")
	if err != nil {
		t.Fatalf("Rearrange: %v", err)
	}
	if report.WindowID != "sync-g" || report.Position != 500 || report.Frames != 2 || report.Dropped != 1 {
		t.Fatalf("Rearrange = %+v, want two frames folded in for sync-g", report)
	}
	if stats := g.Stats(); stats.Rearranged != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats = %+v, want one rearrangement and one rejection", stats)
	}
}

func TestExpireDropsStaleCorrections(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	stale := admitSync(t, g, "sync-h", 100, 4)
	if _, err := g.Settle(stale.TicketID, 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	admitSync(t, g, "sync-i", 400, 3)
	report := g.Expire(300)
	if report.Position != 300 || report.Windows != 1 || report.Tickets != 1 || report.Released != 2 {
		t.Fatalf("Expire = %+v, want one stale window returning two frames", report)
	}
	if _, ok := g.TicketInfo(stale.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", stale.TicketID)
	}
	if windows := g.ListWindows(); len(windows) != 1 || windows[0].WindowID != "sync-i" {
		t.Fatalf("ListWindows = %+v, want only the sync-i window", windows)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired window", stats)
	}
}

func TestRotateDropsOldGenerationTickets(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	ticket := admitSync(t, g, "sync-j", 100, 5)
	if _, err := g.Settle(ticket.TicketID, 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	report := g.Rotate(200)
	if report.Generation != 2 || report.Windows != 1 || report.Tickets != 1 || report.Released != 3 {
		t.Fatalf("Rotate = %+v, want generation two and three frames released", report)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if g.WindowCount() != 0 || g.TicketCount() != 0 {
		t.Fatalf("WindowCount/TicketCount = %d/%d, want 0/0", g.WindowCount(), g.TicketCount())
	}
	fresh := admitSync(t, g, "sync-j", 210, 2)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsCorrection(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	ticket := admitSync(t, g, "sync-k", 100, 5)
	frozen, err := g.FreezeState("scrub")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "scrub" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if frozen.Windows != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want one window and one ticket preserved", frozen)
	}
	if _, err := g.Admit("sync-l", 200, 2); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(ticket.TicketID, 2); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Rearrange("sync-k"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rearrange on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running gate at generation one", thawed)
	}
	if _, err := g.Settle(ticket.TicketID, 2); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if view, ok := g.WindowInfo("sync-k"); !ok || view.Offset != 2 {
		t.Fatalf("WindowInfo = %+v/%v, want two frames of offset after thaw", view, ok)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

func TestSnapshotRestoreKeepsSyncOffset(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	first := admitSync(t, g, "sync-m", 100, 4)
	if _, err := g.Settle(first.TicketID, 3); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	second := admitSync(t, g, "sync-n", 400, -2)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewVideoSyncGate(impl.SyncPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	view, ok := target.WindowInfo("sync-m")
	if !ok || view.Offset != 3 || view.Tickets != 1 {
		t.Fatalf("WindowInfo(sync-m) after restore = %+v/%v, want three frames of offset", view, ok)
	}
	stored, ok := target.TicketInfo(second.TicketID)
	if !ok || stored.Applied != 0 || stored.Drift != -2 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the untouched sync-n ticket", stored, ok)
	}
	if _, err := target.Settle(second.TicketID, 2); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if view, ok := target.WindowInfo("sync-n"); !ok || view.Offset != -2 {
		t.Fatalf("WindowInfo after restoring settlement = %+v/%v, want minus two frames", view, ok)
	}
}

func TestSnapshotRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	ticket := admitSync(t, g, "sync-o", 100, 3)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewVideoSyncGate(syncPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-sync-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if view, ok := target.WindowInfo("sync-o"); !ok || view.Tickets != 1 {
			t.Fatalf("WindowInfo after rejected payload %d = %+v/%v, want the live window", i, view, ok)
		}
		if stored, ok := target.TicketInfo(ticket.TicketID); !ok || stored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, stored, ok)
		}
	}
}

func TestWindowQueriesReportFrameOrder(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	admitSync(t, g, "sync-z", 400, 2)
	admitSync(t, g, "sync-a", 100, -1)
	windows := g.ListWindows()
	if len(windows) != 2 || windows[0].WindowID != "sync-a" || windows[1].WindowID != "sync-z" {
		t.Fatalf("ListWindows = %+v, want sync-a before sync-z by playback position", windows)
	}
	pending, err := g.Pending("sync-z")
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 1 || pending[0].Position != 400 || pending[0].Drift != 2 {
		t.Fatalf("Pending = %+v, want the sync-z correction", pending)
	}
	if g.TicketCount() != 2 || g.WindowCount() != 2 {
		t.Fatalf("TicketCount/WindowCount = %d/%d, want 2/2", g.TicketCount(), g.WindowCount())
	}
	if _, ok := g.WindowInfo("sync-x"); ok {
		t.Fatal("WindowInfo(sync-x) reports an unknown window")
	}
}

func TestConcurrentDistinctWindowsAdmitIndependently(t *testing.T) {
	g := impl.NewVideoSyncGate(syncPolicy())
	const writers = 8
	errs := make([]error, writers)
	done := make(chan struct{})
	for i := 0; i < writers; i++ {
		go func(n int) {
			defer func() { done <- struct{}{} }()
			_, errs[n] = g.Admit(fmt.Sprintf("sync-%02d", n), 50*n, 1)
		}(i)
	}
	for i := 0; i < writers; i++ {
		<-done
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if windows := g.ListWindows(); len(windows) != writers {
		t.Fatalf("ListWindows = %+v, want %d windows", windows, writers)
	}
	if g.TicketCount() != writers || g.WindowCount() != writers {
		t.Fatalf("TicketCount/WindowCount = %d/%d, want %d/%d", g.TicketCount(), g.WindowCount(), writers, writers)
	}
	if stats := g.Stats(); stats.Admitted != int64(writers) || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want %d admissions and no rejections", stats, writers)
	}
}

func TestWideSyncGateMeetsCompareBudget(t *testing.T) {
	const (
		maxCompare = 20
		probes     = 2000
	)
	for _, total := range []int{60000, 120000} {
		policy := impl.SyncPolicy{
			MaxWindows:   total,
			MaxTickets:   total,
			MaxPerWindow: 2,
			DriftLimit:   8,
			MaxDrift:     1 << 20,
			MaxCompares:  maxCompare,
		}
		g := impl.NewVideoSyncGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			windowID := fmt.Sprintf("sync-%07d", i)
			if _, err := g.Admit(windowID, 2*i, 1); err != nil {
				t.Fatalf("%d corrections: Admit(%q): %v", total, windowID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
			t.Fatalf("%d corrections use %d bytes, want at most 56 MiB", total, used)
		}

		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("sync-%07d#1", i%total)
			start := time.Now()
			view, err := g.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d corrections: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d corrections: Settle compared %d tickets, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 220*time.Microsecond {
			t.Fatalf("%d corrections p99 settle = %v, want at most 220us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d corrections: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
