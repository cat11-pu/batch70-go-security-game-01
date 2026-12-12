package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-otp-verify-window"
)

func otpPolicy() impl.OtpPolicy {
	return impl.OtpPolicy{
		MaxSteps:          12,
		MaxTickets:        32,
		MaxTicketsPerStep: 8,
		AttemptBudget:     1200,
		MaxStepDrift:      2,
		MaxCode:           999999,
		MaxCost:           200,
		MaxCompares:       36,
	}
}

func admitOtp(t *testing.T, w *impl.OtpVerifyWindow, ticketID, subjectID string, step, code, cost int) impl.TicketView {
	t.Helper()
	ticket, err := w.Admit(ticketID, subjectID, step, code, cost)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", ticketID, subjectID, step, code, cost, err)
	}
	return ticket
}

// Admission scenarios cover policy replacement, one ticket per subject and
// step, batch entry, argument bounds and the accepted step drift.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	next := impl.OtpPolicy{
		MaxSteps:          24,
		MaxTickets:        64,
		MaxTicketsPerStep: 16,
		AttemptBudget:     2400,
		MaxStepDrift:      4,
		MaxCode:           9999999,
		MaxCost:           400,
		MaxCompares:       48,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.OtpPolicy{
		{MaxSteps: 0, MaxTickets: 64, MaxTicketsPerStep: 16, AttemptBudget: 2400, MaxStepDrift: 4, MaxCode: 9999999, MaxCost: 400, MaxCompares: 48},
		{MaxSteps: 24, MaxTickets: 0, MaxTicketsPerStep: 16, AttemptBudget: 2400, MaxStepDrift: 4, MaxCode: 9999999, MaxCost: 400, MaxCompares: 48},
		{MaxSteps: 24, MaxTickets: 64, MaxTicketsPerStep: 0, AttemptBudget: 2400, MaxStepDrift: 4, MaxCode: 9999999, MaxCost: 400, MaxCompares: 48},
		{MaxSteps: 24, MaxTickets: 64, MaxTicketsPerStep: 16, AttemptBudget: 0, MaxStepDrift: 4, MaxCode: 9999999, MaxCost: 400, MaxCompares: 48},
		{MaxSteps: 24, MaxTickets: 64, MaxTicketsPerStep: 16, AttemptBudget: 2400, MaxStepDrift: 0, MaxCode: 9999999, MaxCost: 400, MaxCompares: 48},
		{MaxSteps: 24, MaxTickets: 64, MaxTicketsPerStep: 16, AttemptBudget: 2400, MaxStepDrift: 4, MaxCode: 0, MaxCost: 400, MaxCompares: 48},
		{MaxSteps: 24, MaxTickets: 64, MaxTicketsPerStep: 16, AttemptBudget: 2400, MaxStepDrift: 4, MaxCode: 9999999, MaxCost: 0, MaxCompares: 48},
		{MaxSteps: 24, MaxTickets: 64, MaxTicketsPerStep: 16, AttemptBudget: 2400, MaxStepDrift: 4, MaxCode: 9999999, MaxCost: 400, MaxCompares: 0},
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

func TestAdmitAcceptsCodeInLiveStep(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	ticket := admitOtp(t, w, "otp-1", "user-1", 10, 123456, 100)
	if ticket.TicketID != "otp-1" || ticket.SubjectID != "user-1" || ticket.Step != 10 {
		t.Fatalf("Admit = %+v, want otp-1 for user-1 in step ten", ticket)
	}
	if ticket.Code != 123456 || ticket.Cost != 100 || ticket.Filled != 0 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one ticket at cost 100", ticket)
	}
	step, ok := w.StepInfo(10)
	if !ok || step.Tickets != 1 || step.Reserved != 100 || step.Settled != 0 || step.Generation != 1 {
		t.Fatalf("StepInfo = %+v/%v, want one reserved ticket", step, ok)
	}
	if w.Pending() != 1 {
		t.Fatalf("Pending() = %d, want 1", w.Pending())
	}
	if budget := w.Budget(); budget.Limit != 1200 || budget.Used != 0 || budget.Remaining != 1200 || budget.Steps != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want an untouched attempt budget", budget)
	}
	if view := w.VerifyInfo(); view.Generation != 1 || view.Steps != 1 || view.Tickets != 1 || view.Admitted != 0 || view.Settled != 0 || view.Frozen {
		t.Fatalf("VerifyInfo = %+v, want one live ticket in a clean window", view)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Steps != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
	if tickets := w.ListTickets(10); len(tickets) != 1 || tickets[0].TicketID != "otp-1" {
		t.Fatalf("ListTickets(10) = %+v, want otp-1", tickets)
	}
}

func TestAdmitRejectsSameSubjectTwice(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 111111, 30)
	if _, err := w.Admit("otp-2", "user-1", 10, 222222, 30); !errors.Is(err, impl.ErrSubjectExists) {
		t.Fatalf("second verification in the same step = %v, want ErrSubjectExists", err)
	}
	sameSubject := admitOtp(t, w, "otp-2", "user-1", 11, 222222, 30)
	if sameSubject.Step != 11 {
		t.Fatalf("Admit in the next step = %+v, want step eleven", sameSubject)
	}
	if _, err := w.Admit("otp-1", "user-2", 10, 333333, 30); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("reused ticket identifier = %v, want ErrTicketExists", err)
	}
	step, ok := w.StepInfo(10)
	if !ok || step.Tickets != 1 || step.Reserved != 30 {
		t.Fatalf("StepInfo(10) = %+v/%v, want only otp-1", step, ok)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want two admissions and two rejections", stats)
	}
}

func TestAdmitRejectsBadArgumentsAndCode(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	cases := []struct {
		ticketID  string
		subjectID string
		step      int
		code      int
		cost      int
		want      error
	}{
		{"", "user-2", 10, 111111, 10, impl.ErrInvalidArgument},
		{"otp-2", "", 10, 111111, 10, impl.ErrInvalidArgument},
		{"otp-2", "user-2", 10, -1, 10, impl.ErrCodeRange},
		{"otp-2", "user-2", 10, 1000000, 10, impl.ErrCodeRange},
		{"otp-2", "user-2", 10, 111111, 0, impl.ErrInvalidArgument},
		{"otp-2", "user-2", 10, 111111, 201, impl.ErrCostRange},
		{"otp-2", "user-2", -1, 111111, 10, impl.ErrStepRange},
	}
	for i, c := range cases {
		if _, err := w.Admit(c.ticketID, c.subjectID, c.step, c.code, c.cost); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d) = %v, want %v", i, c.ticketID, c.subjectID, c.step, c.code, c.cost, err, c.want)
		}
	}
	if _, ok := w.TicketInfo("otp-2"); ok {
		t.Fatalf("TicketInfo(otp-2) reported a ticket after every rejection")
	}
	if stats := w.Stats(); stats.Rejected != int64(len(cases)) || stats.Admitted != 0 {
		t.Fatalf("Stats = %+v, want only rejections", stats)
	}
}

func TestAdmitRejectsStepOutsideDrift(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 111111, 20)
	if _, err := w.Admit("otp-2", "user-2", 7, 222222, 20); !errors.Is(err, impl.ErrStepRange) {
		t.Fatalf("step three behind the clock = %v, want ErrStepRange", err)
	}
	if _, err := w.Admit("otp-2", "user-2", 13, 222222, 20); !errors.Is(err, impl.ErrStepRange) {
		t.Fatalf("step three ahead of the clock = %v, want ErrStepRange", err)
	}
	admitOtp(t, w, "otp-2", "user-2", 8, 222222, 20)
	admitOtp(t, w, "otp-3", "user-3", 12, 333333, 20)
	if _, err := w.Admit("otp-4", "user-4", 9, 444444, 20); !errors.Is(err, impl.ErrStepRange) {
		t.Fatalf("step behind the advanced clock = %v, want ErrStepRange", err)
	}
	late := admitOtp(t, w, "otp-4", "user-4", 10, 444444, 20)
	if late.Step != 10 || late.Generation != 1 {
		t.Fatalf("Admit at the drift edge = %+v, want step ten", late)
	}
	if stats := w.Stats(); stats.Admitted != 4 || stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want four admissions and three rejections", stats)
	}
}

func TestAdmitBatchPlacesTicketsAtomically(t *testing.T) {
	policy := otpPolicy()
	policy.MaxSteps = 6
	policy.MaxTickets = 8
	policy.MaxTicketsPerStep = 3
	w := impl.NewOtpVerifyWindow(policy)
	first := []impl.Attempt{
		{TicketID: "otp-1", SubjectID: "user-1", Code: 111111},
		{TicketID: "otp-2", SubjectID: "user-2", Code: 222222},
		{TicketID: "otp-3", SubjectID: "user-3", Code: 333333},
	}
	batch, err := w.AdmitBatch(10, first, 50)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.Step != 10 || ticket.Cost != 50 || ticket.Generation != 1 {
			t.Fatalf("batch ticket %d = %+v, want a generation-one step-ten ticket", i, ticket)
		}
	}
	second := []impl.Attempt{
		{TicketID: "otp-4", SubjectID: "user-4", Code: 444444},
		{TicketID: "otp-5", SubjectID: "user-5", Code: 555555},
		{TicketID: "otp-6", SubjectID: "user-6", Code: 666666},
	}
	if _, err := w.AdmitBatch(11, second, 50); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	third := []impl.Attempt{
		{TicketID: "otp-7", SubjectID: "user-7", Code: 777777},
		{TicketID: "otp-8", SubjectID: "user-8", Code: 888888},
		{TicketID: "otp-9", SubjectID: "user-9", Code: 999999},
	}
	if _, err := w.AdmitBatch(12, third, 50); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the ticket ceiling = %v, want ErrTicketCap", err)
	}
	over := append(third, impl.Attempt{TicketID: "otp-10", SubjectID: "user-10", Code: 101010})
	if _, err := w.AdmitBatch(10, over, 50); !errors.Is(err, impl.ErrStepCap) {
		t.Fatalf("batch over the step ceiling = %v, want ErrStepCap", err)
	}
	if _, err := w.AdmitBatch(10, []impl.Attempt{{TicketID: "otp-11", SubjectID: "user-1", Code: 111111}}, 50); !errors.Is(err, impl.ErrSubjectExists) {
		t.Fatalf("batch with a verified subject = %v, want ErrSubjectExists", err)
	}
	if _, err := w.AdmitBatch(10, []impl.Attempt{
		{TicketID: "otp-12", SubjectID: "user-12", Code: 121212},
		{TicketID: "otp-12", SubjectID: "user-13", Code: 131313},
	}, 50); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated ticket = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.AdmitBatch(10, nil, 50); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if budget := w.Budget(); budget.Tickets != 6 || budget.Steps != 2 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want six tickets in two steps", budget)
	}
}

// Settlement scenarios charge verification cost to the shared attempt budget
// and keep the per-ticket remainder.
func TestSettleChargesAttemptBudget(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 123456, 100)
	first, err := w.Settle("otp-1", 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Filled != 40 {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 36 {
		t.Fatalf("Settle compared %d records, want 1..36", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 1160 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	usage, err := w.Usage(10)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Tickets != 1 || usage.Reserved != 100 || usage.Settled != 40 || usage.Remaining != 60 {
		t.Fatalf("Usage = %+v, want forty of one hundred settled", usage)
	}
	second, err := w.Settle("otp-1", 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Ticket.Filled != 100 {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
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
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 123456, 50)
	if _, err := w.Settle("otp-1", 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket cost = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle("otp-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle("otp-1", 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle("otp-1", 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 1150 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := otpPolicy()
	tight.AttemptBudget = 30
	g := impl.NewOtpVerifyWindow(tight)
	admitOtp(t, g, "otp-1", "user-1", 10, 123456, 50)
	if _, err := g.Settle("otp-1", 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := g.Settle("otp-1", 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := g.Settle("otp-1", 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestSettleBatchChargesStepInOrder(t *testing.T) {
	policy := otpPolicy()
	policy.MaxTicketsPerStep = 4
	w := impl.NewOtpVerifyWindow(policy)
	admitOtp(t, w, "otp-b", "user-b", 10, 222222, 40)
	admitOtp(t, w, "otp-a", "user-a", 10, 111111, 40)
	admitOtp(t, w, "otp-c", "user-c", 10, 333333, 40)
	views, err := w.SettleBatch(10, 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Ticket.TicketID, views[1].Ticket.TicketID, views[2].Ticket.TicketID}
	if order[0] != "otp-a" || order[1] != "otp-b" || order[2] != "otp-c" {
		t.Fatalf("SettleBatch order = %v, want ascending ticket identifiers", order)
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 1170 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := w.SettleBatch(10, 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the ticket remainder = %v, want ErrOverdraft", err)
	}
	if budget := w.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := w.SettleBatch(99, 10); !errors.Is(err, impl.ErrStepMissing) {
		t.Fatalf("batch on an unknown step = %v, want ErrStepMissing", err)
	}
	if _, err := w.SettleBatch(10, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-ticket settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := w.SettleBatch(10, 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 {
		t.Fatalf("final SettleBatch = %+v, want every ticket settled", final)
	}
	if budget := w.Budget(); budget.Used != 120 || budget.Remaining != 1080 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if w.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every ticket settled", w.Pending())
	}
	if stats := w.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled tickets", stats)
	}
}

func TestPendingCountsUnsettledTickets(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 111111, 30)
	admitOtp(t, w, "otp-2", "user-2", 10, 222222, 40)
	admitOtp(t, w, "otp-3", "user-3", 11, 333333, 50)
	if w.Pending() != 3 {
		t.Fatalf("Pending() = %d, want 3", w.Pending())
	}
	if _, err := w.Settle("otp-1", 30); err != nil {
		t.Fatalf("Settle(otp-1): %v", err)
	}
	if w.Pending() != 2 {
		t.Fatalf("Pending() = %d, want 2 after one ticket settled", w.Pending())
	}
	if _, err := w.Settle("otp-2", 10); err != nil {
		t.Fatalf("Settle(otp-2): %v", err)
	}
	if w.Pending() != 2 {
		t.Fatalf("Pending() = %d, want a partially settled ticket to stay pending", w.Pending())
	}
	if _, err := w.Settle("otp-2", 30); err != nil {
		t.Fatalf("second Settle(otp-2): %v", err)
	}
	if _, err := w.Settle("otp-3", 50); err != nil {
		t.Fatalf("Settle(otp-3): %v", err)
	}
	if w.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every ticket settled", w.Pending())
	}
	if usage, err := w.Usage(10); err != nil || usage.Settled != 70 || usage.Remaining != 0 {
		t.Fatalf("Usage(10) = %+v/%v, want seventy settled", usage, err)
	}
}

// Expiry and rotation scenarios close old time steps and retire one generation.
func TestExpireClosesOldSteps(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 111111, 30)
	admitOtp(t, w, "otp-2", "user-2", 10, 222222, 40)
	admitOtp(t, w, "otp-3", "user-3", 12, 333333, 20)
	view, err := w.Expire(10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 10 || view.Steps != 1 || view.Tickets != 2 || view.Released != 70 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two tickets released from step ten", view)
	}
	if _, ok := w.TicketInfo("otp-1"); ok {
		t.Fatalf("TicketInfo(otp-1) still reports the expired ticket")
	}
	if _, ok := w.StepInfo(10); ok {
		t.Fatalf("StepInfo(10) still reports the expired step")
	}
	if tickets := w.ListTickets(10); len(tickets) != 0 {
		t.Fatalf("ListTickets(10) = %+v, want no ticket", tickets)
	}
	if budget := w.Budget(); budget.Tickets != 1 || budget.Steps != 1 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want only the step-twelve ticket", budget)
	}
	second, err := w.Expire(12)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Steps != 1 || second.Tickets != 1 || second.Released != 20 {
		t.Fatalf("second Expire = %+v, want the last ticket released", second)
	}
	if steps := w.ListSteps(); len(steps) != 0 {
		t.Fatalf("ListSteps = %+v, want every step closed", steps)
	}
	if stats := w.Stats(); stats.Expired != 3 {
		t.Fatalf("Stats = %+v, want three expired tickets", stats)
	}
}

func TestRotateInvalidatesOldGeneration(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 111111, 80)
	admitOtp(t, w, "otp-2", "user-2", 11, 222222, 50)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1200 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two retired tickets", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle("otp-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired ticket = %v, want ErrStaleGeneration", err)
	}
	if _, ok := w.TicketInfo("otp-1"); ok {
		t.Fatalf("TicketInfo(otp-1) still reports the retired ticket")
	}
	if steps := w.ListSteps(); len(steps) != 0 {
		t.Fatalf("ListSteps = %+v, want every step retired", steps)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1200 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := admitOtp(t, w, "otp-3", "user-3", 120, 333333, 40)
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

func TestFreezeThawPausesVerification(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 111111, 100)
	frozen, err := w.FreezeState("key-rotation")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "key-rotation" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want the live ticket kept under the frozen window", frozen)
	}
	if _, err := w.Admit("otp-2", "user-2", 10, 222222, 20); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.AdmitBatch(10, []impl.Attempt{{TicketID: "otp-2", SubjectID: "user-2", Code: 222222}}, 20); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle("otp-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.SettleBatch(10, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Expire(10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Rotate(10); !errors.Is(err, impl.ErrFrozen) {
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
	if _, err := w.Settle("otp-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := admitOtp(t, w, "otp-2", "user-2", 10, 222222, 20)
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

// Recovery scenarios resume a verification window from an opaque snapshot.
func TestSnapshotRestoreKeepsVerifyState(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 111111, 100)
	admitOtp(t, w, "otp-2", "user-2", 11, 222222, 60)
	if _, err := w.Settle("otp-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewOtpVerifyWindow(impl.OtpPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != w.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, w.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1160 || budget.Limit != 1200 || budget.Tickets != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two tickets", budget)
	}
	restored, ok := target.TicketInfo("otp-1")
	if !ok || restored.Filled != 40 || restored.Settled || restored.Step != 10 || restored.Code != 111111 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the partially settled ticket", restored, ok)
	}
	step, ok := target.StepInfo(10)
	if !ok || step.Tickets != 1 || step.Reserved != 100 || step.Settled != 40 {
		t.Fatalf("StepInfo after restore = %+v/%v, want forty of one hundred settled", step, ok)
	}
	usage, err := target.Usage(11)
	if err != nil || usage.Remaining != 60 || usage.Settled != 0 {
		t.Fatalf("Usage(11) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle("otp-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewOtpVerifyWindow(otpPolicy())
	admitOtp(t, w, "otp-1", "user-1", 10, 111111, 100)
	admitOtp(t, w, "otp-2", "user-2", 11, 222222, 60)
	if _, err := w.Settle("otp-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewOtpVerifyWindow(otpPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-an-otp-window"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Tickets != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo("otp-1"); !ok || restored.Filled != 40 {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct subjects and distinct ticket identifiers;
// the same subject is exercised only by the sequential admission tests.
func TestConcurrentDistinctSubjectsVerifyIndependently(t *testing.T) {
	policy := otpPolicy()
	policy.MaxSteps = 12
	policy.MaxTickets = 8
	policy.MaxTicketsPerStep = 8
	w := impl.NewOtpVerifyWindow(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("otp-%02d", n), fmt.Sprintf("user-%02d", n), 10, 100000+n, 10)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Admit: %v", i, err)
		}
	}
	steps := w.ListSteps()
	if len(steps) != 1 || steps[0].Tickets != workers {
		t.Fatalf("ListSteps = %+v, want one step with %d tickets", steps, workers)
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
			_, settleErrs[n] = w.Settle(fmt.Sprintf("otp-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 1120 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideOtpVerifyMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 36
	const steps = 12
	for _, total := range []int{30000, 60000} {
		policy := impl.OtpPolicy{
			MaxSteps:          steps,
			MaxTickets:        total,
			MaxTicketsPerStep: total / steps,
			AttemptBudget:     total * 3,
			MaxStepDrift:      2,
			MaxCode:           1 << 20,
			MaxCost:           8,
			MaxCompares:       maxCompare,
		}
		w := impl.NewOtpVerifyWindow(policy)
		ticketIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			ticketID := fmt.Sprintf("otp-%07d", i)
			subjectID := fmt.Sprintf("user-%07d", i)
			step := i * steps / total
			admitOtp(t, w, ticketID, subjectID, step, i%(1<<20), 2)
			ticketIDs = append(ticketIDs, ticketID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := w.Settle(ticketIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, ticketIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 320*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 320us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
