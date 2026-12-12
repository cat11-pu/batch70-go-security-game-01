package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-caption-replay-gate"
)

func replayPolicy() impl.ReplayPolicy {
	return impl.ReplayPolicy{
		MaxParagraphs:   8,
		MaxTickets:      16,
		MaxPerParagraph: 1,
		ReplayBudget:    1000,
		MaxCues:         4096,
		MaxDeadline:     600,
		CompareBudget:   12,
	}
}

func queueReplay(t *testing.T, g *impl.CaptionReplayGate, paragraphID string, first, last, deadline int) impl.ReplayTicket {
	t.Helper()
	ticket, err := g.Admit(paragraphID, first, last, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", paragraphID, first, last, deadline, err)
	}
	return ticket
}

func readReplay(t *testing.T, g *impl.CaptionReplayGate, ticketID string, cues int) impl.ReplayReceipt {
	t.Helper()
	receipt, err := g.Settle(ticketID, cues)
	if err != nil {
		t.Fatalf("Settle(%q,%d): %v", ticketID, cues, err)
	}
	return receipt
}

// Policy scenarios: a replacement is adopted whole and malformed bounds keep
// the previous policy in force.
func TestApplyPolicyAdoptsReplayBounds(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	next := impl.ReplayPolicy{
		MaxParagraphs:   12,
		MaxTickets:      24,
		MaxPerParagraph: 2,
		ReplayBudget:    1500,
		MaxCues:         8192,
		MaxDeadline:     900,
		CompareBudget:   24,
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
	g := impl.NewCaptionReplayGate(replayPolicy())
	cases := []impl.ReplayPolicy{
		{MaxParagraphs: 0, MaxTickets: 16, MaxPerParagraph: 1, ReplayBudget: 1000, MaxCues: 4096, MaxDeadline: 600, CompareBudget: 12},
		{MaxParagraphs: 8, MaxTickets: 0, MaxPerParagraph: 1, ReplayBudget: 1000, MaxCues: 4096, MaxDeadline: 600, CompareBudget: 12},
		{MaxParagraphs: 8, MaxTickets: 16, MaxPerParagraph: 0, ReplayBudget: 1000, MaxCues: 4096, MaxDeadline: 600, CompareBudget: 12},
		{MaxParagraphs: 8, MaxTickets: 16, MaxPerParagraph: 1, ReplayBudget: 0, MaxCues: 4096, MaxDeadline: 600, CompareBudget: 12},
		{MaxParagraphs: 8, MaxTickets: 16, MaxPerParagraph: 1, ReplayBudget: 1000, MaxCues: 0, MaxDeadline: 600, CompareBudget: 12},
		{MaxParagraphs: 8, MaxTickets: 16, MaxPerParagraph: 1, ReplayBudget: 1000, MaxCues: 4096, MaxDeadline: 0, CompareBudget: 12},
		{MaxParagraphs: 8, MaxTickets: 16, MaxPerParagraph: 1, ReplayBudget: 1000, MaxCues: 4096, MaxDeadline: 600, CompareBudget: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != replayPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// Admission scenarios: one ticket per paragraph, cue range checks, and ranged
// admission.
func TestAdmitIssuesReplayTicket(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	ticket := queueReplay(t, g, "intro", 10, 19, 90)
	if ticket.TicketID != "intro#1" || ticket.ParagraphID != "intro" || ticket.First != 10 || ticket.Last != 19 {
		t.Fatalf("Admit = %+v, want one intro replay over cues ten to nineteen", ticket)
	}
	if ticket.Read != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh ticket at generation one", ticket)
	}
	paragraph, ok := g.ParagraphInfo("intro")
	if !ok || paragraph.Tickets != 1 || paragraph.Settled != 0 || paragraph.Cursor != 0 || paragraph.First != 10 || paragraph.Last != 19 {
		t.Fatalf("ParagraphInfo = %+v/%v, want one live replay ticket and a zero cursor", paragraph, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Paragraphs != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want an untouched replay budget", budget)
	}
	if pending, err := g.PendingReplays("intro"); err != nil || len(pending) != 1 {
		t.Fatalf("PendingReplays = %+v/%v, want the live ticket", pending, err)
	}
	if settled, err := g.SettledReplays("intro"); err != nil || len(settled) != 0 {
		t.Fatalf("SettledReplays = %+v/%v, want none", settled, err)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Paragraphs != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateParagraphAndBadRanges(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	queueReplay(t, g, "intro", 0, 9, 60)
	if _, err := g.Admit("intro", 0, 9, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same paragraph = %v, want ErrTicketCap", err)
	}
	if _, err := g.Admit("outro", -1, 9, 60); !errors.Is(err, impl.ErrCueWindow) {
		t.Fatalf("negative first cue = %v, want ErrCueWindow", err)
	}
	if _, err := g.Admit("outro", 9, 4, 60); !errors.Is(err, impl.ErrCueWindow) {
		t.Fatalf("last cue before the first cue = %v, want ErrCueWindow", err)
	}
	if _, err := g.Admit("outro", 0, 4096, 60); !errors.Is(err, impl.ErrCueWindow) {
		t.Fatalf("cue span over the policy ceiling = %v, want ErrCueWindow", err)
	}
	if _, err := g.Admit("outro", 0, 9, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("outro", 0, 9, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline over the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("", 0, 9, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty paragraph identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("outro", 0, 9, 60); err != nil {
		t.Fatalf("valid admission after the rejected probes: %v", err)
	}
	if paragraph, ok := g.ParagraphInfo("outro"); !ok || paragraph.Tickets != 1 {
		t.Fatalf("ParagraphInfo(outro) = %+v/%v, want the paragraph admitted by the probe", paragraph, ok)
	}
	if paragraph, ok := g.ParagraphInfo("ghost"); ok || paragraph.Tickets != 0 {
		t.Fatalf("ParagraphInfo(ghost) = %+v/%v, want no paragraph", paragraph, ok)
	}
	if stats := g.Stats(); stats.Admitted != 2 || stats.Rejected != 7 {
		t.Fatalf("Stats = %+v, want two admissions and seven rejections", stats)
	}
}

func TestAdmitRangeHonoursPerParagraphCeiling(t *testing.T) {
	policy := replayPolicy()
	policy.MaxPerParagraph = 3
	policy.MaxTickets = 8
	g := impl.NewCaptionReplayGate(policy)
	group, err := g.AdmitRange("montage", 3, 0, 9, 120)
	if err != nil {
		t.Fatalf("AdmitRange: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitRange returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.ParagraphID != "montage" || ticket.First != 0 || ticket.Last != 9 || ticket.Settled {
			t.Fatalf("AdmitRange ticket %d = %+v, want a live montage ticket", i, ticket)
		}
	}
	if _, err := g.AdmitRange("montage", 1, 0, 9, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("range over the per-paragraph ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitRange("montage", 0, 0, 9, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty range = %v, want ErrInvalidArgument", err)
	}
	if paragraph, ok := g.ParagraphInfo("montage"); !ok || paragraph.Tickets != 3 {
		t.Fatalf("ParagraphInfo = %+v/%v, want three live tickets", paragraph, ok)
	}
	if pending, err := g.PendingReplays("montage"); err != nil || len(pending) != 3 {
		t.Fatalf("PendingReplays = %+v/%v, want three tickets", pending, err)
	}
}

// Replay scenarios: settlement moves the cursor, charges the read cues, and
// replay or overread leaves the budget alone.
func TestSettleAdvancesCursorAndChargesReplayBudget(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	ticket := queueReplay(t, g, "intro", 0, 9, 90)
	first := readReplay(t, g, ticket.TicketID, 4)
	if first.Cursor != 4 || first.Remaining != 6 || first.Ticket.Read != 4 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want four cues read and six left", first)
	}
	if first.Compared <= 0 || first.Compared > 12 {
		t.Fatalf("Settle compared %d records, want 1..12", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 4 || budget.Remaining != 996 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want four cues used", budget)
	}
	second := readReplay(t, g, ticket.TicketID, 6)
	if second.Cursor != 10 || second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the cue span fully read", second)
	}
	if budget := g.Budget(); budget.Used != 10 || budget.Remaining != 990 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want ten cues used", budget)
	}
	paragraph, ok := g.ParagraphInfo("intro")
	if !ok || paragraph.Cursor != 10 || paragraph.Tickets != 0 || paragraph.Settled != 1 {
		t.Fatalf("ParagraphInfo = %+v/%v, want a completed replay", paragraph, ok)
	}
	if settled, err := g.SettledReplays("intro"); err != nil || len(settled) != 1 {
		t.Fatalf("SettledReplays = %+v/%v, want the settled ticket", settled, err)
	}
	if stats := g.Stats(); stats.Replays != 2 || stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want two replay reads and one settled ticket", stats)
	}
}

func TestSettleRejectsOverreadReplayAndMissing(t *testing.T) {
	policy := replayPolicy()
	g := impl.NewCaptionReplayGate(policy)
	intro := queueReplay(t, g, "intro", 0, 9, 90)
	readReplay(t, g, intro.TicketID, 10)
	outro := queueReplay(t, g, "outro", 0, 9, 90)
	if _, err := g.Settle(outro.TicketID, 11); !errors.Is(err, impl.ErrOverread) {
		t.Fatalf("read past the cue span = %v, want ErrOverread", err)
	}
	if _, err := g.Settle(outro.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero cue read = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(intro.TicketID, 1); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := g.Settle("ghost#9", 1); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if budget := g.Budget(); budget.Used != 10 || budget.Remaining != 990 {
		t.Fatalf("Budget = %+v, want ten cues used after rejected retries", budget)
	}
	if stats := g.Stats(); stats.Rejected != 4 {
		t.Fatalf("Stats = %+v, want four rejections", stats)
	}

	tight := replayPolicy()
	tight.ReplayBudget = 12
	limited := impl.NewCaptionReplayGate(tight)
	first := queueReplay(t, limited, "intro", 0, 9, 90)
	readReplay(t, limited, first.TicketID, 10)
	second := queueReplay(t, limited, "outro", 0, 9, 90)
	if _, err := limited.Settle(second.TicketID, 5); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the replay budget = %v, want ErrBudgetExhausted", err)
	}
	if stored, ok := limited.ReplayInfo(second.TicketID); !ok || stored.Read != 0 {
		t.Fatalf("ReplayInfo = %+v/%v, want the rejected ticket unread", stored, ok)
	}
	if budget := limited.Budget(); budget.Used != 10 || budget.Remaining != 2 {
		t.Fatalf("Budget = %+v, want ten cues used and two left", budget)
	}
}

// Expiry and rotation scenarios: deadlines release unread cues and a new
// generation drops the old paragraph table.
func TestExpireDropsReplayTicketsAtDeadline(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	short := queueReplay(t, g, "short", 0, 9, 40)
	long := queueReplay(t, g, "long", 0, 4, 90)
	report := g.Expire(60)
	if report.Now != 60 || report.Tickets != 1 || report.Paragraphs != 1 || report.Released != 10 {
		t.Fatalf("Expire = %+v, want one paragraph with ten cues released", report)
	}
	if _, ok := g.ReplayInfo(short.TicketID); ok {
		t.Fatalf("ReplayInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.ReplayInfo(long.TicketID); !ok {
		t.Fatalf("ReplayInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released cues back", budget)
	}
	if paragraphs := g.ListParagraphs(); len(paragraphs) != 1 || paragraphs[0].ParagraphID != "long" {
		t.Fatalf("ListParagraphs = %+v, want the paragraph with a live ticket", paragraphs)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGeneration(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	ticket := queueReplay(t, g, "intro", 0, 9, 90)
	readReplay(t, g, ticket.TicketID, 10)
	report := g.Rotate(120)
	if report.Generation != 2 || report.Paragraphs != 1 || report.Tickets != 1 || report.Released != 10 {
		t.Fatalf("Rotate = %+v, want generation two with one flushed paragraph", report)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Paragraphs != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := queueReplay(t, g, "intro", 0, 9, 60)
	if fresh.Generation != 2 || fresh.TicketID != "intro#1" {
		t.Fatalf("Admit after rotation = %+v, want the first ticket of generation two", fresh)
	}
}

// Freeze scenarios: a frozen gate keeps the cursor and rejects every change
// until it is thawed.
func TestFreezeThawStopsReplay(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	ticket := queueReplay(t, g, "intro", 0, 9, 90)
	readReplay(t, g, ticket.TicketID, 4)
	frozen, err := g.FreezeState("pause-menu")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "pause-menu" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if _, err := g.Admit("outro", 0, 4, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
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
	if receipt := readReplay(t, g, ticket.TicketID, 6); receipt.Cursor != 10 {
		t.Fatalf("Settle after thaw = %+v, want the cursor at ten", receipt)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous cursors untouched.
func TestSnapshotRestoreKeepsReplayState(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	started := queueReplay(t, g, "intro", 0, 9, 90)
	readReplay(t, g, started.TicketID, 4)
	live := queueReplay(t, g, "outro", 5, 9, 120)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewCaptionReplayGate(impl.ReplayPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != replayPolicy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, replayPolicy())
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 4 || budget.Remaining != 996 || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want four cues used", budget)
	}
	paragraph, ok := target.ParagraphInfo("intro")
	if !ok || paragraph.Cursor != 4 || paragraph.Tickets != 1 {
		t.Fatalf("ParagraphInfo(intro) after restore = %+v/%v, want the cursor at four", paragraph, ok)
	}
	stored, ok := target.ReplayInfo(live.TicketID)
	if !ok || stored.Read != 0 || stored.Settled {
		t.Fatalf("ReplayInfo after restore = %+v/%v, want the live ticket", stored, ok)
	}
	if receipt := readReplay(t, target, live.TicketID, 5); receipt.Cursor != 5 {
		t.Fatalf("Settle after restore = %+v, want the outro cursor at five", receipt)
	}
	if budget := target.Budget(); budget.Used != 9 || budget.Remaining != 991 {
		t.Fatalf("Budget after restoring settlement = %+v, want nine cues used", budget)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	ticket := queueReplay(t, g, "intro", 0, 9, 90)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewCaptionReplayGate(replayPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-caption-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous cursors", i, budget)
		}
		if stored, ok := target.ReplayInfo(ticket.TicketID); !ok || stored.Settled {
			t.Fatalf("ReplayInfo after rejected payload %d = %+v/%v, want the live ticket", i, stored, ok)
		}
	}
}

func TestListParagraphsOrdersParagraphIDs(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	queueReplay(t, g, "zulu", 0, 4, 60)
	queueReplay(t, g, "alpha", 0, 4, 60)
	queueReplay(t, g, "mike", 0, 4, 60)
	list := g.ListParagraphs()
	if len(list) != 3 {
		t.Fatalf("ListParagraphs returned %d paragraphs, want 3", len(list))
	}
	want := []string{"alpha", "mike", "zulu"}
	for i, id := range want {
		if list[i].ParagraphID != id {
			t.Fatalf("ListParagraphs[%d] = %q, want %q", i, list[i].ParagraphID, id)
		}
	}
	used, limit := g.CompareBudget()
	if used != 0 || limit != 12 {
		t.Fatalf("CompareBudget = %d/%d, want 0/12 before any replay", used, limit)
	}
	if stats := g.Stats(); stats.Paragraphs != 3 || stats.Tickets != 3 {
		t.Fatalf("Stats = %+v, want three paragraphs and three tickets", stats)
	}
	if g.Frozen() {
		t.Fatal("Frozen reported a running gate")
	}
	if _, ok := g.ParagraphInfo("ghost"); ok {
		t.Fatal("ParagraphInfo reported an unknown paragraph")
	}
}

func TestReleaseCancelsReplayTicket(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	ticket := queueReplay(t, g, "intro", 0, 9, 90)
	released, err := g.Release(ticket.TicketID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Read != 0 || released.Settled {
		t.Fatalf("Release = %+v, want the cancelled ticket", released)
	}
	if _, ok := g.ReplayInfo(ticket.TicketID); ok {
		t.Fatalf("ReplayInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if paragraph, ok := g.ParagraphInfo("intro"); ok || paragraph.Tickets != 0 {
		t.Fatalf("ParagraphInfo after release = %+v/%v, want no paragraph", paragraph, ok)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Tickets != 0 || budget.Paragraphs != 0 {
		t.Fatalf("Budget = %+v, want the release to drop the reservation", budget)
	}
	if _, err := g.Release(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
	if _, err := g.PendingReplays("intro"); !errors.Is(err, impl.ErrParagraphMissing) {
		t.Fatalf("PendingReplays on a released paragraph = %v, want ErrParagraphMissing", err)
	}
}
