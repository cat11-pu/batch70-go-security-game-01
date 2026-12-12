package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-skill-cooldown-gate"
)

func cooldownPolicy() impl.SkillPolicy {
	return impl.SkillPolicy{
		MaxSkills:      8,
		MaxTickets:     16,
		MaxPerSkill:    1,
		CooldownBudget: 1000,
		MaxPriority:    10,
		MaxCooldown:    600,
		MaxCompares:    64,
	}
}

func castSkill(t *testing.T, g *impl.SkillCooldownGate, skillID string, priority, cost, deadline int) impl.TicketView {
	t.Helper()
	view, err := g.Admit(skillID, priority, cost, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", skillID, priority, cost, deadline, err)
	}
	return view
}

// Admission scenarios: a ticket is issued against the shared budget, repeated
// skill keys are rejected, and grouped admission respects the per-skill
// ceiling.
func TestApplyPolicyReplacesCooldownBounds(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	next := impl.SkillPolicy{
		MaxSkills:      12,
		MaxTickets:     24,
		MaxPerSkill:    2,
		CooldownBudget: 1500,
		MaxPriority:    12,
		MaxCooldown:    900,
		MaxCompares:    96,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	cases := []impl.SkillPolicy{
		{MaxSkills: 0, MaxTickets: 16, MaxPerSkill: 1, CooldownBudget: 1000, MaxPriority: 10, MaxCooldown: 600, MaxCompares: 64},
		{MaxSkills: 8, MaxTickets: 0, MaxPerSkill: 1, CooldownBudget: 1000, MaxPriority: 10, MaxCooldown: 600, MaxCompares: 64},
		{MaxSkills: 8, MaxTickets: 16, MaxPerSkill: 0, CooldownBudget: 1000, MaxPriority: 10, MaxCooldown: 600, MaxCompares: 64},
		{MaxSkills: 8, MaxTickets: 16, MaxPerSkill: 1, CooldownBudget: 0, MaxPriority: 10, MaxCooldown: 600, MaxCompares: 64},
		{MaxSkills: 8, MaxTickets: 16, MaxPerSkill: 1, CooldownBudget: 1000, MaxPriority: 10, MaxCooldown: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != cooldownPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesCastTicketAndReservesCost(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	ticket := castSkill(t, g, "blizzard", 5, 120, 90)
	if ticket.TicketID == "" || ticket.SkillID != "blizzard" || ticket.Cost != 120 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live ticket at generation one", ticket)
	}
	if ticket.Consumed != 0 || ticket.Deadline != 90 {
		t.Fatalf("Admit = %+v, want a fresh ticket with the requested deadline", ticket)
	}
	skill, ok := g.SkillInfo("blizzard")
	if !ok || skill.Tickets != 1 || skill.Priority != 5 || skill.Generation != 1 {
		t.Fatalf("SkillInfo = %+v/%v, want one live ticket at generation one", skill, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched cooldown budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Skills != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateSkillAndBadRanges(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	castSkill(t, g, "frost", 3, 80, 60)
	if _, err := g.Admit("frost", 3, 40, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same skill = %v, want ErrTicketCap", err)
	}
	if _, err := g.Admit("blast", 99, 40, 60); !errors.Is(err, impl.ErrPriorityRange) {
		t.Fatalf("priority over the policy range = %v, want ErrPriorityRange", err)
	}
	if _, err := g.Admit("blast", 4, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero cost = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("blast", 4, 40, 0); !errors.Is(err, impl.ErrCooldownRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrCooldownRange", err)
	}
	if _, err := g.Admit("", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty skill identifier = %v, want ErrInvalidArgument", err)
	}
	if skill, ok := g.SkillInfo("blast"); ok || skill.Tickets != 0 {
		t.Fatalf("SkillInfo after rejected admissions = %+v/%v, want no skill", skill, ok)
	}
	if stats := g.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitGroupHonoursPerSkillCeiling(t *testing.T) {
	policy := cooldownPolicy()
	policy.MaxSkills = 4
	policy.MaxTickets = 8
	policy.MaxPerSkill = 3
	g := impl.NewSkillCooldownGate(policy)
	group, err := g.AdmitGroup("combo", 3, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitGroup returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.SkillID != "combo" || ticket.Cost != 50 || ticket.Settled {
			t.Fatalf("AdmitGroup ticket %d = %+v, want a live combo ticket", i, ticket)
		}
	}
	if _, err := g.AdmitGroup("combo", 1, 4, 50, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("group over the per-skill ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitGroup("combo", 0, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if skill, ok := g.SkillInfo("combo"); !ok || skill.Tickets != 3 {
		t.Fatalf("SkillInfo = %+v/%v, want three live tickets", skill, ok)
	}
}

// Settlement scenarios: partial settlement accumulates, a skill settles as a
// unit, and replays or overdrafts leave the budget alone.
func TestSettleChargesSharedCooldownBudget(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	ticket := castSkill(t, g, "impact", 5, 100, 90)
	first, err := g.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := g.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	ticket := castSkill(t, g, "recoil", 2, 50, 60)
	if _, err := g.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket cooldown = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := g.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Expiry scenarios: deadlines release cooldown, a rotation drops the previous
// generation, and a frozen gate keeps the current window intact.
func TestExpireReleasesCooldownAtDeadline(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	short := castSkill(t, g, "short", 1, 30, 40)
	long := castSkill(t, g, "long", 1, 70, 90)
	view := g.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Skills != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one ticket and thirty cooldown released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released cooldown back", budget)
	}
	if skills := g.ListSkills(); len(skills) != 1 || skills[0].SkillID != "long" {
		t.Fatalf("ListSkills = %+v, want the skill with a live ticket", skills)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	ticket := castSkill(t, g, "meteor", 4, 80, 120)
	view := g.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := castSkill(t, g, "meteor", 4, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsAdmissionAndSettlement(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	frozen, err := g.FreezeState("boss-cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "boss-cutscene" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if _, err := g.Admit("blast", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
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
	ticket := castSkill(t, g, "blast", 3, 40, 60)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsCooldownState(t *testing.T) {
	policy := cooldownPolicy()
	policy.MaxPerSkill = 2
	g := impl.NewSkillCooldownGate(policy)
	first := castSkill(t, g, "blast", 4, 100, 90)
	second := castSkill(t, g, "rumble", 2, 60, 120)
	if _, err := g.Settle(first.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewSkillCooldownGate(impl.SkillPolicy{})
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
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	ticket := castSkill(t, g, "blast", 4, 100, 90)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewSkillCooldownGate(cooldownPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-cooldown-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different skill keys and different tickets; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctSkillsAdmitIndependently(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("skill-%02d", n), 2, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if skills := g.ListSkills(); len(skills) != writers {
		t.Fatalf("ListSkills = %+v, want %d skills", skills, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := cooldownPolicy()
	policy.MaxPerSkill = 8
	policy.MaxTickets = 8
	g := impl.NewSkillCooldownGate(policy)
	group, err := g.AdmitGroup("salvo", 8, 3, 10, 90)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = g.Settle(ticketID, 10)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

// Ticket window scenarios: renewal moves the deadline and release returns the
// unsettled cooldown to the shared budget.
func TestRenewAndReleaseTicketWindow(t *testing.T) {
	g := impl.NewSkillCooldownGate(cooldownPolicy())
	ticket := castSkill(t, g, "engine", 3, 45, 60)
	renewed, err := g.RenewTicket(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("RenewTicket: %v", err)
	}
	if renewed.Deadline != 120 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("RenewTicket = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := g.RenewTicket(ticket.TicketID, 601); !errors.Is(err, impl.ErrCooldownRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrCooldownRange", err)
	}
	if _, err := g.RenewTicket("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	released, err := g.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Cost != 45 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return all cooldown", budget)
	}
	if _, err := g.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideCooldownGateMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 32
	for _, total := range []int{40000, 80000} {
		policy := impl.SkillPolicy{
			MaxSkills:      total,
			MaxTickets:     total,
			MaxPerSkill:    1,
			CooldownBudget: total * 4,
			MaxPriority:    10,
			MaxCooldown:    1 << 30,
			MaxCompares:    maxCompare,
		}
		g := impl.NewSkillCooldownGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			skillID := fmt.Sprintf("skill-%07d", i)
			if _, err := g.Admit(skillID, i%10, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, skillID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("skill-%07d#1", i%total)
			start := time.Now()
			view, err := g.Settle(ticketID, 1)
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
		if p99 > 300*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 300us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
