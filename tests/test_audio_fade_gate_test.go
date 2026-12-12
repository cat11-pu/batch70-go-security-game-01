package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-audio-fade-gate"
)

func fadePolicy() impl.FadePolicy {
	return impl.FadePolicy{
		MaxBuses:       8,
		MaxTickets:     16,
		MaxPerBus:      1,
		EnvelopeBudget: 1000,
		MaxEnvelope:    1000,
		MaxSamples:     4800,
		MaxDeadline:    600,
		MaxCompares:    16,
	}
}

func startFade(t *testing.T, g *impl.AudioFadeGate, busID string, from, to, samples, deadline int) impl.FadeTicket {
	t.Helper()
	ticket, err := g.Admit(busID, from, to, samples, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d,%d): %v", busID, from, to, samples, deadline, err)
	}
	return ticket
}

func runFade(t *testing.T, g *impl.AudioFadeGate, ticketID string, samples int) impl.FadeReceipt {
	t.Helper()
	receipt, err := g.Advance(ticketID, samples)
	if err != nil {
		t.Fatalf("Advance(%q,%d): %v", ticketID, samples, err)
	}
	return receipt
}

func closeFade(t *testing.T, g *impl.AudioFadeGate, ticketID string) impl.FadeReceipt {
	t.Helper()
	receipt, err := g.Settle(ticketID)
	if err != nil {
		t.Fatalf("Settle(%q): %v", ticketID, err)
	}
	return receipt
}

// Policy scenarios: a replacement is adopted whole and malformed bounds keep
// the previous policy in force.
func TestApplyPolicyAdoptsFadeBounds(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	next := impl.FadePolicy{
		MaxBuses:       12,
		MaxTickets:     24,
		MaxPerBus:      2,
		EnvelopeBudget: 1500,
		MaxEnvelope:    1200,
		MaxSamples:     9600,
		MaxDeadline:    900,
		MaxCompares:    48,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	cases := []impl.FadePolicy{
		{MaxBuses: 0, MaxTickets: 16, MaxPerBus: 1, EnvelopeBudget: 1000, MaxEnvelope: 1000, MaxSamples: 4800, MaxDeadline: 600, MaxCompares: 32},
		{MaxBuses: 8, MaxTickets: 0, MaxPerBus: 1, EnvelopeBudget: 1000, MaxEnvelope: 1000, MaxSamples: 4800, MaxDeadline: 600, MaxCompares: 32},
		{MaxBuses: 8, MaxTickets: 16, MaxPerBus: 0, EnvelopeBudget: 1000, MaxEnvelope: 1000, MaxSamples: 4800, MaxDeadline: 600, MaxCompares: 32},
		{MaxBuses: 8, MaxTickets: 16, MaxPerBus: 1, EnvelopeBudget: 0, MaxEnvelope: 1000, MaxSamples: 4800, MaxDeadline: 600, MaxCompares: 32},
		{MaxBuses: 8, MaxTickets: 16, MaxPerBus: 1, EnvelopeBudget: 1000, MaxEnvelope: 0, MaxSamples: 4800, MaxDeadline: 600, MaxCompares: 32},
		{MaxBuses: 8, MaxTickets: 16, MaxPerBus: 1, EnvelopeBudget: 1000, MaxEnvelope: 1000, MaxSamples: 0, MaxDeadline: 600, MaxCompares: 32},
		{MaxBuses: 8, MaxTickets: 16, MaxPerBus: 1, EnvelopeBudget: 1000, MaxEnvelope: 1000, MaxSamples: 4800, MaxDeadline: 0, MaxCompares: 32},
		{MaxBuses: 8, MaxTickets: 16, MaxPerBus: 1, EnvelopeBudget: 1000, MaxEnvelope: 1000, MaxSamples: 4800, MaxDeadline: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != fadePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// Admission scenarios: one ticket per bus, range checks, and grouped admission.
func TestAdmitIssuesFadeTicket(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	ticket := startFade(t, g, "music", 900, 300, 1200, 90)
	if ticket.TicketID != "music#1" || ticket.BusID != "music" || ticket.From != 900 || ticket.To != 300 {
		t.Fatalf("Admit = %+v, want one music fade from 900 to 300", ticket)
	}
	if ticket.Samples != 1200 || ticket.Position != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh ticket at generation one", ticket)
	}
	bus, ok := g.BusInfo("music")
	if !ok || bus.Envelope != 900 || bus.Tickets != 1 || bus.Settled != 0 || bus.Generation != 1 || bus.Frozen {
		t.Fatalf("BusInfo = %+v/%v, want one live ticket holding the starting envelope", bus, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Buses != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want an untouched envelope budget", budget)
	}
	if g.BusCount() != 1 || g.TicketCount() != 1 {
		t.Fatalf("BusCount/TicketCount = %d/%d, want 1/1", g.BusCount(), g.TicketCount())
	}
	pending, err := g.PendingTickets("music")
	if err != nil || len(pending) != 1 || pending[0].TicketID != "music#1" {
		t.Fatalf("PendingTickets = %+v/%v, want the live ticket", pending, err)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Buses != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateBusAndBadRanges(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	startFade(t, g, "music", 800, 400, 600, 60)
	if _, err := g.Admit("music", 800, 400, 600, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same bus = %v, want ErrTicketCap", err)
	}
	if _, err := g.Admit("sfx", 1200, 400, 600, 60); !errors.Is(err, impl.ErrEnvelopeRange) {
		t.Fatalf("starting envelope over the policy range = %v, want ErrEnvelopeRange", err)
	}
	if _, err := g.Admit("sfx", 800, -1, 600, 60); !errors.Is(err, impl.ErrEnvelopeRange) {
		t.Fatalf("negative target envelope = %v, want ErrEnvelopeRange", err)
	}
	if _, err := g.Admit("sfx", 800, 400, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero sample window = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("sfx", 800, 400, 5000, 60); !errors.Is(err, impl.ErrSampleWindow) {
		t.Fatalf("sample window over the policy ceiling = %v, want ErrSampleWindow", err)
	}
	if _, err := g.Admit("sfx", 800, 400, 600, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("", 800, 400, 600, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty bus identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("sfx", 800, 400, 600, 60); err != nil {
		t.Fatalf("valid admission after the rejected probes: %v", err)
	}
	if bus, ok := g.BusInfo("sfx"); !ok || bus.Tickets != 1 {
		t.Fatalf("BusInfo(sfx) = %+v/%v, want the bus admitted by the probe", bus, ok)
	}
	if bus, ok := g.BusInfo("ghost"); ok || bus.Tickets != 0 {
		t.Fatalf("BusInfo(ghost) = %+v/%v, want no bus", bus, ok)
	}
	if stats := g.Stats(); stats.Admitted != 2 || stats.Rejected != 7 {
		t.Fatalf("Stats = %+v, want two admissions and seven rejections", stats)
	}
}

func TestAdmitGroupHonoursPerBusCeiling(t *testing.T) {
	policy := fadePolicy()
	policy.MaxPerBus = 3
	policy.MaxTickets = 8
	g := impl.NewAudioFadeGate(policy)
	group, err := g.AdmitGroup("voices", 3, 800, 200, 900, 120)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitGroup returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.BusID != "voices" || ticket.From != 800 || ticket.To != 200 || ticket.Settled {
			t.Fatalf("AdmitGroup ticket %d = %+v, want a live voices ticket", i, ticket)
		}
	}
	if _, err := g.AdmitGroup("voices", 1, 800, 200, 900, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("group over the per-bus ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitGroup("voices", 0, 800, 200, 900, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if bus, ok := g.BusInfo("voices"); !ok || bus.Tickets != 3 {
		t.Fatalf("BusInfo = %+v/%v, want three live tickets", bus, ok)
	}
	if pending, err := g.PendingTickets("voices"); err != nil || len(pending) != 3 {
		t.Fatalf("PendingTickets = %+v/%v, want three tickets", pending, err)
	}
}

// Envelope scenarios: advancing moves the envelope, settlement pins it, and
// replay or an unfinished window leaves the budget alone.
func TestAdvanceMovesEnvelopeInsideWindow(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	ticket := startFade(t, g, "music", 1000, 0, 1000, 120)
	receipt := runFade(t, g, ticket.TicketID, 250)
	if receipt.Envelope != 750 || receipt.Ticket.Position != 250 || receipt.Remaining != 750 {
		t.Fatalf("Advance = %+v, want the envelope at 750 after 250 samples", receipt)
	}
	if receipt.Compared <= 0 || receipt.Compared > 16 {
		t.Fatalf("Advance compared %d records, want 1..16", receipt.Compared)
	}
	bus, ok := g.BusInfo("music")
	if !ok || bus.Envelope != 750 || bus.Tickets != 1 {
		t.Fatalf("BusInfo = %+v/%v, want the mid-fade envelope", bus, ok)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want no settlement yet", budget)
	}
	if stats := g.Stats(); stats.Advanced != 1 {
		t.Fatalf("Stats = %+v, want one advance", stats)
	}
}

func TestAdvanceRejectsPastWindowEnd(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	ticket := startFade(t, g, "music", 1000, 200, 100, 120)
	if _, err := g.Advance(ticket.TicketID, 150); !errors.Is(err, impl.ErrSampleWindow) {
		t.Fatalf("advance past the sampling window = %v, want ErrSampleWindow", err)
	}
	if _, err := g.Advance(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero advance = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Advance("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("advance on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	stored, ok := g.TicketInfo(ticket.TicketID)
	if !ok || stored.Position != 0 {
		t.Fatalf("TicketInfo = %+v/%v, want the position untouched by rejected advances", stored, ok)
	}
	if bus, ok := g.BusInfo("music"); !ok || bus.Envelope != 1000 {
		t.Fatalf("BusInfo = %+v/%v, want the starting envelope", bus, ok)
	}
}

func TestSettlePinsTargetEnvelopeAndChargesBudget(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	ticket := startFade(t, g, "music", 800, 200, 400, 90)
	runFade(t, g, ticket.TicketID, 400)
	receipt := closeFade(t, g, ticket.TicketID)
	if receipt.Envelope != 200 || receipt.Remaining != 0 || !receipt.Ticket.Settled {
		t.Fatalf("Settle = %+v, want the target envelope pinned", receipt)
	}
	if budget := g.Budget(); budget.Used != 600 || budget.Remaining != 400 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want six hundred envelope used", budget)
	}
	bus, ok := g.BusInfo("music")
	if !ok || bus.Envelope != 200 || bus.Tickets != 0 || bus.Settled != 1 {
		t.Fatalf("BusInfo = %+v/%v, want the settled target envelope", bus, ok)
	}
	if stored, ok := g.TicketInfo(ticket.TicketID); !ok || !stored.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the settled ticket", stored, ok)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settlement with comparisons", stats)
	}
}

func TestSettleRejectsUnfinishedAndReplay(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	ticket := startFade(t, g, "music", 600, 100, 200, 90)
	runFade(t, g, ticket.TicketID, 120)
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrWindowOpen) {
		t.Fatalf("settlement of an unfinished window = %v, want ErrWindowOpen", err)
	}
	if _, err := g.Settle("ghost#9"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	runFade(t, g, ticket.TicketID, 80)
	if _, err := g.Settle(ticket.TicketID); err != nil {
		t.Fatalf("finishing settlement: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := g.Budget(); budget.Used != 500 || budget.Remaining != 500 {
		t.Fatalf("Budget = %+v, want five hundred used after rejected retries", budget)
	}
}

// Expiry and rotation scenarios: deadlines release envelopes and a new
// generation drops the old bus table.
func TestExpireDropsFadeTicketsAtDeadline(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	short := startFade(t, g, "short", 700, 400, 600, 40)
	long := startFade(t, g, "long", 500, 100, 900, 90)
	report := g.Expire(60)
	if report.Now != 60 || report.Tickets != 1 || report.Buses != 1 || report.Released != 300 {
		t.Fatalf("Expire = %+v, want one ticket with three hundred envelope released", report)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released envelope back", budget)
	}
	if buses := g.ListBuses(); len(buses) != 1 || buses[0].BusID != "long" {
		t.Fatalf("ListBuses = %+v, want the bus with a live ticket", buses)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateInvalidatesPreviousGeneration(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	ticket := startFade(t, g, "music", 800, 200, 400, 90)
	runFade(t, g, ticket.TicketID, 400)
	closeFade(t, g, ticket.TicketID)
	report := g.Rotate(120)
	if report.Generation != 2 || report.Buses != 1 || report.Tickets != 1 || report.Released != 600 {
		t.Fatalf("Rotate = %+v, want generation two with one flushed bus", report)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Buses != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := startFade(t, g, "music", 900, 100, 300, 60)
	if fresh.Generation != 2 || fresh.TicketID != "music#1" {
		t.Fatalf("Admit after rotation = %+v, want the first ticket of generation two", fresh)
	}
}

// Freeze scenarios: a frozen gate keeps the current envelope and rejects every
// change until it is thawed.
func TestFreezeThawStopsFadeChanges(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	ticket := startFade(t, g, "music", 1000, 0, 1000, 120)
	runFade(t, g, ticket.TicketID, 250)
	frozen, err := g.FreezeState("cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "cutscene" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if _, err := g.Admit("sfx", 500, 100, 200, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Advance(ticket.TicketID, 100); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("advance on a frozen gate = %v, want ErrFrozen", err)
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
	runFade(t, g, ticket.TicketID, 750)
	if receipt := closeFade(t, g, ticket.TicketID); receipt.Envelope != 0 {
		t.Fatalf("Settle after thaw = %+v, want the envelope at zero", receipt)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous envelopes untouched.
func TestSnapshotRestoreKeepsFadeState(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	settled := startFade(t, g, "music", 800, 200, 400, 90)
	runFade(t, g, settled.TicketID, 400)
	closeFade(t, g, settled.TicketID)
	live := startFade(t, g, "ambience", 500, 100, 200, 120)
	runFade(t, g, live.TicketID, 100)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewAudioFadeGate(impl.FadePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != fadePolicy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, fadePolicy())
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 600 || budget.Remaining != 400 || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want six hundred used", budget)
	}
	bus, ok := target.BusInfo("ambience")
	if !ok || bus.Envelope != 300 || bus.Tickets != 1 {
		t.Fatalf("BusInfo after restore = %+v/%v, want the mid-fade envelope", bus, ok)
	}
	stored, ok := target.TicketInfo(live.TicketID)
	if !ok || stored.Position != 100 || stored.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the live ticket at position one hundred", stored, ok)
	}
	runFade(t, target, live.TicketID, 100)
	if receipt := closeFade(t, target, live.TicketID); receipt.Envelope != 100 {
		t.Fatalf("Settle after restore = %+v, want the target envelope", receipt)
	}
	if budget := target.Budget(); budget.Used != 1000 || budget.Remaining != 0 {
		t.Fatalf("Budget after restoring settlement = %+v, want the full budget used", budget)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	ticket := startFade(t, g, "music", 900, 100, 400, 90)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewAudioFadeGate(fadePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-fade-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous envelopes", i, budget)
		}
		if stored, ok := target.TicketInfo(ticket.TicketID); !ok || stored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, stored, ok)
		}
	}
}

// Concurrency scenarios use distinct bus keys and distinct tickets; the same
// key is exercised only by the sequential admission tests.
func TestConcurrentDistinctBusesAdvanceIndependently(t *testing.T) {
	g := impl.NewAudioFadeGate(fadePolicy())
	const workers = 8
	for i := 0; i < workers; i++ {
		startFade(t, g, fmt.Sprintf("bus-%02d", i), 1000, 0, 400, 120)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Advance(fmt.Sprintf("bus-%02d#1", n), 200)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Advance: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		bus, ok := g.BusInfo(fmt.Sprintf("bus-%02d", i))
		if !ok || bus.Envelope != 500 {
			t.Fatalf("bus %d envelope = %+v/%v, want 500", i, bus, ok)
		}
	}
	if budget := g.Budget(); budget.Tickets != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, workers)
	}
}

// Wide scale: advance and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideFadeGateMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 16
	for _, total := range []int{60000, 120000} {
		policy := impl.FadePolicy{
			MaxBuses:       total,
			MaxTickets:     total,
			MaxPerBus:      1,
			EnvelopeBudget: total * 1000,
			MaxEnvelope:    1000,
			MaxSamples:     1 << 20,
			MaxDeadline:    1 << 30,
			MaxCompares:    maxCompare,
		}
		g := impl.NewAudioFadeGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			busID := fmt.Sprintf("bus-%07d", i)
			if _, err := g.Admit(busID, 1000, 200, 1000, 1<<30); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, busID, err)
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
			ticketID := fmt.Sprintf("bus-%07d#1", i)
			start := time.Now()
			receipt, err := g.Advance(ticketID, 1000)
			settled, err := g.Settle(ticketID)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: settle probe %q: %v", total, ticketID, err)
			}
			if receipt.Compared <= 0 || receipt.Compared > maxCompare {
				t.Fatalf("%d tickets: advance compared %d records, want 1..%d", total, receipt.Compared, maxCompare)
			}
			if settled.Envelope != 200 {
				t.Fatalf("%d tickets: settled envelope = %d, want 200", total, settled.Envelope)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 200*time.Microsecond {
			t.Fatalf("%d tickets p99 advance plus settle = %v, want at most 200us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
