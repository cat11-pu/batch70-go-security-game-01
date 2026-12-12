package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-chapter-marker-window"
)

func markerPolicy() impl.MarkerPolicy {
	return impl.MarkerPolicy{
		MaxWindows:   16,
		MaxTickets:   64,
		MaxPerWindow: 4,
		WindowSpan:   120,
		MaxOffset:    10000,
		MaxCompares:  24,
	}
}

func placeMarker(t *testing.T, m *impl.ChapterMarkerWindow, windowID, name string, offset, span int) impl.MarkerTicket {
	t.Helper()
	ticket, err := m.Admit(windowID, name, offset, span)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", windowID, name, offset, span, err)
	}
	return ticket
}

func TestApplyPolicyAdoptsMarkerBounds(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	next := impl.MarkerPolicy{
		MaxWindows:   24,
		MaxTickets:   96,
		MaxPerWindow: 6,
		WindowSpan:   180,
		MaxOffset:    20000,
		MaxCompares:  32,
	}
	if err := m.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := m.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	bad := next
	bad.MaxPerWindow = 0
	if err := m.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("ApplyPolicy with a zero per-window ceiling = %v, want ErrInvalidPolicy", err)
	}
	badOffset := next
	badOffset.MaxOffset = 0
	if err := m.ApplyPolicy(badOffset); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("ApplyPolicy with a zero offset ceiling = %v, want ErrInvalidPolicy", err)
	}
	if got := m.Policy(); got != next {
		t.Fatalf("Policy after rejected replacements = %+v, want %+v", got, next)
	}
}

func TestAdmitPlacesMarkerInWindow(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	ticket := placeMarker(t, m, "cut-01", "prologue", 40, 30)
	if ticket.TicketID == "" || ticket.WindowID != "cut-01" || ticket.Name != "prologue" {
		t.Fatalf("Admit = %+v, want a marker ticket for cut-01/prologue", ticket)
	}
	if ticket.Offset != 40 || ticket.Span != 30 || ticket.Consumed != 0 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh marker at offset forty with a span of thirty", ticket)
	}
	view, ok := m.WindowInfo("cut-01")
	if !ok || view.Name != "prologue" || view.Start != 40 || view.End != 70 {
		t.Fatalf("WindowInfo = %+v/%v, want the cut-01 window spanning forty to seventy", view, ok)
	}
	if view.Markers != 1 || view.Settled != 0 || view.Closed || view.Frozen || view.Generation != 1 {
		t.Fatalf("WindowInfo = %+v, want one open marker window at generation one", view)
	}
	if count := m.MarkerCount("cut-01"); count != 1 {
		t.Fatalf("MarkerCount = %d, want 1", count)
	}
	if start, end, ok := m.WindowSpan("cut-01"); !ok || start != 40 || end != 70 {
		t.Fatalf("WindowSpan = %d/%d/%v, want 40/70/true", start, end, ok)
	}
	if m.WindowCount() != 1 || m.TicketCount() != 1 {
		t.Fatalf("WindowCount/TicketCount = %d/%d, want 1/1", m.WindowCount(), m.TicketCount())
	}
	if stats := m.Stats(); stats.Admitted != 1 || stats.Windows != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted marker", stats)
	}
}

func TestAdmitRejectsDuplicateNameInWindow(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	placeMarker(t, m, "cut-02", "battle", 100, 25)
	if _, err := m.Admit("cut-02", "battle", 140, 25); !errors.Is(err, impl.ErrNameConflict) {
		t.Fatalf("second marker with the same name = %v, want ErrNameConflict", err)
	}
	if _, err := m.Admit("cut-02", "", 140, 25); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("marker with an empty name = %v, want ErrInvalidArgument", err)
	}
	other := placeMarker(t, m, "cut-03", "battle", 200, 25)
	if other.WindowID != "cut-03" {
		t.Fatalf("Admit across windows = %+v, want the same name accepted in another window", other)
	}
	if count := m.MarkerCount("cut-02"); count != 1 {
		t.Fatalf("MarkerCount(cut-02) = %d, want 1", count)
	}
	if stats := m.Stats(); stats.Rejected != 2 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want two rejections and two admissions", stats)
	}
}

func TestAdmitRejectsOffsetOutsideWindow(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	cases := []struct {
		name   string
		offset int
		span   int
	}{
		{"negative offset", -1, 20},
		{"offset on the ceiling", 10000, 20},
		{"span ends past the ceiling", 9990, 20},
		{"zero span", 10, 0},
		{"span over the window bound", 10, 121},
	}
	for _, c := range cases {
		if _, err := m.Admit("cut-04", "intro", c.offset, c.span); !errors.Is(err, impl.ErrOffsetRange) {
			t.Fatalf("%s: Admit = %v, want ErrOffsetRange", c.name, err)
		}
	}
	if count := m.MarkerCount("cut-04"); count != 0 {
		t.Fatalf("MarkerCount after rejected markers = %d, want 0", count)
	}
	if stats := m.Stats(); stats.Rejected != int64(len(cases)) || stats.Admitted != 0 {
		t.Fatalf("Stats = %+v, want %d rejections", stats, len(cases))
	}
}

func TestAdmitGroupRespectsPerWindowCeiling(t *testing.T) {
	policy := markerPolicy()
	policy.MaxWindows = 2
	policy.MaxTickets = 8
	policy.MaxPerWindow = 3
	m := impl.NewChapterMarkerWindow(policy)
	group, err := m.AdmitGroup("cut-05", "montage", 3, 60, 15)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitGroup returned %d markers, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.WindowID != "cut-05" || ticket.Span != 15 || ticket.Generation != 1 || ticket.Settled {
			t.Fatalf("group marker %d = %+v, want a live cut-05 marker", i, ticket)
		}
	}
	if _, err := m.AdmitGroup("cut-05", "montage", 1, 120, 15); !errors.Is(err, impl.ErrMarkerCap) {
		t.Fatalf("group over the per-window ceiling = %v, want ErrMarkerCap", err)
	}
	if _, err := m.AdmitGroup("cut-05", "montage", 0, 120, 15); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if count := m.MarkerCount("cut-05"); count != 3 {
		t.Fatalf("MarkerCount = %d, want 3", count)
	}
}

func TestSettleConsumesWindowSpan(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	ticket := placeMarker(t, m, "cut-06", "chase", 200, 40)
	first, err := m.Settle(ticket.TicketID, 25)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 25 || first.Remaining != 15 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want twenty-five consumed and fifteen left", first)
	}
	if first.Compared <= 0 || first.Compared > 24 {
		t.Fatalf("Settle compared %d markers, want 1..24", first.Compared)
	}
	if view, ok := m.WindowInfo("cut-06"); !ok || view.Settled != 25 {
		t.Fatalf("WindowInfo = %+v/%v, want twenty-five settled frames", view, ok)
	}
	second, err := m.Settle(ticket.TicketID, 15)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Ticket.Consumed != 40 {
		t.Fatalf("second Settle = %+v, want the marker fully settled", second)
	}
	if view, ok := m.WindowInfo("cut-06"); !ok || view.Settled != 40 {
		t.Fatalf("WindowInfo = %+v/%v, want forty settled frames", view, ok)
	}
	if stats := m.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled marker and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	ticket := placeMarker(t, m, "cut-07", "dusk", 300, 20)
	if _, err := m.Settle(ticket.TicketID, 21); !errors.Is(err, impl.ErrSpanOverdraft) {
		t.Fatalf("settlement over the marker span = %v, want ErrSpanOverdraft", err)
	}
	if _, err := m.Settle("ghost#1", 5); !errors.Is(err, impl.ErrMarkerMissing) {
		t.Fatalf("settlement of an unknown marker = %v, want ErrMarkerMissing", err)
	}
	if _, err := m.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.Settle(ticket.TicketID, 20); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := m.Settle(ticket.TicketID, 5); !errors.Is(err, impl.ErrMarkerSettled) {
		t.Fatalf("replayed settlement = %v, want ErrMarkerSettled", err)
	}
	if view, ok := m.WindowInfo("cut-07"); !ok || view.Settled != 20 {
		t.Fatalf("WindowInfo = %+v/%v, want twenty settled frames after rejected retries", view, ok)
	}
}

func TestExpireCollapsesStaleMarkers(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	stale := placeMarker(t, m, "cut-08a", "dawn", 10, 20)
	live := placeMarker(t, m, "cut-08b", "noon", 100, 30)
	report := m.Expire(40)
	if report.Frame != 40 || report.Tickets != 1 || report.Windows != 1 || report.Released != 20 {
		t.Fatalf("Expire = %+v, want one stale marker and twenty released frames", report)
	}
	if report.Closed != 1 || report.Generation != 1 {
		t.Fatalf("Expire = %+v, want one closed window at generation one", report)
	}
	if _, ok := m.TicketInfo(stale.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired marker", stale.TicketID)
	}
	if _, ok := m.TicketInfo(live.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a marker inside its span", live.TicketID)
	}
	if windows := m.ListWindows(); len(windows) != 1 || windows[0].WindowID != "cut-08b" {
		t.Fatalf("ListWindows = %+v, want only the cut-08b window", windows)
	}
	if stats := m.Stats(); stats.Expired != 1 || stats.Closed != 1 {
		t.Fatalf("Stats = %+v, want one expired marker and one closed window", stats)
	}
}

func TestCloseWindowPublishesChapter(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	first := placeMarker(t, m, "cut-09", "dawn", 500, 40)
	second := placeMarker(t, m, "cut-09", "noon", 520, 30)
	for _, ticket := range []impl.MarkerTicket{first, second} {
		if _, err := m.Settle(ticket.TicketID, ticket.Span); err != nil {
			t.Fatalf("Settle(%q): %v", ticket.TicketID, err)
		}
	}
	chapter, err := m.CloseWindow("cut-09", 560)
	if err != nil {
		t.Fatalf("CloseWindow: %v", err)
	}
	if chapter.WindowID != "cut-09" || chapter.Name != "dawn" || chapter.Start != 500 || chapter.End != 550 {
		t.Fatalf("CloseWindow = %+v, want the cut-09 chapter from five hundred to five fifty", chapter)
	}
	if chapter.Markers != 2 || chapter.Generation != 1 || chapter.Published != 1 {
		t.Fatalf("CloseWindow = %+v, want two markers and the first published chapter", chapter)
	}
	if stored, ok := m.ChapterInfo(1); !ok || stored != chapter {
		t.Fatalf("ChapterInfo(1) = %+v/%v, want the published chapter", stored, ok)
	}
	if view, ok := m.WindowInfo("cut-09"); !ok || !view.Closed {
		t.Fatalf("WindowInfo = %+v/%v, want the window closed", view, ok)
	}
	if chapters := m.ListChapters(); len(chapters) != 1 {
		t.Fatalf("ListChapters = %+v, want one chapter", chapters)
	}
	if _, err := m.CloseWindow("cut-09", 561); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("second close = %v, want ErrWindowClosed", err)
	}
	open := placeMarker(t, m, "cut-10", "epilogue", 700, 40)
	if _, err := m.CloseWindow("cut-10", 740); !errors.Is(err, impl.ErrUnsettledMarker) {
		t.Fatalf("close with an unsettled marker %q = %v, want ErrUnsettledMarker", open.TicketID, err)
	}
	if _, err := m.CloseWindow("cut-11", 800); !errors.Is(err, impl.ErrWindowMissing) {
		t.Fatalf("close of an unknown window = %v, want ErrWindowMissing", err)
	}
}

func TestRotateDropsOldGenerationMarkers(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	ticket := placeMarker(t, m, "cut-12", "finale", 80, 40)
	report := m.Rotate(120)
	if report.Generation != 2 || report.Windows != 1 || report.Tickets != 1 {
		t.Fatalf("Rotate = %+v, want generation two and one dropped window", report)
	}
	if m.Generation() != 2 {
		t.Fatalf("Generation = %d, want 2", m.Generation())
	}
	if _, err := m.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation marker = %v, want ErrStaleGeneration", err)
	}
	if chapters := m.ListChapters(); len(chapters) != 0 {
		t.Fatalf("ListChapters = %+v, want no chapters of the old generation", chapters)
	}
	fresh := placeMarker(t, m, "cut-12", "finale", 130, 40)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if m.TicketCount() != 1 || m.WindowCount() != 1 {
		t.Fatalf("TicketCount/WindowCount = %d/%d, want 1/1", m.TicketCount(), m.WindowCount())
	}
}

func TestFreezeThawKeepsWindowContents(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	ticket := placeMarker(t, m, "cut-13", "freeze-frame", 60, 30)
	frozen, err := m.FreezeState("color-grade")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "color-grade" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window at generation one", frozen)
	}
	if frozen.Windows != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want one window and one marker preserved", frozen)
	}
	if _, err := m.Admit("cut-13", "next", 120, 20); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := m.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := m.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := m.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running window at generation one", thawed)
	}
	if _, err := m.Settle(ticket.TicketID, 10); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if view, ok := m.WindowInfo("cut-13"); !ok || view.Settled != 10 || view.Closed {
		t.Fatalf("WindowInfo = %+v/%v, want ten settled frames after thaw", view, ok)
	}
	if _, err := m.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := m.Stats(); stats.Frozen != 1 || stats.Thawed != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}
