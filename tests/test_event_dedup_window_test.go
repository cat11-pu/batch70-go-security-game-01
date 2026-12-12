package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-event-dedup-window"
)

func dedupPolicy() impl.DedupPolicy {
	return impl.DedupPolicy{
		MaxKeys:     8,
		MaxTickets:  32,
		MaxPerKey:   6,
		DedupBudget: 2000,
		MaxWeight:   100,
		MaxTTL:      600,
		WindowSpan:  64,
		MaxCompares: 24,
	}
}

func deliverEvent(t *testing.T, w *impl.EventDedupWindow, eventID, keyID string, weight, ttl, seq int) impl.TicketView {
	t.Helper()
	ticket, err := w.Admit(eventID, keyID, weight, ttl, seq)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", eventID, keyID, weight, ttl, seq, err)
	}
	return ticket
}

// Admission scenarios cover policy replacement, one event per identifier,
// batch entry and replay comparison against the retained window.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	next := impl.DedupPolicy{
		MaxKeys:     16,
		MaxTickets:  64,
		MaxPerKey:   8,
		DedupBudget: 4000,
		MaxWeight:   200,
		MaxTTL:      900,
		WindowSpan:  128,
		MaxCompares: 40,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.DedupPolicy{
		{MaxKeys: 0, MaxTickets: 64, MaxPerKey: 8, DedupBudget: 4000, MaxWeight: 200, MaxTTL: 900, WindowSpan: 128, MaxCompares: 40},
		{MaxKeys: 16, MaxTickets: 0, MaxPerKey: 8, DedupBudget: 4000, MaxWeight: 200, MaxTTL: 900, WindowSpan: 128, MaxCompares: 40},
		{MaxKeys: 16, MaxTickets: 64, MaxPerKey: 0, DedupBudget: 4000, MaxWeight: 200, MaxTTL: 900, WindowSpan: 128, MaxCompares: 40},
		{MaxKeys: 16, MaxTickets: 64, MaxPerKey: 8, DedupBudget: 0, MaxWeight: 200, MaxTTL: 900, WindowSpan: 128, MaxCompares: 40},
		{MaxKeys: 16, MaxTickets: 64, MaxPerKey: 8, DedupBudget: 4000, MaxWeight: 0, MaxTTL: 900, WindowSpan: 128, MaxCompares: 40},
		{MaxKeys: 16, MaxTickets: 64, MaxPerKey: 8, DedupBudget: 4000, MaxWeight: 200, MaxTTL: 0, WindowSpan: 128, MaxCompares: 40},
		{MaxKeys: 16, MaxTickets: 64, MaxPerKey: 8, DedupBudget: 4000, MaxWeight: 200, MaxTTL: 900, WindowSpan: 0, MaxCompares: 40},
		{MaxKeys: 16, MaxTickets: 64, MaxPerKey: 8, DedupBudget: 4000, MaxWeight: 200, MaxTTL: 900, WindowSpan: 128, MaxCompares: 0},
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

func TestAdmitIssuesTicketAndRetainsEvent(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	ticket := deliverEvent(t, w, "evt-1", "key-a", 30, 120, 5)
	if ticket.TicketID != "evt-1" || ticket.KeyID != "key-a" || ticket.Weight != 30 {
		t.Fatalf("Admit = %+v, want evt-1 on key-a at weight thirty", ticket)
	}
	if ticket.Consumed != 0 || ticket.Seq != 5 || ticket.Deadline != 120 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one ticket at sequence five", ticket)
	}
	key, ok := w.KeyInfo("key-a")
	if !ok || key.Tickets != 1 || key.Retained != 1 || key.Reserved != 30 || key.Settled != 0 || key.Watermark != 5 {
		t.Fatalf("KeyInfo = %+v/%v, want one retained event at sequence five", key, ok)
	}
	events := w.KeyEvents("key-a")
	if len(events) != 1 || events[0] != "evt-1" {
		t.Fatalf("KeyEvents = %v, want the retained evt-1", events)
	}
	if pending := w.Pending(); pending != 1 {
		t.Fatalf("Pending() = %d, want 1", pending)
	}
	if budget := w.Budget(); budget.Limit != 2000 || budget.Used != 0 || budget.Remaining != 2000 || budget.Keys != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want an untouched dedup budget", budget)
	}
	if window := w.WindowInfo(); window.Generation != 1 || window.Keys != 1 || window.Tickets != 1 || window.Admitted != 1 || window.Retained != 1 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live event in a clean window", window)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Keys != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted event", stats)
	}
}

func TestAdmitRejectsDuplicateAndBadArguments(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 30, 120, 5)
	if _, err := w.Admit("evt-1", "key-a", 70, 90, 6); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("second delivery of the same event = %v, want ErrDuplicateEvent", err)
	}
	kept, ok := w.TicketInfo("evt-1")
	if !ok || kept.Weight != 30 || kept.Seq != 5 {
		t.Fatalf("TicketInfo = %+v/%v, want the first ticket untouched", kept, ok)
	}
	cases := []struct {
		eventID string
		keyID   string
		weight  int
		ttl     int
		seq     int
		want    error
	}{
		{"", "key-b", 10, 60, 1, impl.ErrInvalidArgument},
		{"evt-2", "", 10, 60, 1, impl.ErrInvalidArgument},
		{"evt-2", "key-b", 0, 60, 1, impl.ErrInvalidArgument},
		{"evt-2", "key-b", 101, 60, 1, impl.ErrWeightRange},
		{"evt-2", "key-b", 10, 0, 1, impl.ErrInvalidArgument},
		{"evt-2", "key-b", 10, 601, 1, impl.ErrDeadlineRange},
		{"evt-2", "key-b", 10, 60, 0, impl.ErrInvalidArgument},
		{"evt-2", "key-b", 10, 60, -1, impl.ErrInvalidArgument},
	}
	for i, c := range cases {
		if _, err := w.Admit(c.eventID, c.keyID, c.weight, c.ttl, c.seq); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d) = %v, want %v", i, c.eventID, c.keyID, c.weight, c.ttl, c.seq, err, c.want)
		}
	}
	if _, ok := w.TicketInfo("evt-2"); ok {
		t.Fatalf("TicketInfo(evt-2) reported a ticket after every rejection")
	}
	if stats := w.Stats(); stats.Rejected != 9 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want nine rejections and one admission", stats)
	}
}

func TestAdmitBatchRetainsWholeBatch(t *testing.T) {
	policy := dedupPolicy()
	policy.MaxKeys = 4
	policy.MaxTickets = 9
	policy.MaxPerKey = 4
	w := impl.NewEventDedupWindow(policy)
	batch, err := w.AdmitBatch("key-a", []string{"evt-1", "evt-2", "evt-3"}, 20, 90)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.KeyID != "key-a" || ticket.Weight != 20 || ticket.Generation != 1 || ticket.Seq != i+1 {
			t.Fatalf("batch ticket %d = %+v, want a generation-one key-a ticket", i, ticket)
		}
	}
	if _, err := w.AdmitBatch("key-b", []string{"evt-4", "evt-5", "evt-6"}, 20, 90); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	if _, err := w.AdmitBatch("key-c", []string{"evt-7", "evt-8", "evt-9", "evt-10"}, 20, 90); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the ticket ceiling = %v, want ErrTicketCap", err)
	}
	if _, ok := w.KeyInfo("key-c"); ok {
		t.Fatalf("KeyInfo(key-c) reported a key after a rejected batch")
	}
	if _, err := w.AdmitBatch("key-a", []string{"evt-11", "evt-12"}, 20, 90); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-key ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitBatch("key-a", []string{"evt-1"}, 20, 90); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("batch with a retained event = %v, want ErrDuplicateEvent", err)
	}
	if _, err := w.AdmitBatch("key-a", []string{"evt-9", "evt-9"}, 20, 90); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("batch with a repeated event = %v, want ErrDuplicateEvent", err)
	}
	if _, err := w.AdmitBatch("key-a", nil, 20, 90); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if budget := w.Budget(); budget.Tickets != 6 || budget.Keys != 2 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want six tickets in two keys", budget)
	}
}

func TestReplayComparesRetainedEvents(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 20, 60, 1)
	deliverEvent(t, w, "evt-2", "key-a", 20, 60, 2)
	view, err := w.Replay("key-a", []string{"evt-1", "evt-3", "evt-2"})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if view.KeyID != "key-a" || view.Events != 3 || view.Duplicates != 2 || view.Watermark != 2 || view.Generation != 1 {
		t.Fatalf("Replay = %+v, want two duplicates at watermark two", view)
	}
	if view.Compared < 1 || view.Compared > 24 {
		t.Fatalf("Replay compared %d events, want 1..24", view.Compared)
	}
	fresh, err := w.Replay("key-a", []string{"evt-3"})
	if err != nil {
		t.Fatalf("second Replay: %v", err)
	}
	if fresh.Duplicates != 0 || fresh.Events != 1 {
		t.Fatalf("second Replay = %+v, want one fresh event", fresh)
	}
	if _, err := w.Replay("ghost", []string{"evt-1"}); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("replay on an unknown key = %v, want ErrKeyMissing", err)
	}
	if _, err := w.Replay("key-a", nil); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty replay = %v, want ErrInvalidArgument", err)
	}
	if budget := w.Budget(); budget.Tickets != 2 || budget.Used != 0 {
		t.Fatalf("Budget after replay = %+v, want the two admitted tickets untouched", budget)
	}
	if stats := w.Stats(); stats.Replayed != 2 || stats.Duplicates != 2 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want two replays and two duplicates", stats)
	}
}

// Settlement scenarios charge undelivered weight to the shared budget, keep
// the per-ticket remainder and settle a key in sequence order.
func TestSettleChargesDedupBudget(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 100, 90, 1)
	first, err := w.Settle("evt-1", 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Consumed != 40 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 24 {
		t.Fatalf("Settle compared %d events, want 1..24", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 1960 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	usage, err := w.Usage("key-a")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Tickets != 1 || usage.Retained != 1 || usage.Reserved != 100 || usage.Settled != 40 || usage.Remaining != 60 {
		t.Fatalf("Usage = %+v, want forty of one hundred settled", usage)
	}
	second, err := w.Settle("evt-1", 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Ticket.Consumed != 100 {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 1900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if pending := w.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want no unsettled ticket", pending)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftReplayAndDrainedBudget(t *testing.T) {
	tight := dedupPolicy()
	tight.DedupBudget = 30
	w := impl.NewEventDedupWindow(tight)
	deliverEvent(t, w, "evt-1", "key-a", 50, 60, 1)
	if _, err := w.Settle("evt-1", 60); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket weight = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("evt-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle("ghost", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle("evt-1", 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after rejected settlements = %+v, want it untouched", budget)
	}
	if _, err := w.Settle("evt-1", 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := w.Settle("evt-1", 10); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}

	full := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, full, "evt-9", "key-z", 50, 60, 1)
	if _, err := full.Settle("evt-9", 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := full.Settle("evt-9", 1); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
}

func TestSettleBatchSettlesKeyInSequenceOrder(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 40, 90, 1)
	deliverEvent(t, w, "evt-2", "key-a", 40, 90, 2)
	deliverEvent(t, w, "evt-3", "key-a", 40, 90, 3)
	views, err := w.SettleBatch("key-a", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Ticket.TicketID, views[1].Ticket.TicketID, views[2].Ticket.TicketID}
	if order[0] != "evt-1" || order[1] != "evt-2" || order[2] != "evt-3" {
		t.Fatalf("SettleBatch order = %v, want ascending sequence", order)
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 1970 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := w.SettleBatch("key-a", 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the ticket remainder = %v, want ErrOverdraft", err)
	}
	if budget := w.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := w.SettleBatch("ghost", 10); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("batch on an unknown key = %v, want ErrKeyMissing", err)
	}
	if _, err := w.SettleBatch("key-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-ticket settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := w.SettleBatch("key-a", 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 {
		t.Fatalf("final SettleBatch = %+v, want every ticket settled", final)
	}
	if budget := w.Budget(); budget.Used != 120 || budget.Remaining != 1880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if pending := w.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want every ticket settled", pending)
	}
	if stats := w.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled tickets", stats)
	}
}

func TestFreezeThawStopsDeliveryAndSettlement(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 40, 90, 1)
	frozen, err := w.FreezeState("pipeline-freeze")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "pipeline-freeze" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want the live ticket kept under the frozen window", frozen)
	}
	if _, err := w.Admit("evt-2", "key-b", 10, 60, 1); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.AdmitBatch("key-b", []string{"evt-2"}, 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Replay("key-a", []string{"evt-1"}); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("replay on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle("evt-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.SettleBatch("key-a", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Expire(90); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.ExpireKey("key-a", 90); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("key expiry on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Advance("key-a", 1); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("sliding on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Rotate(90); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen window = %v, want ErrFrozen", err)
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
	if _, err := w.Settle("evt-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := deliverEvent(t, w, "evt-2", "key-b", 10, 60, 1)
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

// Window scenarios close due tickets, slide one key and resume from an opaque
// snapshot.
func TestExpireClosesDueTicketsAndReleasesWeight(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 20, 40, 1)
	deliverEvent(t, w, "evt-2", "key-a", 40, 90, 2)
	deliverEvent(t, w, "evt-3", "key-b", 30, 30, 1)
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Tickets != 2 || view.Keys != 1 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two tickets released and key-b closed", view)
	}
	if _, ok := w.TicketInfo("evt-1"); ok {
		t.Fatalf("TicketInfo(evt-1) still reports the closed ticket")
	}
	if _, ok := w.KeyInfo("key-b"); ok {
		t.Fatalf("KeyInfo(key-b) still reports the closed key")
	}
	events := w.KeyEvents("key-a")
	if len(events) != 1 || events[0] != "evt-2" {
		t.Fatalf("KeyEvents(key-a) = %v, want evt-2 inside its deadline", events)
	}
	if budget := w.Budget(); budget.Tickets != 1 || budget.Used != 0 || budget.Remaining != 2000 {
		t.Fatalf("Budget = %+v, want the closed weight released", budget)
	}
	second, err := w.Expire(100)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Tickets != 1 || second.Keys != 1 || second.Released != 40 {
		t.Fatalf("second Expire = %+v, want the last ticket released", second)
	}
	if keys := w.ListKeys(); len(keys) != 0 {
		t.Fatalf("ListKeys = %+v, want every key closed", keys)
	}
	if stats := w.Stats(); stats.Expired != 3 {
		t.Fatalf("Stats = %+v, want three expired tickets", stats)
	}
}

func TestExpireKeyAndAdvanceSlideTheWindow(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 20, 30, 1)
	deliverEvent(t, w, "evt-2", "key-a", 40, 90, 2)
	deliverEvent(t, w, "evt-3", "key-a", 30, 30, 3)
	deliverEvent(t, w, "evt-4", "key-a", 10, 90, 4)
	view, err := w.ExpireKey("key-a", 60)
	if err != nil {
		t.Fatalf("ExpireKey: %v", err)
	}
	if view.Now != 60 || view.Tickets != 2 || view.Keys != 0 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("ExpireKey = %+v, want two due tickets released", view)
	}
	events := w.KeyEvents("key-a")
	if len(events) != 2 || events[0] != "evt-2" || events[1] != "evt-4" {
		t.Fatalf("KeyEvents = %v, want the two live events", events)
	}
	if _, err := w.ExpireKey("ghost", 60); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("key expiry on an unknown key = %v, want ErrKeyMissing", err)
	}
	slid, err := w.Advance("key-a", 3)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if slid.Watermark != 3 || slid.Retained != 1 || slid.Tickets != 2 || slid.Generation != 1 {
		t.Fatalf("Advance = %+v, want watermark three with one retained event", slid)
	}
	events = w.KeyEvents("key-a")
	if len(events) != 1 || events[0] != "evt-4" {
		t.Fatalf("KeyEvents after Advance = %v, want only evt-4", events)
	}
	if _, err := w.Advance("key-a", 2); !errors.Is(err, impl.ErrSeqRange) {
		t.Fatalf("backwards Advance = %v, want ErrSeqRange", err)
	}
	if _, err := w.Advance("ghost", 1); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("advance on an unknown key = %v, want ErrKeyMissing", err)
	}
	final, err := w.Advance("key-a", 4)
	if err != nil {
		t.Fatalf("final Advance: %v", err)
	}
	if final.Retained != 0 || len(w.KeyEvents("key-a")) != 0 {
		t.Fatalf("final Advance = %+v, want the window empty", final)
	}
	if budget := w.Budget(); budget.Tickets != 2 || budget.Used != 0 {
		t.Fatalf("Budget after sliding = %+v, want the two live tickets untouched", budget)
	}
}

func TestRotateInvalidatesOldWindow(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 80, 120, 1)
	deliverEvent(t, w, "evt-2", "key-b", 50, 120, 1)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 2000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two retired tickets", view)
	}
	if got := w.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := w.Settle("evt-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired ticket = %v, want ErrStaleGeneration", err)
	}
	if _, ok := w.TicketInfo("evt-1"); ok {
		t.Fatalf("TicketInfo(evt-1) still reports the retired ticket")
	}
	if keys := w.ListKeys(); len(keys) != 0 {
		t.Fatalf("ListKeys = %+v, want every key retired", keys)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 2000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := deliverEvent(t, w, "evt-1", "key-a", 40, 90, 1)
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

func TestSnapshotRestoreKeepsEventState(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 100, 90, 1)
	deliverEvent(t, w, "evt-2", "key-b", 60, 120, 1)
	if _, err := w.Settle("evt-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewEventDedupWindow(impl.DedupPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != w.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, w.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1960 || budget.Limit != 2000 || budget.Tickets != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two tickets", budget)
	}
	restored, ok := target.TicketInfo("evt-1")
	if !ok || restored.Consumed != 40 || restored.Settled || restored.Weight != 100 || restored.Seq != 1 || restored.Deadline != 90 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the partially settled ticket", restored, ok)
	}
	key, ok := target.KeyInfo("key-a")
	if !ok || key.Tickets != 1 || key.Retained != 1 || key.Reserved != 100 || key.Settled != 40 || key.Watermark != 1 {
		t.Fatalf("KeyInfo after restore = %+v/%v, want forty of one hundred settled", key, ok)
	}
	if events := target.KeyEvents("key-a"); len(events) != 1 || events[0] != "evt-1" {
		t.Fatalf("KeyEvents after restore = %v, want evt-1", events)
	}
	usage, err := target.Usage("key-b")
	if err != nil || usage.Remaining != 60 || usage.Settled != 0 {
		t.Fatalf("Usage(key-b) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle("evt-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewEventDedupWindow(dedupPolicy())
	deliverEvent(t, w, "evt-1", "key-a", 100, 90, 1)
	deliverEvent(t, w, "evt-2", "key-b", 60, 120, 1)
	if _, err := w.Settle("evt-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewEventDedupWindow(dedupPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-an-event-dedup-window"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Tickets != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo("evt-1"); !ok || restored.Consumed != 40 {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct keys and distinct event identifiers; the
// same event is exercised only by the sequential admission tests.
func TestConcurrentDistinctKeysDeliverIndependently(t *testing.T) {
	policy := dedupPolicy()
	policy.MaxKeys = 8
	policy.MaxTickets = 8
	policy.MaxPerKey = 1
	policy.DedupBudget = 1000
	policy.MaxWeight = 10
	policy.WindowSpan = 8
	policy.MaxCompares = 8
	w := impl.NewEventDedupWindow(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("evt-%02d", n), fmt.Sprintf("key-%02d", n), 10, 60, n+1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if keys := w.ListKeys(); len(keys) != workers {
		t.Fatalf("ListKeys = %+v, want %d keys", keys, workers)
	}
	if budget := w.Budget(); budget.Tickets != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = w.Settle(fmt.Sprintf("evt-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

// Wide scale: admission and replay must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideEventDedupMeetsCompareAndMemoryBudget(t *testing.T) {
	const maxCompare = 36
	const keys = 16
	for _, total := range []int{30000, 60000} {
		policy := impl.DedupPolicy{
			MaxKeys:     keys,
			MaxTickets:  total,
			MaxPerKey:   total / keys,
			DedupBudget: total * 2,
			MaxWeight:   8,
			MaxTTL:      1 << 30,
			WindowSpan:  total / keys,
			MaxCompares: maxCompare,
		}
		w := impl.NewEventDedupWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			deliverEvent(t, w, fmt.Sprintf("evt-%07d", i), fmt.Sprintf("key-%02d", i%keys), 2, 1000, i/keys+1)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			id := i % total
			start := time.Now()
			view, err := w.Replay(fmt.Sprintf("key-%02d", id%keys), []string{fmt.Sprintf("evt-%07d", id)})
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Replay(evt-%07d): %v", total, id, err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Replay compared %d events, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 240*time.Microsecond {
			t.Fatalf("%d tickets p99 replay = %v, want at most 240us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
