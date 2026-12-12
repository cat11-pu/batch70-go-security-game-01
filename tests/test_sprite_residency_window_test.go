package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-sprite-residency-window"
)

func residencyPolicy() impl.ResidencyPolicy {
	return impl.ResidencyPolicy{
		MaxAtlases:    8,
		MaxTickets:    16,
		MaxPerAtlas:   1,
		VRAMBudget:    64 << 20,
		MaxPages:      4096,
		MaxFrames:     600,
		CompareBudget: 48,
	}
}

func holdAtlas(t *testing.T, w *impl.SpriteResidencyWindow, atlasID string, pages, bytes, deadline int) impl.ResidencyTicket {
	t.Helper()
	ticket, err := w.Admit(atlasID, pages, bytes, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", atlasID, pages, bytes, deadline, err)
	}
	return ticket
}

func loadAtlas(t *testing.T, w *impl.SpriteResidencyWindow, ticketID string) impl.ResidencyReceipt {
	t.Helper()
	receipt, err := w.Settle(ticketID)
	if err != nil {
		t.Fatalf("Settle(%q): %v", ticketID, err)
	}
	return receipt
}

// Policy scenarios: a replacement is adopted whole and malformed bounds keep
// the previous policy in force.
func TestApplyPolicyAdoptsResidencyBounds(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	next := impl.ResidencyPolicy{
		MaxAtlases:    12,
		MaxTickets:    24,
		MaxPerAtlas:   2,
		VRAMBudget:    96 << 20,
		MaxPages:      8192,
		MaxFrames:     900,
		CompareBudget: 64,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	cases := []impl.ResidencyPolicy{
		{MaxAtlases: 0, MaxTickets: 16, MaxPerAtlas: 1, VRAMBudget: 64 << 20, MaxPages: 4096, MaxFrames: 600, CompareBudget: 48},
		{MaxAtlases: 8, MaxTickets: 0, MaxPerAtlas: 1, VRAMBudget: 64 << 20, MaxPages: 4096, MaxFrames: 600, CompareBudget: 48},
		{MaxAtlases: 8, MaxTickets: 16, MaxPerAtlas: 0, VRAMBudget: 64 << 20, MaxPages: 4096, MaxFrames: 600, CompareBudget: 48},
		{MaxAtlases: 8, MaxTickets: 16, MaxPerAtlas: 1, VRAMBudget: 0, MaxPages: 4096, MaxFrames: 600, CompareBudget: 48},
		{MaxAtlases: 8, MaxTickets: 16, MaxPerAtlas: 1, VRAMBudget: 64 << 20, MaxPages: 0, MaxFrames: 600, CompareBudget: 48},
		{MaxAtlases: 8, MaxTickets: 16, MaxPerAtlas: 1, VRAMBudget: 64 << 20, MaxPages: 4096, MaxFrames: 0, CompareBudget: 48},
		{MaxAtlases: 8, MaxTickets: 16, MaxPerAtlas: 1, VRAMBudget: 64 << 20, MaxPages: 4096, MaxFrames: 600, CompareBudget: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != residencyPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// Admission scenarios: one ticket per atlas, range checks, and batched
// admission.
func TestAdmitIssuesResidencyTicket(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	ticket := holdAtlas(t, w, "hero", 12, 3<<20, 90)
	if ticket.TicketID != "hero#1" || ticket.AtlasID != "hero" || ticket.Pages != 12 || ticket.Bytes != 3<<20 {
		t.Fatalf("Admit = %+v, want a twelve page hero ticket", ticket)
	}
	if ticket.Frame != 1 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh ticket at generation one", ticket)
	}
	atlas, ok := w.AtlasInfo("hero")
	if !ok || atlas.Pages != 0 || atlas.Tickets != 1 || atlas.Resident != 0 || atlas.Generation != 1 || atlas.Frozen {
		t.Fatalf("AtlasInfo = %+v/%v, want a reserved but not yet resident atlas", atlas, ok)
	}
	budget := w.Budget()
	if budget.Limit != 64<<20 || budget.Used != 0 || budget.Remaining != 64<<20 || budget.Atlases != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want an untouched vram budget", budget)
	}
	if w.AtlasCount() != 1 || w.TicketCount() != 1 {
		t.Fatalf("AtlasCount/TicketCount = %d/%d, want 1/1", w.AtlasCount(), w.TicketCount())
	}
	if pending, err := w.PendingPages("hero"); err != nil || len(pending) != 1 {
		t.Fatalf("PendingPages = %+v/%v, want the live ticket", pending, err)
	}
	if settled, err := w.SettledPages("hero"); err != nil || len(settled) != 0 {
		t.Fatalf("SettledPages = %+v/%v, want none", settled, err)
	}
	if resident, ok := w.ResidentBytes("hero"); !ok || resident != 0 {
		t.Fatalf("ResidentBytes = %d/%v, want zero before settlement", resident, ok)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Atlases != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateAtlasAndBadRanges(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	holdAtlas(t, w, "hero", 8, 2<<20, 60)
	if _, err := w.Admit("hero", 4, 1<<20, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same atlas = %v, want ErrTicketCap", err)
	}
	if _, err := w.Admit("props", 0, 1<<20, 60); !errors.Is(err, impl.ErrPageRange) {
		t.Fatalf("zero pages = %v, want ErrPageRange", err)
	}
	if _, err := w.Admit("props", 4097, 1<<20, 60); !errors.Is(err, impl.ErrPageRange) {
		t.Fatalf("pages over the policy ceiling = %v, want ErrPageRange", err)
	}
	if _, err := w.Admit("props", 4, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero bytes = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("props", 4, 1<<20, 0); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrFrameRange", err)
	}
	if _, err := w.Admit("props", 4, 1<<20, 601); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("deadline over the policy window = %v, want ErrFrameRange", err)
	}
	if _, err := w.Admit("", 4, 1<<20, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty atlas identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("props", 4, 1<<20, 60); err != nil {
		t.Fatalf("valid admission after the rejected probes: %v", err)
	}
	if atlas, ok := w.AtlasInfo("props"); !ok || atlas.Tickets != 1 {
		t.Fatalf("AtlasInfo(props) = %+v/%v, want the atlas admitted by the probe", atlas, ok)
	}
	if atlas, ok := w.AtlasInfo("ghost"); ok || atlas.Tickets != 0 {
		t.Fatalf("AtlasInfo(ghost) = %+v/%v, want no atlas", atlas, ok)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 7 {
		t.Fatalf("Stats = %+v, want two admissions and seven rejections", stats)
	}
}

func TestAdmitBatchHonoursPerAtlasCeiling(t *testing.T) {
	policy := residencyPolicy()
	policy.MaxPerAtlas = 3
	policy.MaxTickets = 8
	w := impl.NewSpriteResidencyWindow(policy)
	batch, err := w.AdmitBatch("sky", 3, 8, 1<<20, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.AtlasID != "sky" || ticket.Pages != 8 || ticket.Bytes != 1<<20 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live sky ticket", i, ticket)
		}
	}
	if _, err := w.AdmitBatch("sky", 1, 8, 1<<20, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-atlas ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitBatch("sky", 0, 8, 1<<20, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if atlas, ok := w.AtlasInfo("sky"); !ok || atlas.Tickets != 3 {
		t.Fatalf("AtlasInfo = %+v/%v, want three live tickets", atlas, ok)
	}
	if pages, err := w.PagesFor("sky"); err != nil || len(pages) != 3 {
		t.Fatalf("PagesFor = %+v/%v, want three tickets", pages, err)
	}
}

// Residency scenarios: settlement makes pages resident, renewal keeps the
// deadline, and replay or an over-budget settlement leaves the table alone.
func TestSettleMakesPagesResidentAndChargesVRAM(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	ticket := holdAtlas(t, w, "hero", 12, 3<<20, 90)
	receipt := loadAtlas(t, w, ticket.TicketID)
	if receipt.Resident != 3<<20 || receipt.Remaining != 64<<20-(3<<20) || !receipt.Ticket.Settled {
		t.Fatalf("Settle = %+v, want three mebibytes resident", receipt)
	}
	if receipt.Compared <= 0 || receipt.Compared > 48 {
		t.Fatalf("Settle compared %d records, want 1..48", receipt.Compared)
	}
	if budget := w.Budget(); budget.Used != 3<<20 || budget.Remaining != 64<<20-(3<<20) || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want three mebibytes used", budget)
	}
	atlas, ok := w.AtlasInfo("hero")
	if !ok || atlas.Pages != 12 || atlas.Resident != 3<<20 || atlas.Tickets != 0 || atlas.Settled != 1 {
		t.Fatalf("AtlasInfo = %+v/%v, want twelve resident pages", atlas, ok)
	}
	if resident, ok := w.ResidentBytes("hero"); !ok || resident != 3<<20 {
		t.Fatalf("ResidentBytes = %d/%v, want three mebibytes", resident, ok)
	}
	if settled, err := w.SettledPages("hero"); err != nil || len(settled) != 1 || !settled[0].Settled {
		t.Fatalf("SettledPages = %+v/%v, want the settled ticket", settled, err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settlement with comparisons", stats)
	}
}

func TestSettleRejectsReplayMissingAndOverBudget(t *testing.T) {
	policy := residencyPolicy()
	policy.VRAMBudget = 4 << 20
	w := impl.NewSpriteResidencyWindow(policy)
	hero := holdAtlas(t, w, "hero", 12, 3<<20, 90)
	loadAtlas(t, w, hero.TicketID)
	villain := holdAtlas(t, w, "villain", 8, 3<<20, 90)
	if _, err := w.Settle(villain.TicketID); !errors.Is(err, impl.ErrVRAMExhausted) {
		t.Fatalf("settlement over the vram budget = %v, want ErrVRAMExhausted", err)
	}
	if budget := w.Budget(); budget.Used != 3<<20 || budget.Remaining != 1<<20 {
		t.Fatalf("Budget = %+v, want the rejected settlement to leave the budget alone", budget)
	}
	if pending, err := w.PendingPages("villain"); err != nil || len(pending) != 1 {
		t.Fatalf("PendingPages = %+v/%v, want the rejected ticket still pending", pending, err)
	}
	if _, err := w.Settle(hero.TicketID); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle("ghost#9"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want one settlement and three rejections", stats)
	}
}

func TestRenewWindowMovesDeadline(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	ticket := holdAtlas(t, w, "hero", 6, 1<<20, 90)
	renewed, err := w.RenewWindow(ticket.TicketID, 180)
	if err != nil {
		t.Fatalf("RenewWindow: %v", err)
	}
	if renewed.Deadline != 180 || renewed.TicketID != ticket.TicketID || renewed.Settled {
		t.Fatalf("RenewWindow = %+v, want the deadline moved to 180", renewed)
	}
	if _, err := w.RenewWindow(ticket.TicketID, 601); !errors.Is(err, impl.ErrFrameRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrFrameRange", err)
	}
	if _, err := w.RenewWindow(ticket.TicketID, 90); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("renewal to the current deadline = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.RenewWindow("ghost#1", 180); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if stored, ok := w.PageInfo(ticket.TicketID); !ok || stored.Deadline != 180 {
		t.Fatalf("PageInfo = %+v/%v, want the renewed deadline", stored, ok)
	}
	if stats := w.Stats(); stats.Renewals != 1 {
		t.Fatalf("Stats = %+v, want one renewal", stats)
	}
}

func TestReleaseCancelsResidency(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	ticket := holdAtlas(t, w, "hero", 16, 4<<20, 90)
	released, err := w.Release(ticket.TicketID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Pages != 16 || released.Settled {
		t.Fatalf("Release = %+v, want the cancelled ticket", released)
	}
	if _, ok := w.PageInfo(ticket.TicketID); ok {
		t.Fatalf("PageInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if atlas, ok := w.AtlasInfo("hero"); ok || atlas.Tickets != 0 {
		t.Fatalf("AtlasInfo after release = %+v/%v, want no atlas", atlas, ok)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Tickets != 0 || budget.Atlases != 0 {
		t.Fatalf("Budget = %+v, want the release to return the pages", budget)
	}
	if _, err := w.Release(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
	if _, err := w.PendingPages("hero"); !errors.Is(err, impl.ErrAtlasMissing) {
		t.Fatalf("PendingPages on a released atlas = %v, want ErrAtlasMissing", err)
	}
}

// Expiry and rotation scenarios: deadlines unload pages and a new generation
// drops the old atlas table.
func TestExpireUnloadsPagesAtDeadline(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	short := holdAtlas(t, w, "short", 10, 4<<20, 40)
	long := holdAtlas(t, w, "long", 20, 1<<20, 90)
	report := w.Expire(60)
	if report.Now != 60 || report.Tickets != 1 || report.Atlases != 1 || report.Released != 4<<20 {
		t.Fatalf("Expire = %+v, want one atlas with four mebibytes released", report)
	}
	if _, ok := w.PageInfo(short.TicketID); ok {
		t.Fatalf("PageInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.PageInfo(long.TicketID); !ok {
		t.Fatalf("PageInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 64<<20 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released pages back", budget)
	}
	if atlases := w.ListAtlases(); len(atlases) != 1 || atlases[0].AtlasID != "long" {
		t.Fatalf("ListAtlases = %+v, want the atlas with a live ticket", atlases)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGeneration(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	ticket := holdAtlas(t, w, "hero", 12, 3<<20, 90)
	loadAtlas(t, w, ticket.TicketID)
	report := w.Rotate(120)
	if report.Generation != 2 || report.Atlases != 1 || report.Tickets != 1 || report.Released != 3<<20 {
		t.Fatalf("Rotate = %+v, want generation two with one flushed atlas", report)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 64<<20 || budget.Atlases != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := holdAtlas(t, w, "hero", 4, 1<<20, 60)
	if fresh.Generation != 2 || fresh.TicketID != "hero#1" {
		t.Fatalf("Admit after rotation = %+v, want the first ticket of generation two", fresh)
	}
}

// Freeze scenarios: a frozen window keeps resident pages and rejects every
// change until it is thawed.
func TestFreezeThawKeepsResidency(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	settled := holdAtlas(t, w, "hero", 12, 3<<20, 90)
	loadAtlas(t, w, settled.TicketID)
	live := holdAtlas(t, w, "villain", 4, 1<<20, 120)
	frozen, err := w.FreezeState("level-load")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "level-load" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window at generation one", frozen)
	}
	if _, err := w.Admit("props", 2, 1<<19, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle(live.TicketID); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.RenewWindow(live.TicketID, 300); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen window = %v, want ErrFrozen", err)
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
	if receipt := loadAtlas(t, w, live.TicketID); receipt.Resident != 1<<20 {
		t.Fatalf("Settle after thaw = %+v, want one mebibyte resident", receipt)
	}
	if resident, ok := w.ResidentBytes("hero"); !ok || resident != 3<<20 {
		t.Fatalf("ResidentBytes(hero) after thaw = %d/%v, want three mebibytes kept", resident, ok)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous page table untouched.
func TestSnapshotRestoreKeepsResidency(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	settled := holdAtlas(t, w, "hero", 12, 3<<20, 90)
	loadAtlas(t, w, settled.TicketID)
	live := holdAtlas(t, w, "villain", 4, 1<<20, 120)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewSpriteResidencyWindow(impl.ResidencyPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != residencyPolicy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, residencyPolicy())
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 3<<20 || budget.Remaining != 64<<20-(3<<20) || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want three mebibytes used", budget)
	}
	atlas, ok := target.AtlasInfo("villain")
	if !ok || atlas.Tickets != 1 || atlas.Resident != 0 {
		t.Fatalf("AtlasInfo after restore = %+v/%v, want the live reservation", atlas, ok)
	}
	stored, ok := target.PageInfo(live.TicketID)
	if !ok || stored.Settled || stored.Pages != 4 {
		t.Fatalf("PageInfo after restore = %+v/%v, want the live ticket", stored, ok)
	}
	if receipt := loadAtlas(t, target, live.TicketID); receipt.Resident != 1<<20 {
		t.Fatalf("Settle after restore = %+v, want one mebibyte resident", receipt)
	}
	if budget := target.Budget(); budget.Used != 4<<20 || budget.Remaining != 60<<20 {
		t.Fatalf("Budget after restoring settlement = %+v, want four mebibytes used", budget)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	ticket := holdAtlas(t, w, "hero", 12, 3<<20, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewSpriteResidencyWindow(residencyPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-residency-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous page table", i, budget)
		}
		if stored, ok := target.PageInfo(ticket.TicketID); !ok || stored.Settled {
			t.Fatalf("PageInfo after rejected payload %d = %+v/%v, want the live ticket", i, stored, ok)
		}
	}
}

func TestListAtlasesOrdersAtlasIDs(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	holdAtlas(t, w, "ridge", 4, 1<<20, 60)
	holdAtlas(t, w, "valley", 6, 1<<20, 60)
	holdAtlas(t, w, "coast", 8, 1<<20, 60)
	list := w.ListAtlases()
	if len(list) != 3 {
		t.Fatalf("ListAtlases returned %d atlases, want 3", len(list))
	}
	want := []string{"coast", "ridge", "valley"}
	for i, id := range want {
		if list[i].AtlasID != id {
			t.Fatalf("ListAtlases[%d] = %q, want %q", i, list[i].AtlasID, id)
		}
	}
	if got := w.AtlasCount(); got != 3 {
		t.Fatalf("AtlasCount = %d, want 3", got)
	}
	if got := w.TicketCount(); got != 3 {
		t.Fatalf("TicketCount = %d, want 3", got)
	}
	used, limit := w.CompareBudget()
	if used != 0 || limit != 48 {
		t.Fatalf("CompareBudget = %d/%d, want 0/48 before any settlement", used, limit)
	}
	if w.Frozen() {
		t.Fatal("Frozen reported a running window")
	}
	if _, ok := w.AtlasInfo("ghost"); ok {
		t.Fatal("AtlasInfo reported an unknown atlas")
	}
}

// Concurrency scenarios use distinct atlas keys and distinct tickets; the same
// key is exercised only by the sequential admission tests.
func TestConcurrentDistinctAtlasesResideIndependently(t *testing.T) {
	w := impl.NewSpriteResidencyWindow(residencyPolicy())
	const workers = 8
	for i := 0; i < workers; i++ {
		holdAtlas(t, w, fmt.Sprintf("atlas-%02d", i), 4, 1<<20, 120)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Settle(fmt.Sprintf("atlas-%02d#1", n))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Settle: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		resident, ok := w.ResidentBytes(fmt.Sprintf("atlas-%02d", i))
		if !ok || resident != 1<<20 {
			t.Fatalf("atlas %d resident = %d/%v, want one mebibyte", i, resident, ok)
		}
	}
	if budget := w.Budget(); budget.Used != workers<<20 || budget.Remaining != 64<<20-workers<<20 {
		t.Fatalf("Budget = %+v, want %d mebibytes used", budget, workers)
	}
	if stats := w.Stats(); stats.Settled != workers {
		t.Fatalf("Stats = %+v, want %d settled tickets", stats, workers)
	}
}

// Wide scale: settlement must stay inside the p99, memory and comparison
// budgets at both target sizes.
func TestWideResidencyMeetsMemoryAndLatencyBudget(t *testing.T) {
	const maxCompare = 48
	for _, total := range []int{40000, 80000} {
		policy := impl.ResidencyPolicy{
			MaxAtlases:    total,
			MaxTickets:    total,
			MaxPerAtlas:   1,
			VRAMBudget:    total * 32 << 10,
			MaxPages:      4096,
			MaxFrames:     1 << 30,
			CompareBudget: maxCompare,
		}
		w := impl.NewSpriteResidencyWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			atlasID := fmt.Sprintf("atlas-%07d", i)
			if _, err := w.Admit(atlasID, 4, 16<<10, 1<<30); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, atlasID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 128<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 128 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("atlas-%07d#1", i)
			start := time.Now()
			receipt, err := w.Settle(ticketID)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, ticketID, err)
			}
			if receipt.Resident != 16<<10 {
				t.Fatalf("%d tickets: resident bytes = %d, want 16384", total, receipt.Resident)
			}
			if receipt.Compared <= 0 || receipt.Compared > maxCompare {
				t.Fatalf("%d tickets: settlement compared %d records, want 1..%d", total, receipt.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 250*time.Microsecond {
			t.Fatalf("%d tickets p99 settlement = %v, want at most 250us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
