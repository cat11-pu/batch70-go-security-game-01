package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-infra-archive-restore-gate"
)

func restorePolicy() impl.RestorePolicy {
	return impl.RestorePolicy{
		MaxTasks:      8,
		MaxTickets:    16,
		MaxPerTask:    2,
		MaxParts:      400,
		MaxBytes:      1 << 20,
		RestoreBudget: 16000,
		MaxCompares:   48,
	}
}

func admitRestore(t *testing.T, g *impl.ArchiveRestoreGate, archiveID string, parts, deadline int) impl.RestoreTicket {
	t.Helper()
	ticket, err := g.Admit(archiveID, parts, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", archiveID, parts, deadline, err)
	}
	return ticket
}

// Admission scenarios: a restore ticket reserves its parts from the shared
// budget, repeated archive keys are rejected, and grouped admission respects
// the per-task ceiling.
func TestApplyPolicyReplacesRestoreBounds(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	next := impl.RestorePolicy{
		MaxTasks:      12,
		MaxTickets:    24,
		MaxPerTask:    3,
		MaxParts:      600,
		MaxBytes:      2 << 20,
		RestoreBudget: 24000,
		MaxCompares:   64,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	cases := []impl.RestorePolicy{
		{MaxTasks: 0, MaxTickets: 16, MaxPerTask: 2, MaxParts: 400, MaxBytes: 1 << 20, RestoreBudget: 16000, MaxCompares: 48},
		{MaxTasks: 8, MaxTickets: 0, MaxPerTask: 2, MaxParts: 400, MaxBytes: 1 << 20, RestoreBudget: 16000, MaxCompares: 48},
		{MaxTasks: 8, MaxTickets: 16, MaxPerTask: 0, MaxParts: 400, MaxBytes: 1 << 20, RestoreBudget: 16000, MaxCompares: 48},
		{MaxTasks: 8, MaxTickets: 16, MaxPerTask: 2, MaxParts: 0, MaxBytes: 1 << 20, RestoreBudget: 16000, MaxCompares: 48},
		{MaxTasks: 8, MaxTickets: 16, MaxPerTask: 2, MaxParts: 400, MaxBytes: 0, RestoreBudget: 16000, MaxCompares: 48},
		{MaxTasks: 8, MaxTickets: 16, MaxPerTask: 2, MaxParts: 400, MaxBytes: 1 << 20, RestoreBudget: 0, MaxCompares: 48},
		{MaxTasks: 8, MaxTickets: 16, MaxPerTask: 2, MaxParts: 400, MaxBytes: 1 << 20, RestoreBudget: 16000, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != restorePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesRestoreTicketWithinParts(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	ticket := admitRestore(t, g, "archive-a", 300, 90)
	if ticket.TicketID == "" || ticket.ArchiveID != "archive-a" || ticket.Parts != 300 || ticket.Deadline != 90 {
		t.Fatalf("Admit = %+v, want a three hundred part ticket", ticket)
	}
	if ticket.Pulled != 0 || ticket.Generation != 1 || ticket.Settled || ticket.Cancelled {
		t.Fatalf("Admit = %+v, want a live ticket at generation one", ticket)
	}
	task, ok := g.TaskInfo("archive-a")
	if !ok || task.Parts != 300 || task.Pulled != 0 || task.Tickets != 1 || task.Cancelled {
		t.Fatalf("TaskInfo = %+v/%v, want one open task", task, ok)
	}
	if budget := g.Budget(); budget.Limit != 16000 || budget.Reserved != 300 || budget.Used != 0 || budget.Remaining != 15700 {
		t.Fatalf("Budget = %+v, want three hundred reserved", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Tasks != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsOversizedArchiveAndBadRanges(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	admitRestore(t, g, "archive-a", 100, 60)
	if _, err := g.Admit("archive-a", 100, 60); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("second ticket on the same archive = %v, want ErrTicketExists", err)
	}
	if _, err := g.Admit("archive-b", 0, 60); !errors.Is(err, impl.ErrPartsRange) {
		t.Fatalf("zero parts = %v, want ErrPartsRange", err)
	}
	if _, err := g.Admit("archive-b", 401, 60); !errors.Is(err, impl.ErrPartsRange) {
		t.Fatalf("parts over the policy window = %v, want ErrPartsRange", err)
	}
	if _, err := g.Admit("archive-b", 100, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at position zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("", 100, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty archive identifier = %v, want ErrInvalidArgument", err)
	}
	if stats := g.Stats(); stats.Rejected != 4 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want four rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerTaskCeiling(t *testing.T) {
	policy := restorePolicy()
	policy.MaxTasks = 4
	policy.MaxTickets = 8
	policy.MaxPerTask = 4
	g := impl.NewArchiveRestoreGate(policy)
	group, err := g.AdmitBatch("archive-bulk", 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 4 {
		t.Fatalf("AdmitBatch returned %d tickets, want 4", len(group))
	}
	for i, ticket := range group {
		if ticket.ArchiveID != "archive-bulk" || ticket.Parts != 50 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live bulk ticket", i, ticket)
		}
	}
	if _, err := g.AdmitBatch("archive-bulk", 1, 50, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("group over the per-task ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitBatch("archive-bulk", 0, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if task, ok := g.TaskInfo("archive-bulk"); !ok || task.Tickets != 4 {
		t.Fatalf("TaskInfo = %+v/%v, want four live tickets", task, ok)
	}
}

// Pull and settlement scenarios: batches consume the ticket window, settlement
// waits for every part, and replays leave the reserve alone.
func TestPullConsumesPartsInsideWindow(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	ticket := admitRestore(t, g, "archive-a", 300, 120)
	view, err := g.Pull(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if view.Pulled != 120 || view.Remaining != 180 || view.Bytes != 120*1024 || view.Generation != 1 {
		t.Fatalf("Pull = %+v, want 120 pulled and 180 left", view)
	}
	if view.Compared <= 0 || view.Compared > 48 {
		t.Fatalf("Pull compared %d records, want 1..48", view.Compared)
	}
	if budget := g.Budget(); budget.Used != 120 || budget.Reserved != 180 || budget.Remaining != 15700 {
		t.Fatalf("Budget = %+v, want 120 used and 180 reserved", budget)
	}
	if stats := g.Stats(); stats.Pulled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one pull and non-zero comparisons", stats)
	}
}

func TestPullRejectsOverrunAndUnknownTicket(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	ticket := admitRestore(t, g, "archive-a", 200, 120)
	if _, err := g.Pull("ghost#5", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("pull of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Pull(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero part pull = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Pull(ticket.TicketID, 201); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("pull over the remaining parts = %v, want ErrOverdraft", err)
	}
	if _, err := g.Pull(ticket.TicketID, 200); err != nil {
		t.Fatalf("full pull: %v", err)
	}
	if _, err := g.Cancel(ticket.TicketID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, err := g.Pull(ticket.TicketID, 1); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("pull after cancel = %v, want ErrTicketMissing", err)
	}
}

func TestSettleRequiresAllPartsPulled(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	ticket := admitRestore(t, g, "archive-a", 300, 120)
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("settlement before any pull = %v, want ErrIncomplete", err)
	}
	if _, err := g.Pull(ticket.TicketID, 100); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("settlement of a half pulled ticket = %v, want ErrIncomplete", err)
	}
	if _, err := g.Pull(ticket.TicketID, 200); err != nil {
		t.Fatalf("second Pull: %v", err)
	}
	receipt, err := g.Settle(ticket.TicketID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if !receipt.Readable || receipt.Pulled != 300 || receipt.ArchiveID != "archive-a" {
		t.Fatalf("Settle = %+v, want a readable archive", receipt)
	}
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
}

func TestSettleReleasesRestoreReserve(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	first := admitRestore(t, g, "archive-a", 300, 120)
	second := admitRestore(t, g, "archive-b", 200, 120)
	if _, err := g.Pull(first.TicketID, 300); err != nil {
		t.Fatalf("Pull first: %v", err)
	}
	if _, err := g.Pull(second.TicketID, 200); err != nil {
		t.Fatalf("Pull second: %v", err)
	}
	receipt, err := g.Settle(first.TicketID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if receipt.Released != 0 || !receipt.Readable {
		t.Fatalf("Settle = %+v, want a readable archive with no unused reserve", receipt)
	}
	if budget := g.Budget(); budget.Used != 500 || budget.Reserved != 0 || budget.Remaining != 15500 {
		t.Fatalf("Budget = %+v, want five hundred used", budget)
	}
	if task, ok := g.TaskInfo("archive-a"); !ok || task.Pulled != 300 || task.Parts != 300 {
		t.Fatalf("TaskInfo = %+v/%v, want a fully pulled task", task, ok)
	}
}

func TestCancelReturnsUnusedReserve(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	ticket := admitRestore(t, g, "archive-a", 300, 120)
	if _, err := g.Pull(ticket.TicketID, 100); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	cancelled, err := g.Cancel(ticket.TicketID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if !cancelled.Cancelled || cancelled.Parts != 300 || cancelled.Pulled != 100 {
		t.Fatalf("Cancel = %+v, want a cancelled ticket with one hundred pulled", cancelled)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the cancelled ticket", ticket.TicketID)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Reserved != 0 || budget.Remaining != 15900 {
		t.Fatalf("Budget = %+v, want two hundred parts returned", budget)
	}
	if _, err := g.Cancel(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("cancelled ticket repeated = %v, want ErrTicketMissing", err)
	}
	if stats := g.Stats(); stats.Cancelled != 1 || stats.Pulled != 1 {
		t.Fatalf("Stats = %+v, want one cancellation", stats)
	}
}
