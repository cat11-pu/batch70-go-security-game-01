package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-audio-ducking-window"
)

func duckPolicy() impl.DuckPolicy {
	return impl.DuckPolicy{
		WindowTicks:   60,
		MaxWindows:    8,
		MaxTickets:    32,
		MaxDuck:       24,
		MaxGroup:      4,
		CompareBudget: 64,
	}
}

func triggerDuck(t *testing.T, d *impl.AudioDuckingWindow, sourceID, key string, gain, start, end int) impl.DuckTicket {
	t.Helper()
	ticket, err := d.Admit(sourceID, key, gain, start, end)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", sourceID, key, gain, start, end, err)
	}
	return ticket
}

// Admission scenarios: policy adoption, one ticket per trigger key and grouped
// triggers that share the window gain.
func TestApplyPolicyAdoptsDuckingBounds(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	next := impl.DuckPolicy{
		WindowTicks:   90,
		MaxWindows:    12,
		MaxTickets:    128,
		MaxDuck:       32,
		MaxGroup:      6,
		CompareBudget: 96,
	}
	if err := d.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := d.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
	bad := next
	bad.MaxDuck = 0
	if err := d.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("ApplyPolicy with a zero gain ceiling = %v, want ErrInvalidPolicy", err)
	}
	if got := d.Policy(); got != next {
		t.Fatalf("Policy() after a rejected ApplyPolicy = %+v, want the previous bounds %+v", got, next)
	}
	if got := d.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if windows := d.ListWindows(); len(windows) != 0 {
		t.Fatalf("ListWindows() = %+v, want none", windows)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	cases := []impl.DuckPolicy{
		{WindowTicks: 0, MaxWindows: 8, MaxTickets: 32, MaxDuck: 24, MaxGroup: 4, CompareBudget: 64},
		{WindowTicks: 60, MaxWindows: 0, MaxTickets: 32, MaxDuck: 24, MaxGroup: 4, CompareBudget: 64},
		{WindowTicks: 60, MaxWindows: 8, MaxTickets: 0, MaxDuck: 24, MaxGroup: 4, CompareBudget: 64},
		{WindowTicks: 60, MaxWindows: 8, MaxTickets: 32, MaxDuck: 0, MaxGroup: 4, CompareBudget: 64},
		{WindowTicks: 60, MaxWindows: 8, MaxTickets: 32, MaxDuck: 24, MaxGroup: 0, CompareBudget: 64},
		{WindowTicks: 60, MaxWindows: 8, MaxTickets: 32, MaxDuck: 24, MaxGroup: 4, CompareBudget: 0},
	}
	for i, policy := range cases {
		if err := d.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := d.Policy(); got != duckPolicy() {
		t.Fatalf("Policy() = %+v, want the original bounds after every rejection", got)
	}
	if stats := d.Stats(); stats.Admitted != 0 || stats.Rejected != int64(len(cases)) {
		t.Fatalf("Stats() = %+v, want %d rejections and no admissions", stats, len(cases))
	}
}

func TestAdmitOpensDuckingWindow(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	ticket := triggerDuck(t, d, "voice-1", "line-7", 12, 100, 130)
	want := impl.DuckTicket{
		TicketID:   "voice-1:line-7",
		WindowID:   "voice-1:duck",
		SourceID:   "voice-1",
		Key:        "line-7",
		Gain:       12,
		Start:      100,
		End:        130,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := d.TicketInfo("voice-1:line-7")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	wantView := impl.DuckWindowView{
		WindowID:   "voice-1:duck",
		SourceID:   "voice-1",
		Start:      100,
		End:        130,
		Ducked:     12,
		Remaining:  1,
		Generation: 1,
	}
	view, ok := d.WindowInfo("voice-1:duck")
	if !ok || view != wantView {
		t.Fatalf("WindowInfo = %+v/%v, want %+v", view, ok, wantView)
	}
	if got := d.CurrentGain(); got != 12 {
		t.Fatalf("CurrentGain() = %d, want 12", got)
	}
	budget := d.Budget()
	if budget.Used != 12 || budget.Limit != 192 || budget.Pending != 1 {
		t.Fatalf("Budget() = %+v, want twelve of one hundred ninety-two in use", budget)
	}
	if stats := d.Stats(); stats.Windows != 1 || stats.Pending != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want one window with one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateSourceTrigger(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	first := triggerDuck(t, d, "voice-1", "line", 10, 100, 120)
	if _, err := d.Admit("voice-1", "line", 6, 101, 121); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("second trigger on the same key = %v, want ErrTicketExists", err)
	}
	if _, err := d.Admit("", "line", 6, 101, 121); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty source = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.Admit("voice-1", "", 6, 101, 121); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty trigger key = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.Admit("voice-1", "line-2", 0, 101, 121); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero gain = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.Admit("voice-1", "line-2", 25, 101, 121); !errors.Is(err, impl.ErrGainRange) {
		t.Fatalf("gain above the ceiling = %v, want ErrGainRange", err)
	}
	if _, err := d.Admit("voice-1", "line-2", 6, 121, 121); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("empty envelope = %v, want ErrWindowRange", err)
	}
	other := triggerDuck(t, d, "voice-2", "line", 8, 102, 122)
	if other.WindowID != "voice-2:duck" || other.Generation != 1 {
		t.Fatalf("trigger on a second source = %+v, want its own window at generation one", other)
	}
	view, ok := d.WindowInfo("voice-1:duck")
	if !ok || view.Remaining != 1 || view.Ducked != 10 {
		t.Fatalf("WindowInfo after rejected triggers = %+v/%v, want the untouched window", view, ok)
	}
	if key, ok := d.OldestTrigger("voice-1"); !ok || key != first.Key {
		t.Fatalf("OldestTrigger = %q/%v, want %q", key, ok, first.Key)
	}
	if sources := d.ListSources(); len(sources) != 2 || sources[0] != "voice-1" || sources[1] != "voice-2" {
		t.Fatalf("ListSources() = %+v, want both sources ordered", sources)
	}
	if stats := d.Stats(); stats.Admitted != 2 || stats.Rejected != 6 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and six rejected tickets", stats)
	}
}

func TestAdmitGroupAppliesSharedGain(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	tickets, err := d.AdmitGroup("voice-2", 3, 8, 200, 240)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(tickets) != 3 {
		t.Fatalf("AdmitGroup returned %d tickets, want 3", len(tickets))
	}
	for i, ticket := range tickets {
		if ticket.Key != fmt.Sprintf("g-%d", i+1) || ticket.Gain != 8 || ticket.Generation != 1 {
			t.Fatalf("ticket %d = %+v, want group key g-%d at gain eight", i, ticket, i+1)
		}
	}
	view, ok := d.WindowInfo("voice-2:duck")
	if !ok || view.Remaining != 3 || view.Ducked != 8 {
		t.Fatalf("WindowInfo = %+v/%v, want three tickets at gain eight", view, ok)
	}
	if _, err := d.AdmitGroup("voice-3", 0, 4, 200, 220); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.AdmitGroup("voice-3", 5, 4, 200, 220); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("group above the policy ceiling = %v, want ErrInvalidArgument", err)
	}
	pending, err := d.Pending("voice-2:duck")
	if err != nil || len(pending) != 3 {
		t.Fatalf("Pending = %+v/%v, want the three accepted tickets", pending, err)
	}
}

// Envelope scenarios: partial settlement holds the rest of the gain, extension
// moves the envelope, and release returns the remainder to the budget.
func TestSettleHoldsGainUntilWindowEnds(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	ticket := triggerDuck(t, d, "voice-1", "line", 12, 100, 130)
	receipt, err := d.Settle(ticket.TicketID, 5)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "voice-1:line",
		WindowID:   "voice-1:duck",
		Restored:   5,
		Held:       7,
		Generation: 1,
		Remaining:  1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if got := d.CurrentGain(); got != 7 {
		t.Fatalf("CurrentGain() = %d, want 7 after a partial settlement", got)
	}
	final, err := d.Settle(ticket.TicketID, 7)
	if err != nil {
		t.Fatalf("final Settle: %v", err)
	}
	if final.Held != 0 || final.Restored != 7 {
		t.Fatalf("final Settle = %+v, want the envelope fully restored", final)
	}
	if _, err := d.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("Settle on a settled ticket = %v, want ErrTicketSettled", err)
	}
	if _, err := d.Settle("voice-1:missing", 1); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if stats := d.Stats(); stats.Settled != 1 || stats.Restored != 12 {
		t.Fatalf("Stats() = %+v, want one settled ticket and twelve restored", stats)
	}
}

func TestSettleRejectsOverdraw(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	ticket := triggerDuck(t, d, "voice-1", "shout", 10, 100, 140)
	if _, err := d.Settle(ticket.TicketID, 11); !errors.Is(err, impl.ErrGainBudget) {
		t.Fatalf("Settle above the held gain = %v, want ErrGainBudget", err)
	}
	if got := d.CurrentGain(); got != 10 {
		t.Fatalf("CurrentGain() after an overdraw = %d, want the untouched gain ten", got)
	}
	if _, err := d.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Settle with a zero amount = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.Settle(ticket.TicketID, 10); err != nil {
		t.Fatalf("Settle at the held gain: %v", err)
	}
	if _, err := d.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("Settle after the envelope closed = %v, want ErrTicketSettled", err)
	}
}

func TestExtendWindowMovesEnvelope(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	ticket := triggerDuck(t, d, "voice-1", "line", 9, 100, 120)
	extended, err := d.ExtendWindow(ticket.TicketID, 150)
	if err != nil {
		t.Fatalf("ExtendWindow: %v", err)
	}
	if extended.End != 150 || extended.Gain != 9 {
		t.Fatalf("ExtendWindow = %+v, want the envelope stretched to 150", extended)
	}
	if _, err := d.ExtendWindow(ticket.TicketID, 100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ExtendWindow to its start = %v, want ErrInvalidArgument", err)
	}
	if _, err := d.ExtendWindow(ticket.TicketID, 161); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("ExtendWindow past the policy span = %v, want ErrWindowRange", err)
	}
	if _, err := d.ExtendWindow("voice-1:missing", 150); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("ExtendWindow on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	view, ok := d.WindowInfo("voice-1:duck")
	if !ok || view.End != 150 {
		t.Fatalf("WindowInfo = %+v/%v, want the window ending at 150", view, ok)
	}
}

func TestReleaseTicketRestoresGain(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	ticket := triggerDuck(t, d, "voice-1", "line", 10, 100, 130)
	if _, err := d.Settle(ticket.TicketID, 4); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	receipt, err := d.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "voice-1:line",
		WindowID:   "voice-1:duck",
		Restored:   6,
		Held:       0,
		Generation: 1,
		Remaining:  0,
	}
	if receipt != want {
		t.Fatalf("ReleaseTicket = %+v, want %+v", receipt, want)
	}
	if got := d.CurrentGain(); got != 0 {
		t.Fatalf("CurrentGain() after release = %d, want 0", got)
	}
	if _, err := d.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("ReleaseTicket on a closed ticket = %v, want ErrTicketMissing", err)
	}
	if stats := d.Stats(); stats.Restored != 10 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want ten restored and no pending ticket", stats)
	}
}

// Expiry, rotation and freeze scenarios: gain returns to the budget on every
// closing path and stays put while frozen.
func TestExpireRestoresBackgroundGain(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	triggerDuck(t, d, "voice-1", "line", 5, 100, 130)
	triggerDuck(t, d, "voice-2", "line", 7, 120, 160)
	report, err := d.Expire(130)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Restored != 5 || report.Expired != 1 || report.Remaining != 1 || report.Windows != 1 {
		t.Fatalf("Expire = %+v, want one window restored and one left open", report)
	}
	again, err := d.Expire(130)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Restored != 0 {
		t.Fatalf("second Expire restored %d, want 0", again.Restored)
	}
	final, err := d.Expire(161)
	if err != nil {
		t.Fatalf("final Expire: %v", err)
	}
	if final.Restored != 7 || final.Expired != 1 || final.Remaining != 0 {
		t.Fatalf("final Expire = %+v, want the second window restored", final)
	}
	if got := d.CurrentGain(); got != 0 {
		t.Fatalf("CurrentGain() = %d, want 0 after every window expired", got)
	}
	if stats := d.Stats(); stats.Expired != 2 || stats.Restored != 12 || stats.Pending != 0 {
		t.Fatalf("Stats() = %+v, want two expired windows and twelve restored", stats)
	}
}

func TestRotateResetsGain(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	triggerDuck(t, d, "voice-1", "line", 5, 100, 130)
	triggerDuck(t, d, "voice-2", "shout", 7, 110, 140)
	report, err := d.Rotate(200)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Restored != 12 || report.Remaining != 0 {
		t.Fatalf("Rotate = %+v, want generation two with twelve restored", report)
	}
	if got := d.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := d.Settle("voice-1:line", 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Settle on a rotated ticket = %v, want ErrGenerationStale", err)
	}
	if _, err := d.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	ticket := triggerDuck(t, d, "voice-1", "line", 6, 200, 220)
	if ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want a ticket of generation two", ticket)
	}
	if stats := d.Stats(); stats.Rotated != 1 || stats.Pending != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want one rotation and one pending ticket", stats)
	}
}

func TestFreezeStateHoldsCurrentGain(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	ticket := triggerDuck(t, d, "voice-1", "line", 12, 100, 130)
	if _, err := d.Settle(ticket.TicketID, 5); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := d.FreezeState("focus loss")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Gain != 7 || view.Windows != 1 || view.Reason != "focus loss" {
		t.Fatalf("FreezeState = %+v, want the seven point gain held across one window", view)
	}
	if _, err := d.Admit("voice-2", "line", 6, 110, 140); !errors.Is(err, impl.ErrWindowFrozen) {
		t.Fatalf("Admit on a frozen table = %v, want ErrWindowFrozen", err)
	}
	if got := d.CurrentGain(); got != 7 {
		t.Fatalf("CurrentGain() while frozen = %d, want 7", got)
	}
	if stats := d.Stats(); stats.Frozen != 1 || stats.Rejected != 1 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one freeze, one rejection and one pending ticket", stats)
	}
}

func TestThawStateResumesEnvelope(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	ticket := triggerDuck(t, d, "voice-1", "line", 9, 100, 140)
	if _, err := d.FreezeState("pause"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := d.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || view.Gain != 9 || view.Generation != 1 {
		t.Fatalf("ThawState = %+v, want the nine point gain resumed at generation one", view)
	}
	receipt, err := d.Settle(ticket.TicketID, 9)
	if err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if receipt.Held != 0 || receipt.Restored != 9 {
		t.Fatalf("Settle after thaw = %+v, want the envelope fully restored", receipt)
	}
	if _, err := d.ThawState("again"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("ThawState on an unfrozen table = %v, want ErrNotFrozen", err)
	}
	if stats := d.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Settled != 1 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and one settlement", stats)
	}
}

// Recovery scenarios: the opaque payload restores windows, tickets and gain,
// and malformed payloads leave the table untouched.
func TestCaptureRestoreKeepsWindowsAndTickets(t *testing.T) {
	src := impl.NewAudioDuckingWindow(duckPolicy())
	triggerDuck(t, src, "voice-1", "line", 12, 100, 130)
	triggerDuck(t, src, "voice-1", "shout", 8, 105, 135)
	triggerDuck(t, src, "voice-2", "line", 6, 110, 140)
	if _, err := src.Settle("voice-1:line", 4); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewAudioDuckingWindow(impl.DuckPolicy{WindowTicks: 1, MaxWindows: 1, MaxTickets: 1, MaxDuck: 1, MaxGroup: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy() after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, src.Generation())
	}
	if got := target.CurrentGain(); got != src.CurrentGain() {
		t.Fatalf("CurrentGain() after restore = %d, want %d", got, src.CurrentGain())
	}
	first, ok := target.WindowInfo("voice-1:duck")
	if !ok || first.Remaining != 2 || first.Ducked != 8 {
		t.Fatalf("WindowInfo after restore = %+v/%v, want two pending triggers at gain eight", first, ok)
	}
	pending, err := target.Pending("voice-1:duck")
	if err != nil || len(pending) != 2 {
		t.Fatalf("Pending after restore = %+v/%v, want both tickets", pending, err)
	}
	if stats := target.Stats(); stats.Windows != 2 || stats.Admitted != 3 || stats.Restored != 4 {
		t.Fatalf("Stats() after restore = %+v, want both windows and both counters", stats)
	}
	next := triggerDuck(t, target, "voice-2", "shout", 5, 150, 170)
	if next.WindowID != "voice-2:duck" || next.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want the second source window at generation one", next)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	d := impl.NewAudioDuckingWindow(duckPolicy())
	triggerDuck(t, d, "voice-keep", "line", 9, 100, 140)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-ducking-table"),
		[]byte("{"),
		[]byte(`{"windows":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := d.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := d.WindowInfo("voice-keep:duck")
		if !ok || view.Remaining != 1 || view.Ducked != 9 {
			t.Fatalf("WindowInfo after payload %d = %+v/%v, want the untouched window", i, view, ok)
		}
		if stats := d.Stats(); stats.Admitted != 1 || stats.Pending != 1 {
			t.Fatalf("Stats() after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestConcurrentAdmitOnDistinctSources(t *testing.T) {
	policy := duckPolicy()
	policy.MaxWindows = 8
	d := impl.NewAudioDuckingWindow(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = d.Admit(fmt.Sprintf("voice-%d", n), "line", 6, 300+n, 320+n)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		view, ok := d.WindowInfo(fmt.Sprintf("voice-%d:duck", i))
		if !ok || view.Remaining != 1 || view.Ducked != 6 {
			t.Fatalf("window for voice-%d after the race = %+v/%v, want one trigger at gain six", i, view, ok)
		}
	}
	if stats := d.Stats(); stats.Windows != writers || stats.Admitted != writers {
		t.Fatalf("Stats() = %+v, want %d windows with one admission each", stats, writers)
	}
}

func TestWideScaleDuckingWindowsMeetMemoryBudget(t *testing.T) {
	policy := impl.DuckPolicy{
		WindowTicks:   64,
		MaxWindows:    8,
		MaxTickets:    60000,
		MaxDuck:       24,
		MaxGroup:      8,
		CompareBudget: 128,
	}
	d := impl.NewAudioDuckingWindow(policy)
	const sources = 8
	const perSource = 7500

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	durations := make([]time.Duration, 0, sources*perSource)
	for seq := 1; seq <= perSource; seq++ {
		for s := 0; s < sources; s++ {
			sourceID := fmt.Sprintf("voice-%d", s)
			start := time.Now()
			ticket, err := d.Admit(sourceID, fmt.Sprintf("k-%d", seq), 4, seq, seq+8)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s trigger %d: Admit: %v", sourceID, seq, err)
			}
			if ticket.Gain != 4 || ticket.Generation != 1 {
				t.Fatalf("%s trigger %d: ticket = %+v, want gain four at generation one", sourceID, seq, ticket)
			}
			budget := d.Budget()
			if budget.CompareUsed <= 0 || budget.CompareUsed > policy.CompareBudget {
				t.Fatalf("%s trigger %d: admission compared %d tickets, want 1..%d", sourceID, seq, budget.CompareUsed, policy.CompareBudget)
			}
			durations = append(durations, elapsed)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 48 MiB", sources*perSource, used)
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 250*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 250us", p99)
	}

	report, err := d.Expire(perSource + 10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Restored != sources*4 || report.Expired != sources || report.Remaining != 0 {
		t.Fatalf("Expire = %+v, want every source window restored", report)
	}
	if got := d.CurrentGain(); got != 0 {
		t.Fatalf("CurrentGain() = %d, want 0 after every window expired", got)
	}
	if stats := d.Stats(); stats.Admitted != sources*perSource || stats.Pending != 0 || stats.Windows != sources {
		t.Fatalf("Stats() = %+v, want %d admissions across %d windows", stats, sources*perSource, sources)
	}
	if count := d.CompareCount(); count <= 0 {
		t.Fatalf("CompareCount() = %d, want a positive count", count)
	}
}
