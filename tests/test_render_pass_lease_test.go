package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-render-pass-lease"
)

func passPolicy() impl.PassPolicy {
	return impl.PassPolicy{
		MaxPasses:         10,
		MaxTicketsPerPass: 8,
		LeaseFrames:       2,
		MaxSubmissions:    3000,
		MaxCompare:        96,
	}
}

func leasePass(t *testing.T, w *impl.RenderPassLease, passID, submitterID string, credit, frame int64) impl.PassView {
	t.Helper()
	view, err := w.Admit(passID, submitterID, credit, frame)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", passID, submitterID, credit, frame, err)
	}
	return view
}

func issueSubmission(t *testing.T, w *impl.RenderPassLease, passID, ticketID string, credit, frame int64) impl.TicketView {
	t.Helper()
	view, err := w.IssueTicket(passID, ticketID, credit, frame)
	if err != nil {
		t.Fatalf("IssueTicket(%q,%q,%d,%d): %v", passID, ticketID, credit, frame, err)
	}
	return view
}

// Policy scenarios: replacement bounds and rejection of unusable bounds.
func TestApplyPolicyReplacesLeaseBounds(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	next := impl.PassPolicy{
		MaxPasses:         12,
		MaxTicketsPerPass: 10,
		LeaseFrames:       3,
		MaxSubmissions:    4200,
		MaxCompare:        120,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy(next) = %v, want nil", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	invalid := []impl.PassPolicy{
		{MaxPasses: 0, MaxTicketsPerPass: 8, LeaseFrames: 2, MaxSubmissions: 3000, MaxCompare: 96},
		{MaxPasses: 10, MaxTicketsPerPass: 0, LeaseFrames: 2, MaxSubmissions: 3000, MaxCompare: 96},
		{MaxPasses: 10, MaxTicketsPerPass: 8, LeaseFrames: 0, MaxSubmissions: 3000, MaxCompare: 96},
		{MaxPasses: 10, MaxTicketsPerPass: 8, LeaseFrames: 2, MaxSubmissions: 0, MaxCompare: 96},
		{MaxPasses: 10, MaxTicketsPerPass: 8, LeaseFrames: 2, MaxSubmissions: 3000, MaxCompare: 0},
	}
	for i, policy := range invalid {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidLeasePolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidLeasePolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != passPolicy() {
		t.Fatalf("Policy() after rejected bounds = %+v, want the original bounds", got)
	}
}

// Admission scenarios: one submitter per pass, duplicate rejection and the
// pass ceiling.
func TestAdmitGrantsPassToSingleSubmitter(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	pass := leasePass(t, w, "pass-a", "submitter-1", 240, 100)
	if pass.PassID != "pass-a" || pass.SubmitterID != "submitter-1" || pass.State != impl.PassActive || pass.Generation != 1 {
		t.Fatalf("Admit = %+v, want an active first lease at generation one", pass)
	}
	if pass.Frame != 100 || pass.ExpiresAt != 102 || pass.Remaining != 240 || pass.Tickets != 0 || pass.SettledCredit != 0 {
		t.Fatalf("Admit = %+v, want the lease frame and the initial credit", pass)
	}
	if budget := w.Budget(); budget.Capacity != 3000 || budget.Used != 240 || budget.Remaining != 2760 || budget.Generation != 1 {
		t.Fatalf("Budget = %+v, want the initial credit charged", budget)
	}
	usage, err := w.Usage("pass-a")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.SubmitterID != "submitter-1" || usage.Credit != 240 || usage.Remaining != 240 || usage.State != impl.PassActive {
		t.Fatalf("Usage = %+v, want the whole lease held by the pass", usage)
	}
	if passes := w.Passes(); len(passes) != 1 || passes[0] != "pass-a" {
		t.Fatalf("Passes = %+v, want the one leased pass", passes)
	}
	if stats := w.Stats(); stats.Passes != 1 || stats.Active != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one admitted pass", stats)
	}
}

func TestAdmitRejectsSecondSubmitter(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	leasePass(t, w, "pass-a", "submitter-1", 10, 100)
	if _, err := w.Admit("pass-a", "submitter-2", 10, 100); !errors.Is(err, impl.ErrPassExists) {
		t.Fatalf("second submitter on one pass = %v, want ErrPassExists", err)
	}
	leasePass(t, w, "pass-b", "submitter-1", 10, 100)
	if pass, ok := w.Pass("pass-a"); !ok || pass.SubmitterID != "submitter-1" {
		t.Fatalf("Pass(pass-a) = %+v/%v, want the original submitter", pass, ok)
	}
	if stats := w.Stats(); stats.Rejects != 1 || stats.Passes != 2 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one rejection and two admitted passes", stats)
	}
}

func TestAdmitRejectsOverCap(t *testing.T) {
	policy := passPolicy()
	policy.MaxPasses = 2
	w := impl.NewRenderPassLease(policy)
	leasePass(t, w, "pass-a", "submitter-1", 10, 100)
	leasePass(t, w, "pass-b", "submitter-2", 10, 100)
	if _, err := w.Admit("pass-c", "submitter-3", 10, 100); !errors.Is(err, impl.ErrPassCap) {
		t.Fatalf("third pass lease = %v, want ErrPassCap", err)
	}
	if _, err := w.Admit("pass-c", "submitter-3", 0, 100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero credit = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("pass-c", "", 10, 100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty submitter = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Rejects != 3 || stats.Passes != 2 {
		t.Fatalf("Stats = %+v, want three rejections and two leases", stats)
	}
}

// Ticket scenarios: submission credit, duplicate rejection and credit returned
// on void.
func TestIssueTicketChargesSharedCredit(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	leasePass(t, w, "pass-a", "submitter-1", 120, 100)
	ticket := issueSubmission(t, w, "pass-a", "draw-01", 35, 101)
	if ticket.PassID != "pass-a" || ticket.SubmitterID != "submitter-1" || ticket.Frame != 101 || ticket.Credit != 35 || ticket.State != impl.TicketIssued || ticket.Generation != 1 || ticket.SettledAt != 0 {
		t.Fatalf("IssueTicket = %+v, want a live submission on the pass", ticket)
	}
	if tickets := w.Tickets("pass-a"); len(tickets) != 1 || tickets[0] != "draw-01" {
		t.Fatalf("Tickets = %+v, want the issued ticket", tickets)
	}
	if pass, ok := w.Pass("pass-a"); !ok || pass.Remaining != 155 || pass.Tickets != 1 {
		t.Fatalf("Pass = %+v/%v, want the ticket credit held by the lease", pass, ok)
	}
	if budget := w.Budget(); budget.Used != 155 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the ticket credit charged", budget)
	}
	if stats := w.Stats(); stats.Issued != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one issued ticket", stats)
	}
	if _, err := w.IssueTicket("pass-ghost", "draw-02", 10, 101); !errors.Is(err, impl.ErrPassMissing) {
		t.Fatalf("ticket on an unknown pass = %v, want ErrPassMissing", err)
	}
}

func TestVoidTicketReturnsCredit(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	leasePass(t, w, "pass-a", "submitter-1", 120, 100)
	issueSubmission(t, w, "pass-a", "draw-01", 35, 101)
	voided, err := w.VoidTicket("draw-01", 103)
	if err != nil {
		t.Fatalf("VoidTicket: %v", err)
	}
	if voided.State != impl.TicketVoided || voided.SettledAt != 103 {
		t.Fatalf("VoidTicket = %+v, want a voided ticket", voided)
	}
	if pass, ok := w.Pass("pass-a"); !ok || pass.Remaining != 120 || pass.Tickets != 0 {
		t.Fatalf("Pass after void = %+v/%v, want the ticket credit returned", pass, ok)
	}
	if budget := w.Budget(); budget.Used != 120 {
		t.Fatalf("Budget = %+v, want only the initial credit", budget)
	}
	if _, err := w.VoidTicket("draw-01", 104); !errors.Is(err, impl.ErrTicketVoided) {
		t.Fatalf("second void = %v, want ErrTicketVoided", err)
	}
	if _, err := w.VoidTicket("ghost", 104); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("void of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.IssueTicket("pass-a", "draw-01", 10, 104); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("reissue of a ticket identifier = %v, want ErrTicketExists", err)
	}
	if stats := w.Stats(); stats.Voided != 1 || stats.Tickets != 0 {
		t.Fatalf("Stats = %+v, want one voided ticket", stats)
	}
}

func TestIssueTicketRejectsDuplicateAndOverCap(t *testing.T) {
	policy := passPolicy()
	policy.MaxTicketsPerPass = 2
	w := impl.NewRenderPassLease(policy)
	leasePass(t, w, "pass-a", "submitter-1", 120, 100)
	issueSubmission(t, w, "pass-a", "draw-01", 10, 100)
	issueSubmission(t, w, "pass-a", "draw-02", 10, 101)
	if _, err := w.IssueTicket("pass-a", "draw-03", 10, 101); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("third submission ticket = %v, want ErrTicketCap", err)
	}
	if _, err := w.IssueTicket("pass-a", "draw-01", 10, 101); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("reissue of a ticket identifier = %v, want ErrTicketExists", err)
	}
	if _, err := w.IssueTicket("pass-a", "draw-04", 0, 101); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-credit ticket = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle("pass-a", 102); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.IssueTicket("pass-a", "draw-05", 10, 103); !errors.Is(err, impl.ErrPassExpired) {
		t.Fatalf("ticket after release = %v, want ErrPassExpired", err)
	}
	if stats := w.Stats(); stats.Issued != 2 {
		t.Fatalf("Stats = %+v, want two issued tickets", stats)
	}
}

// Settlement scenarios: releasing the whole lease at the frame end and
// clearing the submitter.
func TestSettleReleasesPassAtFrameEnd(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	leasePass(t, w, "pass-a", "submitter-1", 240, 100)
	issueSubmission(t, w, "pass-a", "draw-01", 30, 101)
	settled, err := w.Settle("pass-a", 102)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.PassID != "pass-a" || settled.SubmitterID != "submitter-1" || settled.Credit != 270 || !settled.Released || settled.Remaining != 0 || settled.At != 102 {
		t.Fatalf("Settle = %+v, want the whole lease released at the frame end", settled)
	}
	if pass, ok := w.Pass("pass-a"); !ok || pass.State != impl.PassExpired || pass.SubmitterID != "" || pass.Remaining != 0 || pass.SettledCredit != 270 {
		t.Fatalf("Pass = %+v/%v, want the submitter cleared after settlement", pass, ok)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 3000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the credit returned", budget)
	}
	if record, ok := w.Settlement("pass-a"); !ok || record.Credit != 270 {
		t.Fatalf("Settlement = %+v/%v, want the recorded settlement", record, ok)
	}
	if records := w.Settlements(); len(records) != 1 || records[0] != "pass-a" {
		t.Fatalf("Settlements = %+v, want one recorded settlement", records)
	}
	if ticket, ok := w.Ticket("draw-01"); !ok || ticket.State != impl.TicketSettled {
		t.Fatalf("Ticket = %+v/%v, want the ticket settled with the lease", ticket, ok)
	}
	if _, err := w.Settle("pass-a", 103); !errors.Is(err, impl.ErrPassExpired) {
		t.Fatalf("second settlement = %v, want ErrPassExpired", err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.SettledCredit != 270 {
		t.Fatalf("Stats = %+v, want one settlement with two hundred seventy credit", stats)
	}
}

func TestSettleRejectsEarlyAndUnknown(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	if _, err := w.Settle("ghost", 120); !errors.Is(err, impl.ErrPassMissing) {
		t.Fatalf("settlement of an unknown pass = %v, want ErrPassMissing", err)
	}
	if _, err := w.Settle("", 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("settlement of an empty pass = %v, want ErrInvalidArgument", err)
	}
	leasePass(t, w, "pass-a", "submitter-1", 240, 100)
	if _, err := w.Settle("pass-a", 101); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("settlement before the frame end = %v, want ErrInvalidArgument", err)
	}
	if pass, ok := w.Pass("pass-a"); !ok || pass.State != impl.PassActive || pass.Remaining != 240 {
		t.Fatalf("Pass = %+v/%v, want the lease still active", pass, ok)
	}
	if budget := w.Budget(); budget.Used != 240 {
		t.Fatalf("Budget = %+v, want nothing released by rejected settlement", budget)
	}
}

// Expiry scenarios: reclaiming passes at their lease frame while frozen passes
// keep theirs.
func TestExpireReclaimsOverduePasses(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	leasePass(t, w, "short", "submitter-1", 25, 100)
	leasePass(t, w, "long", "submitter-2", 45, 110)
	reclaimed, err := w.Expire(102)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0] != "short" {
		t.Fatalf("Expire = %+v, want only the short lease reclaimed", reclaimed)
	}
	if _, ok := w.Pass("short"); ok {
		t.Fatal("Pass still reports the released lease")
	}
	if pass, ok := w.Pass("long"); !ok || pass.SubmitterID != "submitter-2" {
		t.Fatalf("Pass(long) = %+v/%v, want the lease inside its frames", pass, ok)
	}
	if budget := w.Budget(); budget.Used != 45 || budget.Remaining != 2955 {
		t.Fatalf("Budget = %+v, want the released credit returned", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestExpireLeavesFrozenPass(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	leasePass(t, w, "pass-a", "submitter-1", 25, 100)
	if _, err := w.FreezeState("pass-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	reclaimed, err := w.Expire(500)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if len(reclaimed) != 0 {
		t.Fatalf("Expire on a frozen lease = %+v, want nothing reclaimed", reclaimed)
	}
	if pass, ok := w.Pass("pass-a"); !ok || pass.State != impl.PassFrozen {
		t.Fatalf("Pass = %+v/%v, want the frozen lease kept", pass, ok)
	}
	if _, err := w.ThawState("pass-a"); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	reclaimed, err = w.Expire(500)
	if err != nil {
		t.Fatalf("Expire after thaw: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0] != "pass-a" {
		t.Fatalf("Expire after thaw = %+v, want the lease reclaimed", reclaimed)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one expiry", stats)
	}
}

// Recovery scenarios: freezing blocks new submissions, and a snapshot resumes
// on another instance.
func TestFreezeThawBlocksSubmission(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	if _, err := w.FreezeState("ghost"); !errors.Is(err, impl.ErrPassMissing) {
		t.Fatalf("freeze of an unknown pass = %v, want ErrPassMissing", err)
	}
	leasePass(t, w, "pass-a", "submitter-1", 120, 100)
	frozen, err := w.FreezeState("pass-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if frozen.State != impl.PassFrozen || frozen.SubmitterID != "submitter-1" || frozen.ExpiresAt != 102 || frozen.Remaining != 120 {
		t.Fatalf("FreezeState = %+v, want the current submitter locked", frozen)
	}
	if _, err := w.Admit("pass-a", "submitter-2", 10, 101); !errors.Is(err, impl.ErrPassFrozen) {
		t.Fatalf("submission on a frozen pass = %v, want ErrPassFrozen", err)
	}
	if _, err := w.IssueTicket("pass-a", "draw-01", 10, 101); !errors.Is(err, impl.ErrPassFrozen) {
		t.Fatalf("ticket on a frozen pass = %v, want ErrPassFrozen", err)
	}
	if _, err := w.Settle("pass-a", 102); !errors.Is(err, impl.ErrPassFrozen) {
		t.Fatalf("release of a frozen pass = %v, want ErrPassFrozen", err)
	}
	if _, err := w.FreezeState("pass-a"); !errors.Is(err, impl.ErrPassFrozen) {
		t.Fatalf("second freeze = %v, want ErrPassFrozen", err)
	}
	thawed, err := w.ThawState("pass-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.State != impl.PassActive || thawed.SubmitterID != "submitter-1" || thawed.ExpiresAt != 102 {
		t.Fatalf("ThawState = %+v, want the same submitter restored", thawed)
	}
	if _, err := w.ThawState("pass-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

func TestRotateAdvancesGenerationAndDropsPasses(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	leasePass(t, w, "pass-a", "submitter-1", 120, 100)
	issueSubmission(t, w, "pass-a", "draw-01", 30, 101)
	if err := w.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, ok := w.Pass("pass-a"); ok {
		t.Fatal("Pass still reports a lease of the old generation")
	}
	if _, ok := w.Ticket("draw-01"); ok {
		t.Fatal("Ticket still reports a ticket of the old generation")
	}
	if record, ok := w.Settlement("pass-a"); ok {
		t.Fatalf("Settlement = %+v/%v, want no settlement across the rotation", record, ok)
	}
	fresh := leasePass(t, w, "pass-a", "submitter-2", 55, 200)
	if fresh.Generation != 2 || fresh.SubmitterID != "submitter-2" || fresh.ExpiresAt != 202 {
		t.Fatalf("Admit after rotation = %+v, want a fresh lease at generation two", fresh)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 55 || budget.Remaining != 2945 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	replacement := passPolicy()
	replacement.MaxPasses = 6
	replacement.LeaseFrames = 4
	if err := w.ApplyPolicy(replacement); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if current := w.Policy(); current.MaxPasses != 6 || current.LeaseFrames != 4 || current.MaxSubmissions != 3000 {
		t.Fatalf("Policy = %+v, want the replacement bounds", current)
	}
}

func TestSnapshotRestoreKeepsPassesAndBudget(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	leasePass(t, w, "pass-a", "submitter-1", 240, 100)
	issueSubmission(t, w, "pass-a", "draw-01", 30, 101)
	leasePass(t, w, "pass-b", "submitter-2", 45, 100)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewRenderPassLease(impl.PassPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1", target.Generation())
	}
	if budget := target.Budget(); budget.Used != 315 || budget.Remaining != 2685 || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want both leases and the ticket", budget)
	}
	pass, ok := target.Pass("pass-a")
	if !ok || pass.SubmitterID != "submitter-1" || pass.Remaining != 270 || pass.Tickets != 1 || pass.ExpiresAt != 102 {
		t.Fatalf("Pass after restore = %+v/%v, want the leased pass state", pass, ok)
	}
	if ticket, ok := target.Ticket("draw-01"); !ok || ticket.State != impl.TicketIssued || ticket.Credit != 30 {
		t.Fatalf("Ticket after restore = %+v/%v, want the live ticket", ticket, ok)
	}
	if usage, err := target.Usage("pass-a"); err != nil {
		t.Fatalf("Usage after restore: %v", err)
	} else if usage.Credit != 270 || usage.Tickets != 1 {
		t.Fatalf("Usage after restore = %+v, want the restored usage", usage)
	}
	settled, err := target.Settle("pass-a", 120)
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if settled.Credit != 270 {
		t.Fatalf("Settle after restore = %+v, want the restored credit released", settled)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-render-pass-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if pass, ok := target.Pass("pass-b"); !ok || pass.Remaining != 45 {
			t.Fatalf("Pass after rejected payload %d = %+v/%v, want the previous lease", i, pass, ok)
		}
	}
}

// Concurrency scenarios use different passes; the same pass is exercised only
// by sequential settlement tests.
func TestConcurrentDistinctPassesSettleIndependently(t *testing.T) {
	w := impl.NewRenderPassLease(passPolicy())
	const passes = 8
	var wg sync.WaitGroup
	admitErrs := make([]error, passes)
	for i := 0; i < passes; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, admitErrs[n] = w.Admit(fmt.Sprintf("pass-%02d", n), fmt.Sprintf("submitter-%02d", n), 10, 100)
		}(i)
	}
	wg.Wait()
	for i, err := range admitErrs {
		if err != nil {
			t.Fatalf("pass %d: Admit: %v", i, err)
		}
	}
	issueErrs := make([]error, passes)
	for i := 0; i < passes; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, issueErrs[n] = w.IssueTicket(fmt.Sprintf("pass-%02d", n), fmt.Sprintf("draw-%02d", n), 2, 101)
		}(i)
	}
	wg.Wait()
	for i, err := range issueErrs {
		if err != nil {
			t.Fatalf("pass %d: IssueTicket: %v", i, err)
		}
	}
	settleErrs := make([]error, passes)
	for i := 0; i < passes; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, settleErrs[n] = w.Settle(fmt.Sprintf("pass-%02d", n), 102)
		}(i)
	}
	wg.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("pass %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 3000 {
		t.Fatalf("Budget = %+v, want every lease released", budget)
	}
	if stats := w.Stats(); stats.Settled != passes || stats.SettledCredit != 96 {
		t.Fatalf("Stats = %+v, want eight settlements with ninety-six credit", stats)
	}
	if records := w.Settlements(); len(records) != passes {
		t.Fatalf("Settlements = %+v, want one record per pass", records)
	}
}

// Wide scale: pass admission must stay inside the p99, memory and comparison
// budgets at the target size.
func TestWideRenderPassLeasesMeetCompares(t *testing.T) {
	const passes = 50000
	const total = 110000
	const probes = 2000
	policy := impl.PassPolicy{
		MaxPasses:         passes + probes,
		MaxTicketsPerPass: 4,
		LeaseFrames:       1 << 30,
		MaxSubmissions:    int64(total) * 3,
		MaxCompare:        96,
	}
	w := impl.NewRenderPassLease(policy)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < passes; i++ {
		if _, err := w.Admit(fmt.Sprintf("pass-%05d", i), fmt.Sprintf("submitter-%05d", i), 1, 1000); err != nil {
			t.Fatalf("pass %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < total; i++ {
		passID := fmt.Sprintf("pass-%05d", i%passes)
		ticketID := fmt.Sprintf("draw-%06d", i)
		if _, err := w.IssueTicket(passID, ticketID, 1, int64(2000+i)); err != nil {
			t.Fatalf("ticket %d: IssueTicket(%q,%q): %v", i, passID, ticketID, err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 52<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 52 MiB", total, used)
	}

	durations := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		passID := fmt.Sprintf("probe-%04d", i)
		submitterID := fmt.Sprintf("prober-%04d", i)
		start := time.Now()
		view, err := w.Admit(passID, submitterID, 1, int64(3000+i))
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("probe %d: Admit(%q): %v", i, passID, err)
		}
		if view.Remaining != 1 || view.SubmitterID != submitterID {
			t.Fatalf("probe %d: Admit = %+v, want the probe lease admitted", i, view)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 380*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 380us", p99)
	}
	if stats := w.Stats(); stats.Passes != passes+probes || stats.Admitted != passes+probes || stats.Compared > 96 {
		t.Fatalf("Stats = %+v, want every pass admitted within the comparison budget", stats)
	}
}
