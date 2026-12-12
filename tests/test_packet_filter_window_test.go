package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-packet-filter-window"
)

func filterPolicy() impl.FilterPolicy {
	return impl.FilterPolicy{
		MaxRules:    8,
		MaxTickets:  16,
		MaxPerRule:  3,
		HitBudget:   1000,
		MaxPriority: 10,
		MaxHits:     600,
		MaxWindow:   900,
		MaxCompares: 64,
	}
}

func hitPacket(t *testing.T, w *impl.PacketFilterWindow, ruleID, packetKey string, priority, hits, deadline int) impl.HitView {
	t.Helper()
	view, err := w.Admit(ruleID, packetKey, priority, hits, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", ruleID, packetKey, priority, hits, deadline, err)
	}
	return view
}

// Admission scenarios: one packet key gets one hit ticket, duplicate packet
// keys are rejected without touching the rule, and batches honour the per-rule
// ceiling.
func TestApplyPolicyReplacesFilterBounds(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	next := impl.FilterPolicy{
		MaxRules:    12,
		MaxTickets:  24,
		MaxPerRule:  4,
		HitBudget:   1500,
		MaxPriority: 12,
		MaxHits:     800,
		MaxWindow:   1200,
		MaxCompares: 96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	cases := []impl.FilterPolicy{
		{MaxRules: 0, MaxTickets: 16, MaxPerRule: 3, HitBudget: 1000, MaxPriority: 10, MaxHits: 600, MaxWindow: 900, MaxCompares: 64},
		{MaxRules: 8, MaxTickets: 0, MaxPerRule: 3, HitBudget: 1000, MaxPriority: 10, MaxHits: 600, MaxWindow: 900, MaxCompares: 64},
		{MaxRules: 8, MaxTickets: 16, MaxPerRule: 0, HitBudget: 1000, MaxPriority: 10, MaxHits: 600, MaxWindow: 900, MaxCompares: 64},
		{MaxRules: 8, MaxTickets: 16, MaxPerRule: 3, HitBudget: 0, MaxPriority: 10, MaxHits: 600, MaxWindow: 900, MaxCompares: 64},
		{MaxRules: 8, MaxTickets: 16, MaxPerRule: 3, HitBudget: 1000, MaxPriority: 10, MaxHits: 600, MaxWindow: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != filterPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesHitTicketAndCountsInspected(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	ticket := hitPacket(t, w, "ssh-block", "pkt-01", 5, 120, 90)
	if ticket.TicketID == "" || ticket.RuleID != "ssh-block" || ticket.PacketKey != "pkt-01" {
		t.Fatalf("Admit = %+v, want a ticket bound to the rule and packet", ticket)
	}
	if ticket.Priority != 5 || ticket.Hits != 120 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live ticket at generation one", ticket)
	}
	if ticket.Consumed != 0 || ticket.Deadline != 90 {
		t.Fatalf("Admit = %+v, want a fresh ticket with the requested deadline", ticket)
	}
	rule, ok := w.RuleInfo("ssh-block")
	if !ok || rule.Tickets != 1 || rule.Priority != 5 || rule.Inspected != 120 || rule.Matched != 0 {
		t.Fatalf("RuleInfo = %+v/%v, want one live ticket and one hundred twenty inspected", rule, ok)
	}
	budget := w.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched inspection budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Rules != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicatePacketAndBadRanges(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	hitPacket(t, w, "ssh-block", "pkt-01", 3, 80, 60)
	if _, err := w.Admit("ssh-block", "pkt-01", 3, 40, 60); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("second ticket for the same packet key = %v, want ErrTicketExists", err)
	}
	if _, err := w.Admit("", "pkt-02", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty rule identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("http-drop", "", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty packet key = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("http-drop", "pkt-02", 99, 40, 60); !errors.Is(err, impl.ErrPriorityRange) {
		t.Fatalf("priority over the policy range = %v, want ErrPriorityRange", err)
	}
	if _, err := w.Admit("http-drop", "pkt-02", 4, 0, 60); !errors.Is(err, impl.ErrHitRange) {
		t.Fatalf("zero hits = %v, want ErrHitRange", err)
	}
	if _, err := w.Admit("http-drop", "pkt-02", 4, 40, 0); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrWindowRange", err)
	}
	if rule, ok := w.RuleInfo("http-drop"); ok || rule.Tickets != 0 {
		t.Fatalf("RuleInfo after rejected admissions = %+v/%v, want no rule", rule, ok)
	}
	if stats := w.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerRuleCeiling(t *testing.T) {
	policy := filterPolicy()
	policy.MaxRules = 4
	policy.MaxTickets = 12
	policy.MaxPerRule = 4
	w := impl.NewPacketFilterWindow(policy)
	group, err := w.AdmitBatch("egress", []string{"a", "b", "c"}, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.RuleID != "egress" || ticket.Hits != 50 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live egress ticket", i, ticket)
		}
	}
	if _, err := w.AdmitBatch("egress", []string{"d", "e"}, 4, 50, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-rule ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitBatch("egress", nil, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if rule, ok := w.RuleInfo("egress"); !ok || rule.Tickets != 3 || rule.Inspected != 150 {
		t.Fatalf("RuleInfo = %+v/%v, want three live tickets", rule, ok)
	}
}

// Settlement scenarios: partial settlement accumulates, the rule hit rate
// follows the settled share, and replays or overdrafts leave the budget alone.
func TestSettleChargesSharedInspectionBudget(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	ticket := hitPacket(t, w, "ids-match", "pkt-11", 5, 100, 90)
	first, err := w.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	if rule, ok := w.RuleInfo("ids-match"); !ok || rule.Matched != 40 || rule.Rate != 400 {
		t.Fatalf("RuleInfo = %+v/%v, want a hit rate of four hundred per mille", rule, ok)
	}
	second, err := w.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if rule, _ := w.RuleInfo("ids-match"); rule.Matched != 100 || rule.Rate != 1000 {
		t.Fatalf("RuleInfo = %+v, want the whole inspected share matched", rule)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	ticket := hitPacket(t, w, "dns-drop", "pkt-21", 2, 50, 60)
	if _, err := w.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket hits = %v, want ErrOverdraft", err)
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

// Expiry scenarios: deadlines release hits, a rule set switch drops the
// previous generation, and a frozen window keeps the current rule set intact.
func TestExpireReleasesHitsAtDeadline(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	short := hitPacket(t, w, "short-rule", "pkt-31", 1, 30, 40)
	long := hitPacket(t, w, "long-rule", "pkt-32", 1, 70, 90)
	view := w.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Rules != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one ticket and thirty hits released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released hits back", budget)
	}
	if rules := w.ListRules(); len(rules) != 1 || rules[0].RuleID != "long-rule" {
		t.Fatalf("ListRules = %+v, want the rule with a live ticket", rules)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateSwitchesRuleSetGeneration(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	ticket := hitPacket(t, w, "meteor-rule", "pkt-41", 4, 80, 120)
	view := w.Rotate(120, "ruleset-b")
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 || view.RuleSet != "ruleset-b" {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-rule-set ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	if _, ok := w.RuleInfo("meteor-rule"); ok {
		t.Fatal("RuleInfo still reports a rule of the previous rule set")
	}
	fresh := hitPacket(t, w, "meteor-rule", "pkt-42", 4, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsAdmissionAndSettlement(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	frozen, err := w.FreezeState("incident-response")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "incident-response" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window at generation one", frozen)
	}
	if _, err := w.Admit("blast-drop", "pkt-51", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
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
	ticket := hitPacket(t, w, "blast-drop", "pkt-51", 3, 40, 60)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous rule set untouched.
func TestSnapshotRestoreKeepsFilterState(t *testing.T) {
	policy := filterPolicy()
	policy.MaxPerRule = 2
	w := impl.NewPacketFilterWindow(policy)
	first := hitPacket(t, w, "ids-match", "pkt-61", 4, 100, 90)
	second := hitPacket(t, w, "dns-drop", "pkt-62", 2, 60, 120)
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

	target := impl.NewPacketFilterWindow(impl.FilterPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	ticket := hitPacket(t, w, "ids-match", "pkt-71", 4, 100, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewPacketFilterWindow(filterPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-filter-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous rule set", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different rule and packet keys; the same key is
// exercised only by sequential admission tests.
func TestConcurrentDistinctRulesAdmitIndependently(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("rule-%02d", n), fmt.Sprintf("pkt-%02d", n), 2, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if rules := w.ListRules(); len(rules) != writers {
		t.Fatalf("ListRules = %+v, want %d rules", rules, writers)
	}
	if budget := w.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := filterPolicy()
	policy.MaxPerRule = 8
	policy.MaxTickets = 8
	w := impl.NewPacketFilterWindow(policy)
	keys := []string{"k0", "k1", "k2", "k3", "k4", "k5", "k6", "k7"}
	group, err := w.AdmitBatch("salvo", keys, 3, 10, 90)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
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

// Hit window scenarios: renewal moves the deadline and release returns the
// unsettled hits to the shared budget.
func TestRenewAndReleaseHitWindow(t *testing.T) {
	w := impl.NewPacketFilterWindow(filterPolicy())
	ticket := hitPacket(t, w, "engine-rule", "pkt-81", 3, 45, 60)
	renewed, err := w.RenewTicket(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("RenewTicket: %v", err)
	}
	if renewed.Deadline != 120 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("RenewTicket = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := w.RenewTicket(ticket.TicketID, 901); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrWindowRange", err)
	}
	if _, err := w.RenewTicket("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	released, err := w.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Hits != 45 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	if _, ok := w.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return all hits", budget)
	}
	if _, err := w.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWidePacketFilterMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{30000, 60000} {
		policy := impl.FilterPolicy{
			MaxRules:    total,
			MaxTickets:  total,
			MaxPerRule:  1,
			HitBudget:   total * 4,
			MaxPriority: 10,
			MaxHits:     1000,
			MaxWindow:   1 << 30,
			MaxCompares: maxCompare,
		}
		w := impl.NewPacketFilterWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			ruleID := fmt.Sprintf("rule-%07d", i)
			packetKey := fmt.Sprintf("pkt-%07d", i)
			if _, err := w.Admit(ruleID, packetKey, i%10, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, ruleID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("rule-%07d#pkt-%07d", i%total, i%total)
			start := time.Now()
			view, err := w.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 260*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 260us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
