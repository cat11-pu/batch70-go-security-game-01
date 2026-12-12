package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-write-back-window"
)

func writeBackPolicy() impl.WriteBackPolicy {
	return impl.WriteBackPolicy{
		MaxVolumes:     8,
		MaxPages:       64,
		MaxWindowBytes: 4096,
		LowWatermark:   100,
		HighWatermark:  1000,
		FlushBudget:    8192,
		MaxCompares:    32,
	}
}

func admitPage(t *testing.T, w *impl.WriteBackWindow, volumeID, pageKey string, bytes, deadline int) impl.PageTicket {
	t.Helper()
	ticket, err := w.Admit(volumeID, pageKey, bytes, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", volumeID, pageKey, bytes, deadline, err)
	}
	return ticket
}

// Policy scenarios: the table adopts new bounds, rejects malformed watermarks
// and starts empty at generation one.
func TestApplyPolicyAdoptsWriteBackBounds(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	want := impl.WriteBackPolicy{
		MaxVolumes:     12,
		MaxPages:       96,
		MaxWindowBytes: 8192,
		LowWatermark:   256,
		HighWatermark:  2048,
		FlushBudget:    16384,
		MaxCompares:    48,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy = %+v, want %+v", got, want)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
	if got := w.WindowCount(); got != 0 {
		t.Fatalf("WindowCount = %d, want 0", got)
	}
	if list := w.ListWindows(); len(list) != 0 {
		t.Fatalf("ListWindows = %+v, want none", list)
	}
}

func TestApplyPolicyRejectsInvalidWatermarks(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	cases := []impl.WriteBackPolicy{
		{MaxVolumes: 0, MaxPages: 64, MaxWindowBytes: 4096, LowWatermark: 100, HighWatermark: 1000, FlushBudget: 8192, MaxCompares: 32},
		{MaxVolumes: 8, MaxPages: 0, MaxWindowBytes: 4096, LowWatermark: 100, HighWatermark: 1000, FlushBudget: 8192, MaxCompares: 32},
		{MaxVolumes: 8, MaxPages: 64, MaxWindowBytes: 0, LowWatermark: 100, HighWatermark: 1000, FlushBudget: 8192, MaxCompares: 32},
		{MaxVolumes: 8, MaxPages: 64, MaxWindowBytes: 4096, LowWatermark: 0, HighWatermark: 1000, FlushBudget: 8192, MaxCompares: 32},
		{MaxVolumes: 8, MaxPages: 64, MaxWindowBytes: 4096, LowWatermark: 1000, HighWatermark: 1000, FlushBudget: 8192, MaxCompares: 32},
		{MaxVolumes: 8, MaxPages: 64, MaxWindowBytes: 1024, LowWatermark: 100, HighWatermark: 2048, FlushBudget: 8192, MaxCompares: 32},
		{MaxVolumes: 8, MaxPages: 64, MaxWindowBytes: 4096, LowWatermark: 100, HighWatermark: 1000, FlushBudget: 0, MaxCompares: 32},
		{MaxVolumes: 8, MaxPages: 64, MaxWindowBytes: 4096, LowWatermark: 100, HighWatermark: 1000, FlushBudget: 8192, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != writeBackPolicy() {
		t.Fatalf("Policy = %+v, want the original watermarks after every rejection", got)
	}
}

// Admission scenarios: a dirty page opens the window of its volume, repeated
// writes coalesce, and capacity ceilings never leave a half-open window.
func TestAdmitOpensDirtyPageWindow(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	ticket := admitPage(t, w, "vol-01", "page-7", 256, 600)
	want := impl.PageTicket{
		TicketID:   "vol-01/page-7#1",
		VolumeID:   "vol-01",
		PageKey:    "page-7",
		Bytes:      256,
		Deadline:   600,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	view, ok := w.WindowInfo("vol-01")
	if !ok || view.VolumeID != "vol-01" || view.Level != 25 || view.DirtyBytes != 256 || view.Pending != 1 || view.Flushed != 0 || !view.Active || view.Generation != 1 {
		t.Fatalf("WindowInfo = %+v/%v, want one dirty page at level 25", view, ok)
	}
	budget := w.FlushBudget()
	if budget.Limit != 8192 || budget.Used != 0 || budget.Reserved != 256 || budget.Remaining != 7936 || budget.Pages != 1 {
		t.Fatalf("FlushBudget = %+v, want 256 bytes reserved", budget)
	}
	if level, ok := w.Watermark("vol-01"); !ok || level != 25 {
		t.Fatalf("Watermark = %d/%v, want 25", level, ok)
	}
	if got := w.WindowCount(); got != 1 {
		t.Fatalf("WindowCount = %d, want 1", got)
	}
	if ids := w.VolumeIDs(); len(ids) != 1 || ids[0] != "vol-01" {
		t.Fatalf("VolumeIDs = %+v, want the single volume", ids)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Volumes != 1 || stats.Pages != 1 {
		t.Fatalf("Stats = %+v, want one admitted page", stats)
	}
}

func TestAdmitRejectsBadRangesAndVolumeCap(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	if _, err := w.Admit("", "page-1", 100, 300); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty volume identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("vol-01", "", 100, 300); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty page identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("vol-01", "page-1", 0, 300); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero byte page = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("vol-01", "page-1", 100, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.Admit("vol-01", "page-1", 100, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if view, ok := w.WindowInfo("vol-01"); ok || view.Pending != 0 {
		t.Fatalf("WindowInfo after rejected admissions = %+v/%v, want no window", view, ok)
	}

	capped := writeBackPolicy()
	capped.MaxVolumes = 1
	volumes := impl.NewWriteBackWindow(capped)
	admitPage(t, volumes, "vol-01", "page-1", 100, 300)
	if _, err := volumes.Admit("vol-02", "page-1", 100, 300); !errors.Is(err, impl.ErrVolumeCap) {
		t.Fatalf("admission over the volume ceiling = %v, want ErrVolumeCap", err)
	}
	if got := volumes.WindowCount(); got != 1 {
		t.Fatalf("WindowCount = %d, want the single admitted volume", got)
	}

	pages := writeBackPolicy()
	pages.MaxPages = 1
	limited := impl.NewWriteBackWindow(pages)
	admitPage(t, limited, "vol-01", "page-1", 100, 300)
	if _, err := limited.Admit("vol-01", "page-2", 100, 300); !errors.Is(err, impl.ErrPageCap) {
		t.Fatalf("admission over the page ceiling = %v, want ErrPageCap", err)
	}
	if stats := limited.Stats(); stats.Rejected != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one rejection and one admission", stats)
	}
}

func TestAdmitMergesRepeatedPageWrites(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	first := admitPage(t, w, "vol-01", "page-9", 200, 600)
	second := admitPage(t, w, "vol-01", "page-9", 300, 600)
	if second.TicketID != first.TicketID || second.Bytes != 500 || second.Merged != 1 {
		t.Fatalf("merged Admit = %+v, want the first ticket grown to 500 bytes", second)
	}
	view, ok := w.WindowInfo("vol-01")
	if !ok || view.DirtyBytes != 500 || view.Pending != 1 || view.Level != 50 {
		t.Fatalf("WindowInfo = %+v/%v, want one page at level 50", view, ok)
	}
	third := admitPage(t, w, "vol-01", "page-9", 12, 600)
	if third.TicketID != first.TicketID || third.Bytes != 512 || third.Merged != 2 {
		t.Fatalf("third Admit = %+v, want the ticket at 512 bytes with two merges", third)
	}
	if merged, ok := w.Coalesce("vol-01"); !ok || merged != 2 {
		t.Fatalf("Coalesce = %d/%v, want 2", merged, ok)
	}
	if level, ok := w.Watermark("vol-01"); !ok || level != 51 {
		t.Fatalf("Watermark = %d/%v, want 51", level, ok)
	}
	fresh := admitPage(t, w, "vol-01", "page-10", 100, 600)
	if fresh.TicketID != "vol-01/page-10#2" || fresh.Merged != 0 {
		t.Fatalf("Admit of a new page = %+v, want the second ticket of the volume", fresh)
	}
	pending, err := w.PendingPages("vol-01")
	if err != nil || len(pending) != 2 || pending[0].Bytes != 512 || pending[0].Merged != 2 {
		t.Fatalf("PendingPages = %+v/%v, want both live pages in order", pending, err)
	}
	if budget := w.FlushBudget(); budget.Reserved != 612 || budget.Pages != 2 {
		t.Fatalf("FlushBudget = %+v, want 612 bytes reserved", budget)
	}
	if stats := w.Stats(); stats.Admitted != 4 || stats.Merged != 2 {
		t.Fatalf("Stats = %+v, want four admissions and two merges", stats)
	}
}

func TestAdmitRejectsWindowAndBudgetOverflow(t *testing.T) {
	policy := writeBackPolicy()
	policy.MaxWindowBytes = 1000
	policy.HighWatermark = 800
	policy.FlushBudget = 1200
	w := impl.NewWriteBackWindow(policy)
	ticket := admitPage(t, w, "vol-01", "page-1", 600, 600)
	if _, err := w.Admit("vol-01", "page-1", 500, 600); !errors.Is(err, impl.ErrWindowFull) {
		t.Fatalf("merge over the window bytes = %v, want ErrWindowFull", err)
	}
	if _, err := w.Admit("vol-01", "page-2", 500, 600); !errors.Is(err, impl.ErrWindowFull) {
		t.Fatalf("new page over the window bytes = %v, want ErrWindowFull", err)
	}
	stored, ok := w.TicketInfo(ticket.TicketID)
	if !ok || stored.Bytes != 600 || stored.Merged != 0 {
		t.Fatalf("TicketInfo after rejected writes = %+v/%v, want the original page", stored, ok)
	}
	if budget := w.FlushBudget(); budget.Reserved != 600 || budget.Pages != 1 {
		t.Fatalf("FlushBudget after rejected writes = %+v, want the original reservation", budget)
	}

	tight := writeBackPolicy()
	tight.FlushBudget = 500
	limited := impl.NewWriteBackWindow(tight)
	admitPage(t, limited, "vol-01", "page-1", 300, 600)
	if _, err := limited.Admit("vol-01", "page-1", 300, 600); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("merge over the flush budget = %v, want ErrBudgetExhausted", err)
	}
	if _, err := limited.Admit("vol-01", "page-2", 300, 600); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("new page over the flush budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := limited.FlushBudget(); budget.Reserved != 300 || budget.Used != 0 {
		t.Fatalf("FlushBudget after rejected writes = %+v, want 300 bytes reserved", budget)
	}
}

// Settlement scenarios: pages are written back one at a time or with the whole
// window, and every write-back charges the flush budget once.
func TestSettleFlushesPageAndChargesBudget(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	first := admitPage(t, w, "vol-01", "page-1", 300, 600)
	second := admitPage(t, w, "vol-01", "page-2", 200, 600)
	receipt, err := w.Settle(first.TicketID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if !receipt.Ticket.Settled || receipt.Bytes != 300 || receipt.Level != 20 {
		t.Fatalf("Settle = %+v, want 300 bytes written back and level 20 left", receipt)
	}
	if receipt.Compared < 0 || receipt.Compared > 32 {
		t.Fatalf("Settle compared %d records, want 0..32", receipt.Compared)
	}
	view, ok := w.WindowInfo("vol-01")
	if !ok || view.DirtyBytes != 200 || view.Pending != 1 || view.Flushed != 1 {
		t.Fatalf("WindowInfo = %+v/%v, want the second page still dirty", view, ok)
	}
	if budget := w.FlushBudget(); budget.Used != 300 || budget.Reserved != 200 || budget.Remaining != 7692 {
		t.Fatalf("FlushBudget = %+v, want 300 bytes used and 200 reserved", budget)
	}
	last, err := w.Settle(second.TicketID)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if last.Level != 0 || last.Bytes != 200 {
		t.Fatalf("second Settle = %+v, want the window drained", last)
	}
	if after, ok := w.WindowInfo("vol-01"); !ok || after.Active || after.Pending != 0 || after.DirtyBytes != 0 {
		t.Fatalf("WindowInfo = %+v/%v, want the window closed", after, ok)
	}
	if stats := w.Stats(); stats.Settled != 2 || stats.Flushed != 0 {
		t.Fatalf("Stats = %+v, want two settled pages and no window flush", stats)
	}
	if used, limit := w.CompareBudget(); used != 1 || limit != 32 {
		t.Fatalf("CompareBudget = %d/%d, want 1/32", used, limit)
	}
}

func TestSettleRejectsReplayAndUnknownTicket(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	ticket := admitPage(t, w, "vol-01", "page-1", 100, 600)
	if _, err := w.Settle(ticket.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrPageSettled) {
		t.Fatalf("replayed write-back = %v, want ErrPageSettled", err)
	}
	if _, err := w.Settle("vol-01/page-9#1"); !errors.Is(err, impl.ErrPageMissing) {
		t.Fatalf("write-back of an unknown page = %v, want ErrPageMissing", err)
	}
	if stored, ok := w.TicketInfo(ticket.TicketID); !ok || !stored.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the written-back page", stored, ok)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one settlement and two rejections", stats)
	}
	if budget := w.FlushBudget(); budget.Used != 100 || budget.Reserved != 0 {
		t.Fatalf("FlushBudget = %+v, want the page charged once", budget)
	}
}

func TestFlushWindowWritesBackPendingPages(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	admitPage(t, w, "vol-01", "page-1", 300, 600)
	admitPage(t, w, "vol-01", "page-1", 100, 600)
	second := admitPage(t, w, "vol-01", "page-2", 200, 600)
	report, err := w.FlushWindow("vol-01", 500)
	if err != nil {
		t.Fatalf("FlushWindow: %v", err)
	}
	if report.Now != 500 || report.VolumeID != "vol-01" || report.Pages != 2 || report.Bytes != 600 || report.Merged != 1 || report.Level != 0 {
		t.Fatalf("FlushWindow = %+v, want two pages and 600 bytes written back", report)
	}
	view, ok := w.WindowInfo("vol-01")
	if !ok || view.Pending != 0 || view.DirtyBytes != 0 || view.Flushed != 2 || view.Active {
		t.Fatalf("WindowInfo = %+v/%v, want a closed and drained window", view, ok)
	}
	pending, err := w.PendingPages("vol-01")
	if err != nil || len(pending) != 0 {
		t.Fatalf("PendingPages = %+v/%v, want none", pending, err)
	}
	settled, err := w.SettledTickets("vol-01")
	if err != nil || len(settled) != 2 {
		t.Fatalf("SettledTickets = %+v/%v, want both pages", settled, err)
	}
	if stored, ok := w.TicketInfo(second.TicketID); !ok || !stored.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the second page written back", stored, ok)
	}
	budget := w.FlushBudget()
	if budget.Used != 600 || budget.Reserved != 0 || budget.Remaining != 7592 {
		t.Fatalf("FlushBudget = %+v, want 600 bytes used", budget)
	}
	if stats := w.Stats(); stats.Flushed != 1 || stats.Settled != 2 {
		t.Fatalf("Stats = %+v, want one window flush of two pages", stats)
	}
	tickets, err := w.TicketsFor("vol-01")
	if err != nil || len(tickets) != 2 {
		t.Fatalf("TicketsFor = %+v/%v, want both tickets", tickets, err)
	}
}

func TestFlushWindowRejectsEmptyWindow(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	ticket := admitPage(t, w, "vol-01", "page-1", 120, 600)
	report, err := w.FlushWindow("vol-01", 300)
	if err != nil {
		t.Fatalf("FlushWindow: %v", err)
	}
	if report.Pages != 1 || report.Bytes != 120 {
		t.Fatalf("FlushWindow = %+v, want one page written back", report)
	}
	if _, err := w.FlushWindow("vol-01", 320); !errors.Is(err, impl.ErrWindowEmpty) {
		t.Fatalf("flush of an empty window = %v, want ErrWindowEmpty", err)
	}
	if _, err := w.FlushWindow("vol-09", 320); !errors.Is(err, impl.ErrVolumeMissing) {
		t.Fatalf("flush of an unknown volume = %v, want ErrVolumeMissing", err)
	}
	if stored, ok := w.TicketInfo(ticket.TicketID); !ok || !stored.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the flushed page", stored, ok)
	}
	if budget := w.FlushBudget(); budget.Used != 120 || budget.Reserved != 0 {
		t.Fatalf("FlushBudget = %+v, want the page charged once", budget)
	}
}

// Expiry scenarios: stale pages are dropped, volumes that never flushed are
// released, and live pages keep their window open.
func TestExpireDropsStalePages(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	short := admitPage(t, w, "vol-01", "page-1", 300, 100)
	long := admitPage(t, w, "vol-01", "page-2", 200, 300)
	stray := admitPage(t, w, "vol-02", "page-1", 50, 100)
	view, err := w.Expire(120)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 120 || view.Volumes != 2 || view.Pages != 2 || view.Dropped != 2 || view.Released != 1 {
		t.Fatalf("Expire = %+v, want two dropped pages and the stray volume released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired page", short.TicketID)
	}
	if _, ok := w.TicketInfo(stray.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired page", stray.TicketID)
	}
	if _, ok := w.WindowInfo("vol-02"); ok {
		t.Fatal("WindowInfo still reports the volume that never flushed")
	}
	if kept, ok := w.WindowInfo("vol-01"); !ok || kept.DirtyBytes != 200 || kept.Pending != 1 || !kept.Active {
		t.Fatalf("WindowInfo = %+v/%v, want the live page kept", kept, ok)
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a page inside its deadline", long.TicketID)
	}
	if budget := w.FlushBudget(); budget.Reserved != 200 || budget.Pages != 1 {
		t.Fatalf("FlushBudget = %+v, want only the live page reserved", budget)
	}
	second, err := w.Expire(400)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Dropped != 1 || second.Released != 1 {
		t.Fatalf("second Expire = %+v, want the last page and its volume released", second)
	}
	if got := w.WindowCount(); got != 0 {
		t.Fatalf("WindowCount = %d, want no windows left", got)
	}
	if stats := w.Stats(); stats.Expired != 3 {
		t.Fatalf("Stats = %+v, want three expired pages", stats)
	}
}

// Freeze scenarios: admission and write-back stop, pending pages stay put, and
// thaw resumes the same windows.
func TestFreezeThawPausesWriteBack(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	ticket := admitPage(t, w, "vol-01", "page-1", 300, 600)
	frozen, err := w.FreezeState("device-drain")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "device-drain" || frozen.Generation != 1 || frozen.Volumes != 1 || frozen.Pages != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen table with one pending page", frozen)
	}
	if _, err := w.Admit("vol-01", "page-2", 100, 600); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := w.FlushWindow("vol-01", 400); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("flush on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := w.Expire(400); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := w.Rotate(400); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running table", thawed)
	}
	receipt, err := w.Settle(ticket.TicketID)
	if err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if receipt.Bytes != 300 || receipt.Level != 0 {
		t.Fatalf("Settle after thaw = %+v, want the pending page written back", receipt)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Settled != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one settlement", stats)
	}
}

// Rotation scenarios: a new generation clears windows, tickets and budget, and
// admission restarts at the first ticket of the new generation.
func TestRotateClearsGeneration(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	first := admitPage(t, w, "vol-01", "page-1", 300, 600)
	second := admitPage(t, w, "vol-02", "page-1", 200, 600)
	if _, err := w.Settle(first.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := w.Rotate(400)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Now != 400 || view.Generation != 2 || view.Volumes != 2 || view.Pages != 2 || view.Budget != 8192 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed volumes", view)
	}
	if got := w.Generation(); got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
	if got := w.WindowCount(); got != 0 {
		t.Fatalf("WindowCount = %d, want 0 after rotation", got)
	}
	if ids := w.VolumeIDs(); len(ids) != 0 {
		t.Fatalf("VolumeIDs = %+v, want none after rotation", ids)
	}
	budget := w.FlushBudget()
	if budget.Generation != 2 || budget.Used != 0 || budget.Reserved != 0 || budget.Remaining != 8192 {
		t.Fatalf("FlushBudget = %+v, want a clean generation two budget", budget)
	}
	if _, err := w.Settle(second.TicketID); !errors.Is(err, impl.ErrPageMissing) {
		t.Fatalf("write-back of a flushed page = %v, want ErrPageMissing", err)
	}
	fresh := admitPage(t, w, "vol-01", "page-1", 100, 600)
	if fresh.Generation != 2 || fresh.TicketID != "vol-01/page-1#1" {
		t.Fatalf("Admit after rotation = %+v, want the first ticket of generation two", fresh)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one rotation and three admissions", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous table untouched.
func TestSnapshotRestoreKeepsWindowState(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	merged := admitPage(t, w, "vol-01", "page-1", 300, 600)
	admitPage(t, w, "vol-01", "page-1", 100, 600)
	live := admitPage(t, w, "vol-01", "page-2", 200, 600)
	if _, err := w.Settle(merged.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	target := impl.NewWriteBackWindow(impl.WriteBackPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != w.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, w.Policy())
	}
	if got := target.Generation(); got != 1 {
		t.Fatalf("Generation after restore = %d, want 1", got)
	}
	if target.Frozen() {
		t.Fatal("Frozen after restore = true, want a running table")
	}
	view, ok := target.WindowInfo("vol-01")
	if !ok || view.DirtyBytes != 200 || view.Pending != 1 || view.Flushed != 1 || view.Level != 20 {
		t.Fatalf("WindowInfo after restore = %+v/%v, want the pending page continued", view, ok)
	}
	if ticket, ok := target.TicketInfo(merged.TicketID); !ok || !ticket.Settled || ticket.Bytes != 400 || ticket.Merged != 1 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the merged page written back", ticket, ok)
	}
	budget := target.FlushBudget()
	if budget.Used != 400 || budget.Reserved != 200 || budget.Remaining != 7592 {
		t.Fatalf("FlushBudget after restore = %+v, want 400 used and 200 reserved", budget)
	}
	if receipt, err := target.Settle(live.TicketID); err != nil || receipt.Level != 0 {
		t.Fatalf("Settle after restore = %+v/%v, want the window drained", receipt, err)
	}
	fresh := admitPage(t, target, "vol-01", "page-3", 100, 600)
	if fresh.Generation != 1 || fresh.TicketID != "vol-01/page-3#3" {
		t.Fatalf("Admit after restore = %+v, want generation one continued", fresh)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	ticket := admitPage(t, w, "vol-01", "page-1", 300, 600)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewWriteBackWindow(writeBackPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-write-back-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.FlushBudget(); budget.Reserved != 300 || budget.Pages != 1 {
			t.Fatalf("FlushBudget after payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the live page", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different volume keys; the same key is exercised
// only by sequential admission tests.
func TestConcurrentDistinctVolumesSettleIndependently(t *testing.T) {
	w := impl.NewWriteBackWindow(writeBackPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			volumeID := fmt.Sprintf("vol-%02d", n)
			ticket, err := w.Admit(volumeID, "page-1", 100, 600)
			if err != nil {
				errs[n] = err
				return
			}
			_, errs[n] = w.Settle(ticket.TicketID)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: %v", i, err)
		}
	}
	if got := w.WindowCount(); got != writers {
		t.Fatalf("WindowCount = %d, want %d volumes", got, writers)
	}
	if budget := w.FlushBudget(); budget.Used != writers*100 || budget.Reserved != 0 {
		t.Fatalf("FlushBudget = %+v, want every page charged once", budget)
	}
	if stats := w.Stats(); stats.Admitted != writers || stats.Settled != writers {
		t.Fatalf("Stats = %+v, want %d admissions and settlements", stats, writers)
	}
}

// Wide scale: admission and write-back must stay inside the p99, memory and
// comparison budgets at the target size.
func TestWideWriteBackWindowMeetsMemoryBudget(t *testing.T) {
	const volumes = 12
	const perVolume = 10000
	const total = volumes * perVolume
	const maxCompare = 32
	policy := impl.WriteBackPolicy{
		MaxVolumes:     volumes,
		MaxPages:       total,
		MaxWindowBytes: 1 << 30,
		LowWatermark:   1000,
		HighWatermark:  total,
		FlushBudget:    total,
		MaxCompares:    maxCompare,
	}
	w := impl.NewWriteBackWindow(policy)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for volume := 0; volume < volumes; volume++ {
		volumeID := fmt.Sprintf("vol-%02d", volume)
		for page := 0; page < perVolume; page++ {
			pageKey := fmt.Sprintf("page-%07d", page)
			if _, err := w.Admit(volumeID, pageKey, 1, 1000); err != nil {
				t.Fatalf("%d pages: Admit(%q,%q): %v", total, volumeID, pageKey, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
		t.Fatalf("%d pages use %d bytes, want at most 96 MiB", total, used)
	}

	const probes = 4000
	durations := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		ticketID := fmt.Sprintf("vol-%02d/page-%07d#1", i%volumes, i)
		start := time.Now()
		receipt, err := w.Settle(ticketID)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("%d pages: Settle(%q): %v", total, ticketID, err)
		}
		if receipt.Compared <= 0 || receipt.Compared > maxCompare {
			t.Fatalf("%d pages: Settle compared %d records, want 1..%d", total, receipt.Compared, maxCompare)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 350*time.Microsecond {
		t.Fatalf("p99 write-back = %v, want at most 350us", p99)
	}
	if stats := w.Stats(); stats.Pages != total || stats.Admitted != int64(total) {
		t.Fatalf("Stats = %+v, want every page counted", stats)
	}
	budget := w.FlushBudget()
	if budget.Used != probes || budget.Reserved != total-probes {
		t.Fatalf("FlushBudget = %+v, want %d bytes used", budget, probes)
	}
}
