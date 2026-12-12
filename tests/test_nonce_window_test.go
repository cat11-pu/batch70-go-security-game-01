package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-nonce-window"
)

func noncePolicy() impl.NoncePolicy {
	return impl.NoncePolicy{
		MaxNonces:    8,
		MaxTickets:   16,
		WindowSpan:   120,
		WindowBudget: 1000,
		MaxSkew:      30,
		MaxCost:      200,
		MaxDeadline:  600,
		MaxCompares:  20,
	}
}

func admitNonce(t *testing.T, w *impl.NonceWindow, nonceID string, stamp, cost, deadline int) impl.TicketView {
	t.Helper()
	ticket, err := w.Admit(nonceID, stamp, cost, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", nonceID, stamp, cost, deadline, err)
	}
	return ticket
}

// Admission scenarios: the window pairs a nonce with a timestamp, one pair per
// key, group admission stays atomic and range checks leave no residue.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	next := impl.NoncePolicy{
		MaxNonces:    12,
		MaxTickets:   24,
		WindowSpan:   240,
		WindowBudget: 1500,
		MaxSkew:      60,
		MaxCost:      300,
		MaxDeadline:  900,
		MaxCompares:  28,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.NoncePolicy{
		{MaxNonces: 0, MaxTickets: 24, WindowSpan: 240, WindowBudget: 1500, MaxSkew: 60, MaxCost: 300, MaxDeadline: 900, MaxCompares: 28},
		{MaxNonces: 12, MaxTickets: 0, WindowSpan: 240, WindowBudget: 1500, MaxSkew: 60, MaxCost: 300, MaxDeadline: 900, MaxCompares: 28},
		{MaxNonces: 12, MaxTickets: 24, WindowSpan: 0, WindowBudget: 1500, MaxSkew: 60, MaxCost: 300, MaxDeadline: 900, MaxCompares: 28},
		{MaxNonces: 12, MaxTickets: 24, WindowSpan: 240, WindowBudget: 0, MaxSkew: 60, MaxCost: 300, MaxDeadline: 900, MaxCompares: 28},
		{MaxNonces: 12, MaxTickets: 24, WindowSpan: 240, WindowBudget: 1500, MaxSkew: -1, MaxCost: 300, MaxDeadline: 900, MaxCompares: 28},
		{MaxNonces: 12, MaxTickets: 24, WindowSpan: 240, WindowBudget: 1500, MaxSkew: 60, MaxCost: 0, MaxDeadline: 900, MaxCompares: 28},
		{MaxNonces: 12, MaxTickets: 24, WindowSpan: 240, WindowBudget: 1500, MaxSkew: 60, MaxCost: 300, MaxDeadline: 0, MaxCompares: 28},
		{MaxNonces: 12, MaxTickets: 24, WindowSpan: 240, WindowBudget: 1500, MaxSkew: 60, MaxCost: 300, MaxDeadline: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitPairsNonceWithTimestamp(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	ticket := admitNonce(t, w, "nonce-alpha", 10, 40, 90)
	if ticket.TicketID == "" || ticket.NonceID != "nonce-alpha" || ticket.Stamp != 10 {
		t.Fatalf("Admit = %+v, want a ticket bound to nonce-alpha at stamp 10", ticket)
	}
	if ticket.Cost != 40 || ticket.Consumed != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one ticket", ticket)
	}
	nonce, ok := w.NonceInfo("nonce-alpha")
	if !ok || nonce.Stamp != 10 || nonce.Cost != 40 || nonce.Tickets != 1 || nonce.Consumed != 0 || nonce.Generation != 1 {
		t.Fatalf("NonceInfo = %+v/%v, want one live nonce", nonce, ok)
	}
	if budget := w.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Nonces != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want an untouched window budget", budget)
	}
	if window := w.WindowInfo(); window.Generation != 1 || window.Span != 120 || window.Watermark != 0 || window.Nonces != 1 || window.Tickets != 1 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live nonce in a clean window", window)
	}
	if w.Pending() != 1 {
		t.Fatalf("Pending() = %d, want 1", w.Pending())
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Nonces != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted nonce", stats)
	}
}

func TestAdmitRejectsDuplicateNonceAndBadRanges(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	admitNonce(t, w, "nonce-a", 10, 40, 60)
	if _, err := w.Admit("nonce-a", 12, 40, 60); !errors.Is(err, impl.ErrNonceExists) {
		t.Fatalf("second pair for the same nonce = %v, want ErrNonceExists", err)
	}
	cases := []struct {
		nonceID  string
		stamp    int
		cost     int
		deadline int
		want     error
	}{
		{"", 10, 40, 60, impl.ErrInvalidArgument},
		{"nonce-b", -1, 40, 60, impl.ErrInvalidArgument},
		{"nonce-b", 10, 0, 60, impl.ErrInvalidArgument},
		{"nonce-b", 10, 201, 60, impl.ErrCostRange},
		{"nonce-b", 10, 40, 0, impl.ErrDeadlineRange},
		{"nonce-b", 10, 40, 601, impl.ErrDeadlineRange},
		{"nonce-b", 1000, 40, 60, impl.ErrStampRange},
	}
	for i, c := range cases {
		if _, err := w.Admit(c.nonceID, c.stamp, c.cost, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%d,%d,%d) = %v, want %v", i, c.nonceID, c.stamp, c.cost, c.deadline, err, c.want)
		}
	}
	if _, ok := w.NonceInfo("nonce-b"); ok {
		t.Fatalf("NonceInfo(nonce-b) reported a nonce after every rejection")
	}
	if stats := w.Stats(); stats.Rejected != 8 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want eight rejections and one admission", stats)
	}
}

func TestAdmitBatchPairsNoncesAtomically(t *testing.T) {
	policy := noncePolicy()
	policy.MaxNonces = 4
	policy.MaxTickets = 8
	w := impl.NewNonceWindow(policy)
	batch, err := w.AdmitBatch([]string{"nonce-a", "nonce-b", "nonce-c"}, 20, 30, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.NonceID == "" || ticket.Stamp != 20 || ticket.Cost != 30 || ticket.Generation != 1 {
			t.Fatalf("batch ticket %d = %+v, want a generation-one pair", i, ticket)
		}
	}
	if _, err := w.AdmitBatch([]string{"nonce-d"}, 20, 30, 120); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	if _, err := w.AdmitBatch([]string{"nonce-e"}, 20, 30, 120); !errors.Is(err, impl.ErrNonceCap) {
		t.Fatalf("batch over the nonce ceiling = %v, want ErrNonceCap", err)
	}
	if _, err := w.AdmitBatch([]string{"nonce-a"}, 20, 30, 120); !errors.Is(err, impl.ErrNonceExists) {
		t.Fatalf("batch with a live nonce = %v, want ErrNonceExists", err)
	}
	if _, err := w.AdmitBatch([]string{"nonce-x", "nonce-x"}, 20, 30, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated nonce = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.AdmitBatch(nil, 20, 30, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, ok := w.NonceInfo("nonce-e"); ok {
		t.Fatalf("NonceInfo(nonce-e) reported a nonce after a rejected batch")
	}
	if budget := w.Budget(); budget.Nonces != 4 || budget.Tickets != 4 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want four live pairs", budget)
	}
}

// Settlement scenarios charge verification cost to the shared budget and keep
// the per-ticket remainder.
func TestSettleChargesWindowBudget(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	ticket := admitNonce(t, w, "nonce-impact", 10, 100, 90)
	first, err := w.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Consumed != 40 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 20 {
		t.Fatalf("Settle compared %d records, want 1..20", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	if nonce, ok := w.NonceInfo("nonce-impact"); !ok || nonce.Consumed != 40 || nonce.Tickets != 1 {
		t.Fatalf("NonceInfo = %+v/%v, want forty consumed on one ticket", nonce, ok)
	}
	second, err := w.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Ticket.Consumed != 100 {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if w.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unsettled ticket", w.Pending())
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	ticket := admitNonce(t, w, "nonce-recoil", 10, 50, 60)
	if _, err := w.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket cost = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

func TestSettleRejectsOverBudget(t *testing.T) {
	policy := noncePolicy()
	policy.WindowBudget = 30
	w := impl.NewNonceWindow(policy)
	ticket := admitNonce(t, w, "nonce-tight", 10, 50, 60)
	if _, err := w.Settle(ticket.TicketID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := w.Settle(ticket.TicketID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

// Window scenarios slide the watermark, rotate the generation and resume from
// an opaque snapshot.
func TestExpireSlidesWindowAndReleases(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	short := admitNonce(t, w, "nonce-short", 10, 30, 40)
	long := admitNonce(t, w, "nonce-long", 30, 70, 90)
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Watermark != 60 || view.Tickets != 1 || view.Nonces != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one ticket and thirty cost released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 || budget.Nonces != 1 {
		t.Fatalf("Budget = %+v, want the released cost back", budget)
	}
	if nonces := w.ListNonces(); len(nonces) != 1 || nonces[0].NonceID != "nonce-long" {
		t.Fatalf("ListNonces = %+v, want the nonce with a live ticket", nonces)
	}
	second, err := w.Expire(200)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Watermark != 200 || second.Tickets != 1 || second.Released != 70 {
		t.Fatalf("second Expire = %+v, want the stale ticket released", second)
	}
	if budget := w.Budget(); budget.Tickets != 0 || budget.Nonces != 0 {
		t.Fatalf("Budget = %+v, want no live pair", budget)
	}
	if stats := w.Stats(); stats.Expired != 2 {
		t.Fatalf("Stats = %+v, want two expired tickets", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	ticket := admitNonce(t, w, "nonce-meteor", 10, 80, 120)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and one retired ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if _, ok := w.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the retired ticket", ticket.TicketID)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	if window := w.WindowInfo(); window.Generation != 2 || window.Watermark != 120 || window.Tickets != 0 {
		t.Fatalf("WindowInfo = %+v, want a clean generation-two watermark", window)
	}
	fresh := admitNonce(t, w, "nonce-meteor", 130, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := w.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := w.Rotate(300); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestFreezeThawStopsWindow(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	ticket := admitNonce(t, w, "nonce-a", 10, 40, 60)
	frozen, err := w.FreezeState("clock-skew")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "clock-skew" || frozen.Generation != 1 || frozen.Nonces != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want the live pair kept under the frozen window", frozen)
	}
	if _, err := w.Admit("nonce-b", 10, 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.AdmitBatch([]string{"nonce-c"}, 10, 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Expire(10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Rotate(10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Renew(ticket.TicketID, 90); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Release(ticket.TicketID); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("release on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running window at generation one", thawed)
	}
	if _, err := w.Settle(ticket.TicketID, 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := admitNonce(t, w, "nonce-b", 20, 20, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestRenewAndReleaseTicket(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	ticket := admitNonce(t, w, "nonce-engine", 10, 45, 60)
	renewed, err := w.Renew(ticket.TicketID, 150)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Deadline != 150 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("Renew = %+v, want the deadline moved to 150", renewed)
	}
	if _, err := w.Renew(ticket.TicketID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.Renew(ticket.TicketID, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal at deadline zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.Renew("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	released, err := w.Release(ticket.TicketID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Cost != 45 {
		t.Fatalf("Release = %+v, want the released ticket", released)
	}
	if _, ok := w.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if nonce, ok := w.NonceInfo("nonce-engine"); ok || nonce.Tickets != 0 {
		t.Fatalf("NonceInfo after release = %+v/%v, want the nonce gone", nonce, ok)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the release to return all cost", budget)
	}
	if _, err := w.Release(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
	if stats := w.Stats(); stats.Released != 1 || stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one renewal and one release", stats)
	}
}

func TestSnapshotRestoreKeepsWindowState(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	first := admitNonce(t, w, "nonce-a", 10, 100, 90)
	second := admitNonce(t, w, "nonce-b", 20, 60, 120)
	if _, err := w.Settle(first.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewNonceWindow(impl.NoncePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != w.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, w.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 || budget.Tickets != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two tickets", budget)
	}
	restored, ok := target.TicketInfo(first.TicketID)
	if !ok || restored.Consumed != 40 || restored.Settled || restored.Stamp != 10 || restored.Deadline != 90 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the partially settled ticket", restored, ok)
	}
	nonce, ok := target.NonceInfo("nonce-a")
	if !ok || nonce.Consumed != 40 || nonce.Cost != 100 {
		t.Fatalf("NonceInfo after restore = %+v/%v, want forty of one hundred consumed", nonce, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	ticket := admitNonce(t, w, "nonce-a", 10, 100, 90)
	if _, err := w.Settle(ticket.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewNonceWindow(noncePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-nonce-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Consumed != 40 {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct nonce keys and distinct tickets; the same
// key is exercised only by the sequential admission tests.
func TestConcurrentDistinctNoncesAdmitIndependently(t *testing.T) {
	policy := noncePolicy()
	policy.MaxNonces = 8
	policy.MaxTickets = 8
	policy.WindowSpan = 1000
	policy.MaxSkew = 1000
	w := impl.NewNonceWindow(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("nonce-%02d", n), 10+n, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if nonces := w.ListNonces(); len(nonces) != writers {
		t.Fatalf("ListNonces = %+v, want %d nonces", nonces, writers)
	}
	if budget := w.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := noncePolicy()
	policy.MaxNonces = 8
	policy.MaxTickets = 8
	policy.WindowSpan = 1000
	policy.MaxSkew = 1000
	w := impl.NewNonceWindow(policy)
	tickets := make([]impl.TicketView, 0, 8)
	for i := 0; i < 8; i++ {
		tickets = append(tickets, admitNonce(t, w, fmt.Sprintf("nonce-%02d", i), 10+i, 10, 90))
	}
	var wg sync.WaitGroup
	errs := make([]error, len(tickets))
	for i, ticket := range tickets {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = w.Settle(ticketID, 10)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

func TestWindowListingsAndPending(t *testing.T) {
	w := impl.NewNonceWindow(noncePolicy())
	admitNonce(t, w, "nonce-b", 20, 30, 90)
	a := admitNonce(t, w, "nonce-a", 10, 20, 25)
	nonces := w.ListNonces()
	if len(nonces) != 2 || nonces[0].NonceID != "nonce-a" || nonces[1].NonceID != "nonce-b" {
		t.Fatalf("ListNonces = %+v, want identifier order", nonces)
	}
	if w.Pending() != 2 {
		t.Fatalf("Pending() = %d, want 2", w.Pending())
	}
	if window := w.WindowInfo(); window.Nonces != 2 || window.Tickets != 2 || window.Span != 120 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want two live pairs", window)
	}
	if _, err := w.Settle(a.TicketID, 20); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if w.Pending() != 1 {
		t.Fatalf("Pending() = %d, want 1 after one ticket settles", w.Pending())
	}
	view, err := w.Expire(30)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Tickets != 1 || view.Nonces != 1 || view.Released != 0 {
		t.Fatalf("Expire = %+v, want the earlier nonce dropped", view)
	}
	nonces = w.ListNonces()
	if len(nonces) != 1 || nonces[0].NonceID != "nonce-b" {
		t.Fatalf("ListNonces after expiry = %+v, want nonce-b only", nonces)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideNonceWindowMeetsP99AndMemoryBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{30000, 60000} {
		policy := impl.NoncePolicy{
			MaxNonces:    total,
			MaxTickets:   total,
			WindowSpan:   1 << 30,
			WindowBudget: total * 4,
			MaxSkew:      1 << 30,
			MaxCost:      8,
			MaxDeadline:  1 << 30,
			MaxCompares:  maxCompare,
		}
		w := impl.NewNonceWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			nonceID := fmt.Sprintf("nonce-%07d", i)
			if _, err := w.Admit(nonceID, 1000, 2, 1000); err != nil {
				t.Fatalf("%d nonces: Admit(%q): %v", total, nonceID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
			t.Fatalf("%d nonces use %d bytes, want at most 56 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("nonce-%07d#1", i%total)
			start := time.Now()
			view, err := w.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d nonces: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d nonces: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 280*time.Microsecond {
			t.Fatalf("%d nonces p99 settle = %v, want at most 280us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d nonces: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
