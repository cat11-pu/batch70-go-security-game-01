package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-mfa-stepup-lease"
)

func stepupPolicy() impl.StepupPolicy {
	return impl.StepupPolicy{
		MaxSubjects:        8,
		MaxLeases:          8,
		MaxTickets:         24,
		MaxTicketsPerLease: 4,
		StepupBudget:       1200,
		MaxRisk:            5,
		MaxDuration:        300,
		MaxCost:            200,
		MaxCompares:        32,
	}
}

func grantStepup(t *testing.T, m *impl.MfaStepupLease, leaseID, subjectID, ticketID string, risk, duration, cost int) impl.TicketView {
	t.Helper()
	ticket, err := m.Admit(leaseID, subjectID, ticketID, risk, duration, cost)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%q,%d,%d,%d): %v", leaseID, subjectID, ticketID, risk, duration, cost, err)
	}
	return ticket
}

// Admission scenarios cover policy replacement, one live lease per subject,
// operation ticket ceilings, batch entry and argument bounds.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	next := impl.StepupPolicy{
		MaxSubjects:        16,
		MaxLeases:          16,
		MaxTickets:         48,
		MaxTicketsPerLease: 8,
		StepupBudget:       2400,
		MaxRisk:            8,
		MaxDuration:        600,
		MaxCost:            400,
		MaxCompares:        48,
	}
	if err := m.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := m.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.StepupPolicy{
		{MaxSubjects: 0, MaxLeases: 16, MaxTickets: 48, MaxTicketsPerLease: 8, StepupBudget: 2400, MaxRisk: 8, MaxDuration: 600, MaxCost: 400, MaxCompares: 48},
		{MaxSubjects: 16, MaxLeases: 0, MaxTickets: 48, MaxTicketsPerLease: 8, StepupBudget: 2400, MaxRisk: 8, MaxDuration: 600, MaxCost: 400, MaxCompares: 48},
		{MaxSubjects: 16, MaxLeases: 16, MaxTickets: 0, MaxTicketsPerLease: 8, StepupBudget: 2400, MaxRisk: 8, MaxDuration: 600, MaxCost: 400, MaxCompares: 48},
		{MaxSubjects: 16, MaxLeases: 16, MaxTickets: 48, MaxTicketsPerLease: 0, StepupBudget: 2400, MaxRisk: 8, MaxDuration: 600, MaxCost: 400, MaxCompares: 48},
		{MaxSubjects: 16, MaxLeases: 16, MaxTickets: 48, MaxTicketsPerLease: 8, StepupBudget: 0, MaxRisk: 8, MaxDuration: 600, MaxCost: 400, MaxCompares: 48},
		{MaxSubjects: 16, MaxLeases: 16, MaxTickets: 48, MaxTicketsPerLease: 8, StepupBudget: 2400, MaxRisk: 0, MaxDuration: 600, MaxCost: 400, MaxCompares: 48},
		{MaxSubjects: 16, MaxLeases: 16, MaxTickets: 48, MaxTicketsPerLease: 8, StepupBudget: 2400, MaxRisk: 8, MaxDuration: 0, MaxCost: 400, MaxCompares: 48},
		{MaxSubjects: 16, MaxLeases: 16, MaxTickets: 48, MaxTicketsPerLease: 8, StepupBudget: 2400, MaxRisk: 8, MaxDuration: 600, MaxCost: 0, MaxCompares: 48},
		{MaxSubjects: 16, MaxLeases: 16, MaxTickets: 48, MaxTicketsPerLease: 8, StepupBudget: 2400, MaxRisk: 8, MaxDuration: 600, MaxCost: 400, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := m.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := m.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitGrantsLeaseAndTicket(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	ticket := grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 3, 120, 100)
	if ticket.TicketID != "ticket-1" || ticket.LeaseID != "lease-1" || ticket.SubjectID != "subject-1" {
		t.Fatalf("Admit = %+v, want ticket-1 under lease-1 for subject-1", ticket)
	}
	if ticket.Risk != 3 || ticket.Cost != 100 || ticket.Filled != 0 || ticket.ExpiresAt != 120 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one ticket at risk three", ticket)
	}
	lease, ok := m.LeaseInfo("lease-1")
	if !ok || lease.SubjectID != "subject-1" || lease.Risk != 3 || lease.ExpiresAt != 120 || lease.Tickets != 1 || lease.Reserved != 100 || lease.Settled != 0 || lease.Generation != 1 || !lease.Active {
		t.Fatalf("LeaseInfo = %+v/%v, want one live lease with one reserved ticket", lease, ok)
	}
	usage, err := m.Usage("lease-1")
	if err != nil || usage.Tickets != 1 || usage.Reserved != 100 || usage.Settled != 0 || usage.Remaining != 100 || usage.Generation != 1 {
		t.Fatalf("Usage = %+v/%v, want one hundred reserved and nothing settled", usage, err)
	}
	if m.Pending() != 1 {
		t.Fatalf("Pending() = %d, want 1", m.Pending())
	}
	if budget := m.Budget(); budget.Limit != 1200 || budget.Used != 0 || budget.Remaining != 1200 || budget.Leases != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want an untouched step-up budget", budget)
	}
	if stats := m.Stats(); stats.Admitted != 1 || stats.Leases != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
	if tickets := m.ListTickets("lease-1"); len(tickets) != 1 || tickets[0].TicketID != "ticket-1" {
		t.Fatalf("ListTickets(lease-1) = %+v, want ticket-1", tickets)
	}
	if leases := m.ListLeases(); len(leases) != 1 || leases[0].LeaseID != "lease-1" {
		t.Fatalf("ListLeases = %+v, want lease-1", leases)
	}
}

func TestAdmitRejectsDuplicateLeaseAndSubject(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 3, 120, 30)
	if _, err := m.Admit("lease-1", "subject-2", "ticket-2", 3, 120, 30); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("reused lease identifier = %v, want ErrLeaseExists", err)
	}
	if _, err := m.Admit("lease-2", "subject-1", "ticket-2", 3, 120, 30); !errors.Is(err, impl.ErrSubjectLeased) {
		t.Fatalf("second lease for the same subject = %v, want ErrSubjectLeased", err)
	}
	if _, err := m.Admit("lease-2", "subject-2", "ticket-1", 3, 120, 30); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("reused ticket identifier = %v, want ErrTicketExists", err)
	}
	lease, ok := m.LeaseInfo("lease-1")
	if !ok || lease.Tickets != 1 || lease.Reserved != 30 {
		t.Fatalf("LeaseInfo(lease-1) = %+v/%v, want only the first ticket", lease, ok)
	}
	if _, ok := m.LeaseInfo("lease-2"); ok {
		t.Fatalf("LeaseInfo(lease-2) reported a lease after every rejection")
	}
	if stats := m.Stats(); stats.Admitted != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want one admission and three rejections", stats)
	}
}

func TestAdmitRejectsRiskAndDuration(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	cases := []struct {
		leaseID   string
		subjectID string
		ticketID  string
		risk      int
		duration  int
		cost      int
		want      error
	}{
		{"", "subject-1", "ticket-1", 3, 120, 20, impl.ErrInvalidArgument},
		{"lease-1", "", "ticket-1", 3, 120, 20, impl.ErrInvalidArgument},
		{"lease-1", "subject-1", "", 3, 120, 20, impl.ErrInvalidArgument},
		{"lease-1", "subject-1", "ticket-1", 0, 120, 20, impl.ErrRiskRange},
		{"lease-1", "subject-1", "ticket-1", 6, 120, 20, impl.ErrRiskRange},
		{"lease-1", "subject-1", "ticket-1", 3, 0, 20, impl.ErrDurationRange},
		{"lease-1", "subject-1", "ticket-1", 3, 301, 20, impl.ErrDurationRange},
		{"lease-1", "subject-1", "ticket-1", 3, 120, 0, impl.ErrInvalidArgument},
		{"lease-1", "subject-1", "ticket-1", 3, 120, 201, impl.ErrCostRange},
	}
	for i, c := range cases {
		if _, err := m.Admit(c.leaseID, c.subjectID, c.ticketID, c.risk, c.duration, c.cost); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit = %v, want %v", i, err, c.want)
		}
	}
	if _, ok := m.LeaseInfo("lease-1"); ok {
		t.Fatalf("LeaseInfo(lease-1) reported a lease after every rejection")
	}
	if stats := m.Stats(); stats.Rejected != int64(len(cases)) || stats.Admitted != 0 {
		t.Fatalf("Stats = %+v, want only rejections", stats)
	}
}

func TestAdmitBatchKeepsLeaseAtomic(t *testing.T) {
	policy := stepupPolicy()
	policy.MaxSubjects = 4
	policy.MaxLeases = 4
	policy.MaxTickets = 10
	policy.MaxTicketsPerLease = 3
	m := impl.NewMfaStepupLease(policy)
	batch, err := m.AdmitBatch("lease-1", "subject-1", []string{"ticket-1", "ticket-2", "ticket-3"}, 3, 120, 40)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.LeaseID != "lease-1" || ticket.SubjectID != "subject-1" || ticket.Cost != 40 || ticket.Generation != 1 {
			t.Fatalf("batch ticket %d = %+v, want a generation-one lease-1 ticket", i, ticket)
		}
	}
	if _, err := m.AdmitBatch("lease-1", "subject-1", []string{"ticket-4"}, 3, 120, 40); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-lease ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := m.AdmitBatch("lease-2", "subject-2", []string{"ticket-4", "ticket-5", "ticket-6"}, 3, 120, 40); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	if _, err := m.AdmitBatch("lease-3", "subject-3", []string{"ticket-7", "ticket-8", "ticket-9"}, 3, 120, 40); err != nil {
		t.Fatalf("third AdmitBatch: %v", err)
	}
	if _, err := m.AdmitBatch("lease-4", "subject-4", []string{"ticket-10", "ticket-11"}, 3, 120, 40); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the ticket ceiling = %v, want ErrTicketCap", err)
	}
	if _, ok := m.LeaseInfo("lease-4"); ok {
		t.Fatalf("LeaseInfo(lease-4) reported a lease after a rejected batch")
	}
	if _, err := m.AdmitBatch("lease-2", "subject-2", []string{"ticket-10"}, 3, 120, 40); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("single ticket over the per-lease ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := m.AdmitBatch("lease-2", "subject-2", nil, 3, 120, 40); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AdmitBatch("lease-2", "subject-2", []string{"ticket-10", "ticket-10"}, 3, 120, 40); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated ticket = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.AdmitBatch("lease-4", "subject-1", []string{"ticket-10"}, 3, 120, 40); !errors.Is(err, impl.ErrSubjectLeased) {
		t.Fatalf("batch for a leased subject = %v, want ErrSubjectLeased", err)
	}
	if budget := m.Budget(); budget.Leases != 3 || budget.Tickets != 9 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want three leases and nine tickets", budget)
	}
}

// Settlement scenarios charge operation cost to the shared step-up budget and
// keep the per-ticket remainder.
func TestSettleChargesStepupBudget(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 3, 120, 100)
	first, err := m.Settle("ticket-1", 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Filled != 40 {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 32 {
		t.Fatalf("Settle compared %d records, want 1..32", first.Compared)
	}
	if budget := m.Budget(); budget.Used != 40 || budget.Remaining != 1160 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	usage, err := m.Usage("lease-1")
	if err != nil || usage.Reserved != 100 || usage.Settled != 40 || usage.Remaining != 60 {
		t.Fatalf("Usage = %+v/%v, want forty of one hundred settled", usage, err)
	}
	second, err := m.Settle("ticket-1", 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Ticket.Filled != 100 {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := m.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if m.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unsettled ticket", m.Pending())
	}
	if stats := m.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 3, 120, 50)
	if _, err := m.Settle("ticket-1", 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket cost = %v, want ErrOverdraft", err)
	}
	if _, err := m.Settle("ghost", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := m.Settle("ticket-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.Settle("ticket-1", 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := m.Settle("ticket-1", 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := m.Budget(); budget.Used != 50 || budget.Remaining != 1150 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := stepupPolicy()
	tight.StepupBudget = 30
	x := impl.NewMfaStepupLease(tight)
	grantStepup(t, x, "lease-1", "subject-1", "ticket-1", 3, 120, 50)
	if _, err := x.Settle("ticket-1", 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := x.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := x.Settle("ticket-1", 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := x.Settle("ticket-1", 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := x.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

// Expiry and rotation scenarios downgrade expired leases and retire one
// generation.
func TestExpireDowngradesExpiredLease(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	if _, err := m.AdmitBatch("lease-1", "subject-1", []string{"ticket-1", "ticket-2"}, 3, 60, 30); err != nil {
		t.Fatalf("AdmitBatch(lease-1): %v", err)
	}
	grantStepup(t, m, "lease-2", "subject-2", "ticket-3", 2, 120, 20)
	view, err := m.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Leases != 1 || view.Tickets != 2 || view.Released != 60 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two tickets released from lease-1", view)
	}
	if _, ok := m.LeaseInfo("lease-1"); ok {
		t.Fatalf("LeaseInfo(lease-1) still reports the expired lease")
	}
	if _, ok := m.TicketInfo("ticket-1"); ok {
		t.Fatalf("TicketInfo(ticket-1) still reports the expired ticket")
	}
	if tickets := m.ListTickets("lease-1"); len(tickets) != 0 {
		t.Fatalf("ListTickets(lease-1) = %+v, want no ticket", tickets)
	}
	if budget := m.Budget(); budget.Leases != 1 || budget.Tickets != 1 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want only the live lease-2 ticket", budget)
	}
	fresh := grantStepup(t, m, "lease-3", "subject-1", "ticket-4", 2, 90, 10)
	if fresh.LeaseID != "lease-3" || fresh.Generation != 1 {
		t.Fatalf("Admit after expiry = %+v, want the freed subject to lease again", fresh)
	}
	second, err := m.Expire(120)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Leases != 2 || second.Tickets != 2 || second.Released != 30 {
		t.Fatalf("second Expire = %+v, want the two remaining tickets released", second)
	}
	if leases := m.ListLeases(); len(leases) != 0 {
		t.Fatalf("ListLeases = %+v, want every lease downgraded", leases)
	}
	if stats := m.Stats(); stats.Expired != 4 {
		t.Fatalf("Stats = %+v, want four expired tickets", stats)
	}
}

func TestRotateInvalidatesOldGeneration(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 4, 120, 80)
	grantStepup(t, m, "lease-2", "subject-2", "ticket-2", 2, 120, 50)
	view, err := m.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1200 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two retired tickets", view)
	}
	if m.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", m.Generation())
	}
	if _, err := m.Settle("ticket-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired ticket = %v, want ErrStaleGeneration", err)
	}
	if _, ok := m.LeaseInfo("lease-1"); ok {
		t.Fatalf("LeaseInfo(lease-1) still reports the retired lease")
	}
	if leases := m.ListLeases(); len(leases) != 0 {
		t.Fatalf("ListLeases = %+v, want every lease retired", leases)
	}
	if budget := m.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1200 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := grantStepup(t, m, "lease-3", "subject-1", "ticket-3", 3, 90, 40)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := m.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := m.Rotate(300); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestFreezeThawPausesStepup(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 3, 120, 100)
	frozen, err := m.FreezeState("risk-review")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "risk-review" || frozen.Generation != 1 || frozen.Leases != 1 {
		t.Fatalf("FreezeState = %+v, want the live lease kept under the frozen table", frozen)
	}
	if _, err := m.Admit("lease-2", "subject-2", "ticket-2", 3, 120, 20); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.AdmitBatch("lease-2", "subject-2", []string{"ticket-2"}, 3, 120, 20); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.Settle("ticket-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.Expire(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.Rotate(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := m.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running table at generation one", thawed)
	}
	if _, err := m.Settle("ticket-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := grantStepup(t, m, "lease-2", "subject-2", "ticket-2", 2, 120, 20)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := m.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := m.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios resume a lease table from an opaque snapshot.
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 3, 120, 100)
	grantStepup(t, m, "lease-2", "subject-2", "ticket-2", 2, 150, 60)
	if _, err := m.Settle("ticket-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewMfaStepupLease(impl.StepupPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != m.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, m.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1160 || budget.Limit != 1200 || budget.Leases != 2 || budget.Tickets != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two tickets", budget)
	}
	lease, ok := target.LeaseInfo("lease-1")
	if !ok || lease.Tickets != 1 || lease.Reserved != 100 || lease.Settled != 40 || !lease.Active {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty of one hundred settled", lease, ok)
	}
	restored, ok := target.TicketInfo("ticket-1")
	if !ok || restored.Filled != 40 || restored.Settled || restored.Risk != 3 || restored.ExpiresAt != 120 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the partially settled ticket", restored, ok)
	}
	usage, err := target.Usage("lease-2")
	if err != nil || usage.Remaining != 60 || usage.Settled != 0 {
		t.Fatalf("Usage(lease-2) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle("ticket-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 3, 120, 100)
	grantStepup(t, m, "lease-2", "subject-2", "ticket-2", 2, 150, 60)
	if _, err := m.Settle("ticket-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewMfaStepupLease(stepupPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-stepup-lease"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Tickets != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.TicketInfo("ticket-1"); !ok || restored.Filled != 40 {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct subjects, leases and ticket identifiers;
// the same subject is exercised only by the sequential admission tests.
func TestConcurrentDistinctSubjectsLeaseIndependently(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = m.Admit(
				fmt.Sprintf("lease-%02d", n),
				fmt.Sprintf("subject-%02d", n),
				fmt.Sprintf("ticket-%02d", n),
				3, 120, 10,
			)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Admit: %v", i, err)
		}
	}
	if leases := m.ListLeases(); len(leases) != workers {
		t.Fatalf("ListLeases = %+v, want %d leases", leases, workers)
	}
	if budget := m.Budget(); budget.Leases != workers || budget.Tickets != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = m.Settle(fmt.Sprintf("ticket-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := m.Budget(); budget.Used != 80 || budget.Remaining != 1120 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := m.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

func TestUsageAndPendingTrackLease(t *testing.T) {
	m := impl.NewMfaStepupLease(stepupPolicy())
	grantStepup(t, m, "lease-1", "subject-1", "ticket-1", 3, 120, 30)
	grantStepup(t, m, "lease-2", "subject-2", "ticket-2", 4, 150, 40)
	grantStepup(t, m, "lease-3", "subject-3", "ticket-3", 2, 180, 50)
	if m.Pending() != 3 {
		t.Fatalf("Pending() = %d, want 3", m.Pending())
	}
	if _, err := m.Settle("ticket-1", 30); err != nil {
		t.Fatalf("Settle(ticket-1): %v", err)
	}
	if m.Pending() != 2 {
		t.Fatalf("Pending() = %d, want 2 after one ticket settled", m.Pending())
	}
	if _, err := m.Settle("ticket-2", 10); err != nil {
		t.Fatalf("Settle(ticket-2): %v", err)
	}
	if m.Pending() != 2 {
		t.Fatalf("Pending() = %d, want a partially settled ticket to stay pending", m.Pending())
	}
	usage, err := m.Usage("lease-2")
	if err != nil || usage.Tickets != 1 || usage.Reserved != 40 || usage.Settled != 10 || usage.Remaining != 30 {
		t.Fatalf("Usage(lease-2) = %+v/%v, want ten of forty settled", usage, err)
	}
	if _, err := m.Settle("ticket-2", 30); err != nil {
		t.Fatalf("second Settle(ticket-2): %v", err)
	}
	if _, err := m.Settle("ticket-3", 50); err != nil {
		t.Fatalf("Settle(ticket-3): %v", err)
	}
	if m.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every ticket settled", m.Pending())
	}
	final, err := m.Usage("lease-1")
	if err != nil || final.Settled != 30 || final.Remaining != 0 {
		t.Fatalf("Usage(lease-1) = %+v/%v, want thirty settled", final, err)
	}
	if stats := m.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled tickets", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at the target size.
func TestWideStepupLeaseMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 24
	const leases = 20000
	const ticketsPerLease = 2
	const extraLeases = 10000
	policy := impl.StepupPolicy{
		MaxSubjects:        leases,
		MaxLeases:          leases,
		MaxTickets:         leases*ticketsPerLease + extraLeases,
		MaxTicketsPerLease: 3,
		StepupBudget:       leases * 10,
		MaxRisk:            5,
		MaxDuration:        1 << 30,
		MaxCost:            4,
		MaxCompares:        maxCompare,
	}
	m := impl.NewMfaStepupLease(policy)
	ticketIDs := make([]string, 0, leases*ticketsPerLease+extraLeases)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < leases; i++ {
		leaseID := fmt.Sprintf("lease-%06d", i)
		subjectID := fmt.Sprintf("subject-%06d", i)
		ids := []string{
			fmt.Sprintf("ticket-%06d-a", i),
			fmt.Sprintf("ticket-%06d-b", i),
		}
		if i%2 == 0 {
			ids = append(ids, fmt.Sprintf("ticket-%06d-c", i))
		}
		batch, err := m.AdmitBatch(leaseID, subjectID, ids, i%5+1, 1<<30, 2)
		if err != nil {
			t.Fatalf("AdmitBatch(%q): %v", leaseID, err)
		}
		for _, ticket := range batch {
			ticketIDs = append(ticketIDs, ticket.TicketID)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 56 MiB", len(ticketIDs), used)
	}
	if len(ticketIDs) != leases*ticketsPerLease+extraLeases {
		t.Fatalf("admitted %d tickets, want %d", len(ticketIDs), leases*ticketsPerLease+extraLeases)
	}

	const probes = 2000
	durations := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		start := time.Now()
		view, err := m.Settle(ticketIDs[i%len(ticketIDs)], 1)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Settle(%q): %v", ticketIDs[i%len(ticketIDs)], err)
		}
		if view.Compared < 1 || view.Compared > maxCompare {
			t.Fatalf("Settle compared %d records, want 1..%d", view.Compared, maxCompare)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 280*time.Microsecond {
		t.Fatalf("p99 settle = %v, want at most 280us", p99)
	}
	if stats := m.Stats(); stats.Tickets != len(ticketIDs) || stats.Admitted != int64(len(ticketIDs)) {
		t.Fatalf("Stats = %+v, want every ticket counted", stats)
	}
}
