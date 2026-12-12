package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-privilege-window"
)

func privilegePolicy() impl.PrivilegePolicy {
	return impl.PrivilegePolicy{
		MaxSubjects:     8,
		MaxTickets:      16,
		MaxPerSubject:   1,
		PrivilegeBudget: 1200,
		MaxTier:         6,
		MaxWindow:       600,
		MaxCompares:     64,
	}
}

func grantElevation(t *testing.T, w *impl.PrivilegeWindow, subjectID, operation string, tier, allowance, deadline int) impl.TicketView {
	t.Helper()
	view, err := w.Admit(subjectID, operation, tier, allowance, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", subjectID, operation, tier, allowance, deadline, err)
	}
	return view
}

// Policy and admission scenarios: bounds are replaced as a unit, one subject
// key carries one live ticket, and grouped admission respects the subject
// ceiling.
func TestApplyPolicyReplacesBoundsAndRejectsBadOnes(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	next := impl.PrivilegePolicy{
		MaxSubjects:     12,
		MaxTickets:      24,
		MaxPerSubject:   2,
		PrivilegeBudget: 1800,
		MaxTier:         8,
		MaxWindow:       900,
		MaxCompares:     96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	bad := []impl.PrivilegePolicy{
		{MaxSubjects: 0, MaxTickets: 16, MaxPerSubject: 1, PrivilegeBudget: 1200, MaxTier: 6, MaxWindow: 600, MaxCompares: 64},
		{MaxSubjects: 8, MaxTickets: 0, MaxPerSubject: 1, PrivilegeBudget: 1200, MaxTier: 6, MaxWindow: 600, MaxCompares: 64},
		{MaxSubjects: 8, MaxTickets: 16, MaxPerSubject: 0, PrivilegeBudget: 1200, MaxTier: 6, MaxWindow: 600, MaxCompares: 64},
		{MaxSubjects: 8, MaxTickets: 16, MaxPerSubject: 1, PrivilegeBudget: 0, MaxTier: 6, MaxWindow: 600, MaxCompares: 64},
		{MaxSubjects: 8, MaxTickets: 16, MaxPerSubject: 1, PrivilegeBudget: 1200, MaxTier: 6, MaxWindow: 600, MaxCompares: 0},
	}
	for i, policy := range bad {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the previous bounds after every rejection", got)
	}
}

func TestAdmitGrantsElevationTicket(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	ticket := grantElevation(t, w, "oncall", "restart-db", 4, 90, 120)
	if ticket.TicketID == "" || ticket.SubjectID != "oncall" || ticket.Operation != "restart-db" {
		t.Fatalf("Admit = %+v, want a ticket tied to the subject and the operation", ticket)
	}
	if ticket.Tier != 4 || ticket.Allowance != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live ticket at generation one", ticket)
	}
	if ticket.Consumed != 0 || ticket.Deadline != 120 {
		t.Fatalf("Admit = %+v, want a fresh ticket with the requested deadline", ticket)
	}
	subject, ok := w.SubjectInfo("oncall")
	if !ok || subject.Tickets != 1 || subject.Tier != 4 || subject.Generation != 1 {
		t.Fatalf("SubjectInfo = %+v/%v, want one live ticket at generation one", subject, ok)
	}
	budget := w.Budget()
	if budget.Limit != 1200 || budget.Used != 0 || budget.Remaining != 1200 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched privilege budget", budget)
	}
	if stats := w.Stats(); stats.Granted != 1 || stats.Subjects != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one granted ticket", stats)
	}
	if info := w.WindowInfo(); info.Subjects != 1 || info.Tickets != 1 || info.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live subject and no freeze", info)
	}
}

func TestAdmitRejectsDuplicateSubjectAndRanges(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	grantElevation(t, w, "dba", "rotate-key", 3, 60, 120)
	if _, err := w.Admit("dba", "rotate-key", 3, 30, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same subject = %v, want ErrTicketCap", err)
	}
	if _, err := w.Admit("app", "deploy", 99, 30, 120); !errors.Is(err, impl.ErrTierRange) {
		t.Fatalf("tier over the policy range = %v, want ErrTierRange", err)
	}
	if _, err := w.Admit("app", "deploy", 3, 0, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero allowance = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("app", "deploy", 3, 30, 0); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("deadline at zero = %v, want ErrWindowRange", err)
	}
	if _, err := w.Admit("", "deploy", 3, 30, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty subject identifier = %v, want ErrInvalidArgument", err)
	}
	if subject, ok := w.SubjectInfo("app"); ok || subject.Tickets != 0 {
		t.Fatalf("SubjectInfo after rejected admissions = %+v/%v, want no subject", subject, ok)
	}
	if stats := w.Stats(); stats.Rejected != 5 || stats.Granted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one grant", stats)
	}
}

func TestAdmitGroupHonoursPerSubjectCeiling(t *testing.T) {
	policy := privilegePolicy()
	policy.MaxSubjects = 4
	policy.MaxTickets = 8
	policy.MaxPerSubject = 3
	w := impl.NewPrivilegeWindow(policy)
	group, err := w.AdmitGroup("batch", "patch", 3, 2, 40, 180)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitGroup returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.SubjectID != "batch" || ticket.Operation != "patch" || ticket.Allowance != 40 || ticket.Settled {
			t.Fatalf("AdmitGroup ticket %d = %+v, want a live patch ticket", i, ticket)
		}
	}
	if _, err := w.AdmitGroup("batch", "patch", 2, 2, 40, 180); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("group over the subject ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitGroup("batch", "patch", 0, 2, 40, 180); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if subject, ok := w.SubjectInfo("batch"); !ok || subject.Tickets != 3 {
		t.Fatalf("SubjectInfo = %+v/%v, want three live tickets", subject, ok)
	}
}

func TestEscalateAndExtendStayInsidePolicy(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	ticket := grantElevation(t, w, "sre", "drain-node", 2, 50, 120)
	raised, err := w.Escalate(ticket.TicketID, 5)
	if err != nil {
		t.Fatalf("Escalate: %v", err)
	}
	if raised.Tier != 5 || raised.Allowance != 50 || raised.Deadline != 120 {
		t.Fatalf("Escalate = %+v, want the tier raised with every other field intact", raised)
	}
	if _, err := w.Escalate(ticket.TicketID, 99); !errors.Is(err, impl.ErrTierRange) {
		t.Fatalf("escalation over the policy range = %v, want ErrTierRange", err)
	}
	if _, err := w.Escalate("ghost#1", 4); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("escalation of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	longer, err := w.ExtendWindow(ticket.TicketID, 480)
	if err != nil {
		t.Fatalf("ExtendWindow: %v", err)
	}
	if longer.Deadline != 480 || longer.TicketID != ticket.TicketID {
		t.Fatalf("ExtendWindow = %+v, want the deadline moved to 480", longer)
	}
	if _, err := w.ExtendWindow(ticket.TicketID, 601); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("extension past the policy bound = %v, want ErrWindowRange", err)
	}
	if _, err := w.ExtendWindow("ghost#1", 200); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("extension of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	revoked, err := w.Revoke(ticket.TicketID)
	if err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if revoked.TicketID != ticket.TicketID || revoked.Allowance != 50 {
		t.Fatalf("Revoke = %+v, want the withdrawn ticket", revoked)
	}
	if _, ok := w.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the revoked ticket", ticket.TicketID)
	}
	if usage, err := w.Usage("sre"); err != nil || usage.Tickets != 0 || usage.Reserved != 0 {
		t.Fatalf("Usage = %+v/%v, want the revocation returned to the budget", usage, err)
	}
	if _, err := w.Revoke(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("revoked ticket repeated = %v, want ErrTicketMissing", err)
	}
	if stats := w.Stats(); stats.Revoked != 1 {
		t.Fatalf("Stats = %+v, want one revocation", stats)
	}
}

// Settlement scenarios: partial settlement accumulates, batch settlement
// charges every ticket once, and replays or overdrafts leave the budget alone.
func TestSettleChargesSharedPrivilegeBudget(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	ticket := grantElevation(t, w, "dbops", "failover", 3, 80, 180)
	first, err := w.Settle(ticket.TicketID, 30)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 30 || first.Remaining != 50 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want thirty consumed and fifty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 1170 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	second, err := w.Settle(ticket.TicketID, 50)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 1120 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleBatchAndRejectionsLeaveBudgetAlone(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	ticket := grantElevation(t, w, "netops", "open-flow", 2, 40, 120)
	if _, err := w.Settle(ticket.TicketID, 50); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket allowance = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost#1", 5); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle(ticket.TicketID, 40); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 5); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 1160 {
		t.Fatalf("Budget = %+v, want forty used after rejected retries", budget)
	}

	policy := privilegePolicy()
	policy.MaxPerSubject = 3
	bw := impl.NewPrivilegeWindow(policy)
	if _, err := bw.AdmitGroup("appgroup", "patch", 3, 2, 30, 120); err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	settled, err := bw.SettleBatch("appgroup", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(settled) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(settled))
	}
	if budget := bw.Budget(); budget.Used != 30 || budget.Remaining != 1170 {
		t.Fatalf("Budget after batch = %+v, want thirty used", budget)
	}
	if _, err := bw.SettleBatch("ghost", 10); !errors.Is(err, impl.ErrSubjectMissing) {
		t.Fatalf("batch settlement of an unknown subject = %v, want ErrSubjectMissing", err)
	}
}

// Expiry and generation scenarios: expired windows return their allowance, a
// rotation drops the previous generation, and the frozen window holds still.
func TestExpireReclaimsAllowanceAtDeadline(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	short := grantElevation(t, w, "short", "read-audit", 1, 25, 40)
	long := grantElevation(t, w, "long", "write-audit", 1, 60, 90)
	view := w.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Subjects != 1 || view.Released != 25 {
		t.Fatalf("Expire = %+v, want one ticket and twenty-five allowance released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its window", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1200 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released allowance back", budget)
	}
	if subjects := w.ListSubjects(); len(subjects) != 1 || subjects[0].SubjectID != "long" {
		t.Fatalf("ListSubjects = %+v, want the subject with a live ticket", subjects)
	}
	if tickets := w.ListTickets("long"); len(tickets) != 1 || tickets[0].TicketID != long.TicketID {
		t.Fatalf("ListTickets = %+v, want the live long ticket", tickets)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	ticket := grantElevation(t, w, "root", "change-acl", 5, 70, 200)
	view := w.Rotate(200)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1200 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1200 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := grantElevation(t, w, "root", "change-acl", 4, 40, 180)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := w.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
}

func TestFreezeThawStopsAdmissionAndSettlement(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	frozen, err := w.FreezeState("incident-lockdown", 100)
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "incident-lockdown" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if !w.Frozen() {
		t.Fatal("Frozen() = false on a frozen window")
	}
	if _, err := w.Admit("app", "deploy", 3, 30, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again", 110); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume", 160)
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	ticket := grantElevation(t, w, "app", "deploy", 3, 40, 200)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := w.ThawState("resume", 170); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Granted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one grant", stats)
	}
}

func TestThawExtendsOperationWindows(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	ticket := grantElevation(t, w, "clock", "sync-cert", 2, 45, 200)
	if _, err := w.FreezeState("maintenance", 120); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := w.ThawState("open", 180); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	info, ok := w.TicketInfo(ticket.TicketID)
	if !ok || info.Deadline != 260 {
		t.Fatalf("TicketInfo after thaw = %+v/%v, want the deadline shifted to 260", info, ok)
	}
	if stats := w.Stats(); stats.Extended != 1 {
		t.Fatalf("Stats = %+v, want one shifted operation window", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsPrivilegeState(t *testing.T) {
	policy := privilegePolicy()
	policy.MaxPerSubject = 2
	w := impl.NewPrivilegeWindow(policy)
	first := grantElevation(t, w, "app", "restart", 4, 100, 180)
	second := grantElevation(t, w, "ops", "rotate", 2, 60, 240)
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

	target := impl.NewPrivilegeWindow(impl.PrivilegePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1160 || budget.Limit != 1200 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	ticket := grantElevation(t, w, "app", "restart", 4, 100, 120)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewPrivilegeWindow(privilegePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-privilege-window"), []byte("{")} {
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

// Concurrency scenarios use different subject keys; the same key is exercised
// only by sequential admission tests.
func TestConcurrentDistinctSubjectsAdmitIndependently(t *testing.T) {
	w := impl.NewPrivilegeWindow(privilegePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("subject-%02d", n), "deploy", 2, 10, 120)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if subjects := w.ListSubjects(); len(subjects) != writers {
		t.Fatalf("ListSubjects = %+v, want %d subjects", subjects, writers)
	}
	if budget := w.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWidePrivilegeWindowMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{30000, 60000} {
		policy := impl.PrivilegePolicy{
			MaxSubjects:     total,
			MaxTickets:      total,
			MaxPerSubject:   1,
			PrivilegeBudget: total * 4,
			MaxTier:         10,
			MaxWindow:       1 << 30,
			MaxCompares:     maxCompare,
		}
		w := impl.NewPrivilegeWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			subjectID := fmt.Sprintf("subject-%07d", i)
			if _, err := w.Admit(subjectID, "rotate", i%10, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, subjectID, err)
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
			ticketID := fmt.Sprintf("subject-%07d#1", i%total)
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
		if p99 > 320*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 320us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Granted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
