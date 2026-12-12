package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-block-read-lease"
)

func leasePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxBlocks:      8,
		MaxTickets:     16,
		MaxReaders:     12,
		MaxWaiters:     4,
		MaxLeaseFrames: 600,
		MaxCompares:    32,
	}
}

func admitRead(t *testing.T, l *impl.BlockReadLease, blockID, holderID string, deadline int) impl.LeaseTicket {
	t.Helper()
	ticket, err := l.Admit(blockID, holderID, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d): %v", blockID, holderID, deadline, err)
	}
	return ticket
}

// Policy scenarios: the table adopts new bounds, rejects malformed limits and
// starts empty at generation one.
func TestApplyPolicyAdoptsLeaseBounds(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	want := impl.LeasePolicy{
		MaxBlocks:      12,
		MaxTickets:     24,
		MaxReaders:     20,
		MaxWaiters:     6,
		MaxLeaseFrames: 900,
		MaxCompares:    48,
	}
	if err := l.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != want {
		t.Fatalf("Policy = %+v, want %+v", got, want)
	}
	cases := []impl.LeasePolicy{
		{MaxBlocks: 0, MaxTickets: 24, MaxReaders: 20, MaxWaiters: 6, MaxLeaseFrames: 900, MaxCompares: 48},
		{MaxBlocks: 12, MaxTickets: 0, MaxReaders: 20, MaxWaiters: 6, MaxLeaseFrames: 900, MaxCompares: 48},
		{MaxBlocks: 12, MaxTickets: 24, MaxReaders: 0, MaxWaiters: 6, MaxLeaseFrames: 900, MaxCompares: 48},
		{MaxBlocks: 12, MaxTickets: 24, MaxReaders: 20, MaxWaiters: 0, MaxLeaseFrames: 900, MaxCompares: 48},
		{MaxBlocks: 12, MaxTickets: 24, MaxReaders: 20, MaxWaiters: 6, MaxLeaseFrames: 0, MaxCompares: 48},
		{MaxBlocks: 12, MaxTickets: 24, MaxReaders: 20, MaxWaiters: 6, MaxLeaseFrames: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := l.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := l.Policy(); got != want {
		t.Fatalf("Policy = %+v, want the replacement kept after every rejection", got)
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
	if list := l.ListBlocks(); len(list) != 0 {
		t.Fatalf("ListBlocks = %+v, want none", list)
	}
}

// Admission scenarios: readers of one block share a lease, grouped admission
// is a unit, and a queued writer keeps new readers out.
func TestAdmitCreatesSharedBlockLease(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	first := admitRead(t, l, "chunk-01", "reader-a", 300)
	want := impl.LeaseTicket{
		TicketID:   "chunk-01#1",
		BlockID:    "chunk-01",
		HolderID:   "reader-a",
		Deadline:   300,
		Generation: 1,
	}
	if first != want {
		t.Fatalf("Admit = %+v, want %+v", first, want)
	}
	second := admitRead(t, l, "chunk-01", "reader-b", 300)
	if second.TicketID != "chunk-01#2" || second.HolderID != "reader-b" || second.Settled {
		t.Fatalf("second Admit = %+v, want a live ticket for reader-b", second)
	}
	view, ok := l.BlockInfo("chunk-01")
	if !ok || view.BlockID != "chunk-01" || view.Readers != 2 || view.Waiters != 0 || view.WriteHold || view.Tickets != 2 || view.Settled != 0 || view.Generation != 1 {
		t.Fatalf("BlockInfo = %+v/%v, want two shared readers", view, ok)
	}
	budget := l.ReadBudget()
	if budget.Limit != 12 || budget.Used != 2 || budget.Remaining != 10 || budget.Blocks != 1 || budget.Tickets != 2 {
		t.Fatalf("ReadBudget = %+v, want two slots used", budget)
	}
	if stats := l.Stats(); stats.Admitted != 2 || stats.Blocks != 1 || stats.Tickets != 2 {
		t.Fatalf("Stats = %+v, want two admitted tickets", stats)
	}
	tickets, err := l.TicketsFor("chunk-01")
	if err != nil || len(tickets) != 2 || tickets[0].TicketID != "chunk-01#1" || tickets[1].TicketID != "chunk-01#2" {
		t.Fatalf("TicketsFor = %+v/%v, want both tickets in order", tickets, err)
	}
	if list := l.ListBlocks(); len(list) != 1 || list[0].BlockID != "chunk-01" {
		t.Fatalf("ListBlocks = %+v, want the shared block", list)
	}
}

func TestAdmitRejectsDuplicateHolderAndBadRanges(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	admitRead(t, l, "chunk-01", "reader-a", 120)
	if _, err := l.Admit("chunk-01", "reader-a", 120); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("second ticket for the same holder = %v, want ErrTicketExists", err)
	}
	if _, err := l.Admit("", "reader-b", 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty block identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("chunk-02", "", 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty holder identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("chunk-02", "reader-b", 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := l.Admit("chunk-02", "reader-b", 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if view, ok := l.BlockInfo("chunk-02"); ok || view.Readers != 0 {
		t.Fatalf("BlockInfo after rejected admissions = %+v/%v, want no block", view, ok)
	}

	small := leasePolicy()
	small.MaxReaders = 1
	tight := impl.NewBlockReadLease(small)
	admitRead(t, tight, "chunk-03", "reader-a", 120)
	if _, err := tight.Admit("chunk-04", "reader-b", 120); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("admission over the read budget = %v, want ErrBudgetExhausted", err)
	}
	if _, ok := tight.BlockInfo("chunk-04"); ok {
		t.Fatal("the rejected admission left an empty block behind")
	}
	if stats := tight.Stats(); stats.Rejected != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one rejection and one admission", stats)
	}

	capped := leasePolicy()
	capped.MaxTickets = 1
	tickets := impl.NewBlockReadLease(capped)
	admitRead(t, tickets, "chunk-05", "reader-a", 120)
	if _, err := tickets.Admit("chunk-06", "reader-b", 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("admission over the ticket ceiling = %v, want ErrTicketCap", err)
	}
}

func TestAdmitBatchIsAllOrNothing(t *testing.T) {
	policy := leasePolicy()
	policy.MaxBlocks = 4
	policy.MaxTickets = 4
	policy.MaxReaders = 4
	l := impl.NewBlockReadLease(policy)
	holders := []string{"reader-a", "reader-b", "reader-c"}
	batch, err := l.AdmitBatch("chunk-07", holders, 240)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.BlockID != "chunk-07" || ticket.HolderID != holders[i] || ticket.Generation != 1 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live ticket for %q", i, ticket, holders[i])
		}
	}
	view, ok := l.BlockInfo("chunk-07")
	if !ok || view.Readers != 3 || view.Tickets != 3 {
		t.Fatalf("BlockInfo = %+v/%v, want three shared readers", view, ok)
	}
	if _, err := l.AdmitBatch("chunk-07", []string{"reader-d", "reader-e"}, 240); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("batch over the read budget = %v, want ErrBudgetExhausted", err)
	}
	if _, err := l.AdmitBatch("chunk-07", []string{"reader-d", "reader-d"}, 240); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated holder = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.AdmitBatch("chunk-07", nil, 240); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.AdmitBatch("chunk-07", []string{"reader-d"}, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("batch with a zero deadline = %v, want ErrDeadlineRange", err)
	}
	if after, ok := l.BlockInfo("chunk-07"); !ok || after.Readers != 3 || after.Tickets != 3 {
		t.Fatalf("BlockInfo after rejected batches = %+v/%v, want the three original readers", after, ok)
	}
	if budget := l.ReadBudget(); budget.Used != 3 || budget.Remaining != 1 {
		t.Fatalf("ReadBudget = %+v, want three slots used", budget)
	}
}

// Settlement scenarios: a completed read returns its slot, the last reader
// grants the queued writer, and repeats leave the budget alone.
func TestSettleReturnsReadSlotToWriter(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	first := admitRead(t, l, "chunk-01", "reader-a", 120)
	second := admitRead(t, l, "chunk-01", "reader-b", 120)
	view, err := l.AwaitWrite("chunk-01", 400)
	if err != nil {
		t.Fatalf("AwaitWrite: %v", err)
	}
	if view.Waiters != 1 || view.WriteHold || view.Readers != 2 {
		t.Fatalf("AwaitWrite = %+v, want one writer queued behind two readers", view)
	}
	one, err := l.Settle(first.TicketID, 100)
	if err != nil {
		t.Fatalf("first Settle: %v", err)
	}
	if !one.Ticket.Settled || one.Readers != 1 || one.Waiters != 1 || one.Granted {
		t.Fatalf("first Settle = %+v, want one reader left and no grant", one)
	}
	two, err := l.Settle(second.TicketID, 120)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if two.Readers != 0 || two.Waiters != 0 || !two.Granted {
		t.Fatalf("second Settle = %+v, want the writer granted", two)
	}
	after, ok := l.BlockInfo("chunk-01")
	if !ok || after.Readers != 0 || after.Waiters != 0 || !after.WriteHold || after.Settled != 2 {
		t.Fatalf("BlockInfo = %+v/%v, want the block handed to the writer", after, ok)
	}
	if budget := l.ReadBudget(); budget.Used != 0 || budget.Remaining != 12 || budget.Tickets != 2 {
		t.Fatalf("ReadBudget = %+v, want both read slots returned", budget)
	}
	if stats := l.Stats(); stats.Settled != 2 || stats.Granted != 1 {
		t.Fatalf("Stats = %+v, want two settlements and one writer grant", stats)
	}
}

func TestSettleRejectsReplayAndUnknownTicket(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	ticket := admitRead(t, l, "chunk-01", "reader-a", 120)
	if _, err := l.Settle(ticket.TicketID, 100); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := l.Settle(ticket.TicketID, 110); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := l.Settle("chunk-01#9", 110); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if ticket, ok := l.TicketInfo(ticket.TicketID); !ok || !ticket.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the settled ticket", ticket, ok)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one settlement and two rejections", stats)
	}
	if budget := l.ReadBudget(); budget.Used != 0 || budget.Remaining != 12 {
		t.Fatalf("ReadBudget = %+v, want the slot returned once", budget)
	}
}

// Writer scenarios: queued writers take the block in order, close holds hand
// it on, and expiry drains idle readers.
func TestAwaitWriteQueuesBehindReaders(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	reader := admitRead(t, l, "chunk-01", "reader-a", 120)
	first, err := l.AwaitWrite("chunk-01", 300)
	if err != nil {
		t.Fatalf("AwaitWrite: %v", err)
	}
	if first.Waiters != 1 || first.WriteHold {
		t.Fatalf("AwaitWrite = %+v, want one queued writer", first)
	}
	second, err := l.AwaitWrite("chunk-01", 300)
	if err != nil {
		t.Fatalf("second AwaitWrite: %v", err)
	}
	if second.Waiters != 2 || second.WriteHold {
		t.Fatalf("second AwaitWrite = %+v, want two queued writers", second)
	}
	if _, err := l.Admit("chunk-01", "reader-b", 120); !errors.Is(err, impl.ErrWriterPending) {
		t.Fatalf("admission behind a queued writer = %v, want ErrWriterPending", err)
	}
	if _, err := l.CloseWrite("chunk-01", 140); !errors.Is(err, impl.ErrNotWriting) {
		t.Fatalf("close without a write hold = %v, want ErrNotWriting", err)
	}
	settled, err := l.Settle(reader.TicketID, 150)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if !settled.Granted || settled.Waiters != 1 || settled.Readers != 0 {
		t.Fatalf("Settle = %+v, want the first queued writer granted", settled)
	}
	view, ok := l.BlockInfo("chunk-01")
	if !ok || !view.WriteHold || view.Waiters != 1 || view.Readers != 0 {
		t.Fatalf("BlockInfo = %+v/%v, want a write hold with one writer left", view, ok)
	}
	fresh, err := l.AwaitWrite("chunk-02", 200)
	if err != nil {
		t.Fatalf("AwaitWrite on an idle block: %v", err)
	}
	if !fresh.WriteHold || fresh.Waiters != 0 {
		t.Fatalf("AwaitWrite on an idle block = %+v, want an immediate hold", fresh)
	}
}

func TestCloseWriteGrantsNextWaiter(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	if _, err := l.AwaitWrite("chunk-09", 400); err != nil {
		t.Fatalf("AwaitWrite: %v", err)
	}
	view, err := l.AwaitWrite("chunk-09", 400)
	if err != nil {
		t.Fatalf("second AwaitWrite: %v", err)
	}
	if view.Waiters != 1 || !view.WriteHold {
		t.Fatalf("second AwaitWrite = %+v, want one writer queued behind the hold", view)
	}
	if _, err := l.Admit("chunk-09", "reader-a", 120); !errors.Is(err, impl.ErrWriterPending) {
		t.Fatalf("admission during a write hold = %v, want ErrWriterPending", err)
	}
	closed, err := l.CloseWrite("chunk-09", 200)
	if err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	if !closed.WriteHold || closed.Waiters != 0 {
		t.Fatalf("CloseWrite = %+v, want the next writer holding the block", closed)
	}
	final, err := l.CloseWrite("chunk-09", 300)
	if err != nil {
		t.Fatalf("second CloseWrite: %v", err)
	}
	if final.WriteHold || final.Waiters != 0 || final.Readers != 0 {
		t.Fatalf("second CloseWrite = %+v, want the block free", final)
	}
	if _, err := l.CloseWrite("chunk-09", 320); !errors.Is(err, impl.ErrNotWriting) {
		t.Fatalf("third CloseWrite = %v, want ErrNotWriting", err)
	}
	if stats := l.Stats(); stats.Granted != 2 {
		t.Fatalf("Stats = %+v, want two writer grants", stats)
	}
}

func TestExpireReleasesIdleLeaseToWriter(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	short := admitRead(t, l, "chunk-10", "reader-a", 100)
	long := admitRead(t, l, "chunk-10", "reader-b", 300)
	stray := admitRead(t, l, "chunk-11", "reader-c", 100)
	if _, err := l.AwaitWrite("chunk-10", 500); err != nil {
		t.Fatalf("AwaitWrite: %v", err)
	}
	first := l.Expire(120)
	if first.Now != 120 || first.Tickets != 2 || first.Blocks != 2 || first.Released != 1 || first.Granted != 0 {
		t.Fatalf("Expire = %+v, want two expired readers and one released block", first)
	}
	if _, ok := l.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := l.TicketInfo(stray.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", stray.TicketID)
	}
	if _, ok := l.BlockInfo("chunk-11"); ok {
		t.Fatal("BlockInfo still reports the block with no readers and no history")
	}
	if _, ok := l.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	second := l.Expire(400)
	if second.Tickets != 1 || second.Blocks != 1 || second.Released != 0 || second.Granted != 1 {
		t.Fatalf("second Expire = %+v, want the last reader drained and the writer granted", second)
	}
	if view, ok := l.BlockInfo("chunk-10"); !ok || !view.WriteHold || view.Waiters != 0 {
		t.Fatalf("BlockInfo = %+v/%v, want the write hold granted", view, ok)
	}
	third := l.Expire(1200)
	if third.Released != 1 || third.Tickets != 0 {
		t.Fatalf("third Expire = %+v, want the idle block released", third)
	}
	if list := l.ListBlocks(); len(list) != 0 {
		t.Fatalf("ListBlocks = %+v, want no blocks left", list)
	}
	if budget := l.ReadBudget(); budget.Used != 0 || budget.Remaining != 12 {
		t.Fatalf("ReadBudget = %+v, want every slot returned", budget)
	}
	if stats := l.Stats(); stats.Expired != 3 {
		t.Fatalf("Stats = %+v, want three expired tickets", stats)
	}
}

// Freeze scenarios: new leases and renewals stop, readers drain, and thaw
// resumes from the same blocks.
func TestFreezeStateDrainsAndResumes(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	first := admitRead(t, l, "chunk-01", "reader-a", 120)
	admitRead(t, l, "chunk-01", "reader-b", 120)
	frozen, err := l.FreezeState("volume-compaction")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "volume-compaction" || frozen.Blocks != 1 || frozen.Tickets != 2 || frozen.Readers != 2 {
		t.Fatalf("FreezeState = %+v, want a frozen table with two readers", frozen)
	}
	if _, err := l.Admit("chunk-02", "reader-c", 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := l.RenewLease(first.TicketID, 300); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := l.AwaitWrite("chunk-01", 300); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("writer wait on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := l.Rotate(200); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen table = %v, want ErrFrozen", err)
	}
	drained, err := l.Settle(first.TicketID, 200)
	if err != nil {
		t.Fatalf("Settle on a frozen table: %v", err)
	}
	if drained.Readers != 1 {
		t.Fatalf("Settle = %+v, want the reader drained", drained)
	}
	if _, err := l.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := l.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running table", thawed)
	}
	admitRead(t, l, "chunk-02", "reader-c", 120)
	if view, ok := l.BlockInfo("chunk-02"); !ok || view.Readers != 1 {
		t.Fatalf("BlockInfo after thaw = %+v/%v, want the new reader", view, ok)
	}
	if _, err := l.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := l.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and three admissions", stats)
	}
}

// Rotation scenarios: a new generation flushes blocks and slots, and admission
// restarts at the first ticket of the new generation.
func TestRotateFlushesGeneration(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	settled := admitRead(t, l, "chunk-01", "reader-a", 200)
	admitRead(t, l, "chunk-02", "reader-b", 200)
	if _, err := l.Settle(settled.TicketID, 100); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := l.Rotate(500)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Now != 500 || view.Generation != 2 || view.Blocks != 2 || view.Tickets != 2 || view.Budget != 12 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed blocks", view)
	}
	if got := l.Generation(); got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
	if list := l.ListBlocks(); len(list) != 0 {
		t.Fatalf("ListBlocks = %+v, want none after rotation", list)
	}
	budget := l.ReadBudget()
	if budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 12 || budget.Tickets != 0 {
		t.Fatalf("ReadBudget = %+v, want a clean generation two budget", budget)
	}
	if _, err := l.Settle(settled.TicketID, 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of a flushed ticket = %v, want ErrTicketMissing", err)
	}
	fresh := admitRead(t, l, "chunk-01", "reader-a", 200)
	if fresh.Generation != 2 || fresh.TicketID != "chunk-01#1" {
		t.Fatalf("Admit after rotation = %+v, want the first ticket of generation two", fresh)
	}
	if stats := l.Stats(); stats.Rotated != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one rotation and three admissions", stats)
	}
}

// Renewal and release scenarios: a lease can be extended, abandoned or settled
// exactly once.
func TestRenewAndReleaseReadLease(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	ticket := admitRead(t, l, "chunk-01", "reader-a", 120)
	renewed, err := l.RenewLease(ticket.TicketID, 900)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.Deadline != 900 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("RenewLease = %+v, want the deadline moved to 900", renewed)
	}
	if _, err := l.RenewLease(ticket.TicketID, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal to frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := l.RenewLease("chunk-01#9", 100); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	released, err := l.ReleaseLease(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseLease: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.HolderID != "reader-a" {
		t.Fatalf("ReleaseLease = %+v, want the released ticket", released)
	}
	if _, ok := l.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if view, ok := l.BlockInfo("chunk-01"); !ok || view.Readers != 0 || view.Tickets != 0 {
		t.Fatalf("BlockInfo after release = %+v/%v, want no readers", view, ok)
	}
	if budget := l.ReadBudget(); budget.Used != 0 || budget.Remaining != 12 {
		t.Fatalf("ReadBudget = %+v, want the slot returned", budget)
	}
	if _, err := l.ReleaseLease(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("repeated release = %v, want ErrTicketMissing", err)
	}
	settled := admitRead(t, l, "chunk-02", "reader-b", 120)
	if _, err := l.Settle(settled.TicketID, 100); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := l.ReleaseLease(settled.TicketID); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("release of a settled ticket = %v, want ErrTicketSettled", err)
	}
	if stats := l.Stats(); stats.Released != 1 || stats.Settled != 1 {
		t.Fatalf("Stats = %+v, want one release and one settlement", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous table untouched.
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	settled := admitRead(t, l, "chunk-01", "reader-a", 200)
	live := admitRead(t, l, "chunk-01", "reader-b", 300)
	if _, err := l.Settle(settled.TicketID, 100); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := l.AwaitWrite("chunk-01", 400); err != nil {
		t.Fatalf("AwaitWrite: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	target := impl.NewBlockReadLease(impl.LeasePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != l.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, l.Policy())
	}
	if got := target.Generation(); got != 1 {
		t.Fatalf("Generation after restore = %d, want 1", got)
	}
	if target.Frozen() {
		t.Fatal("Frozen after restore = true, want a running table")
	}
	view, ok := target.BlockInfo("chunk-01")
	if !ok || view.Readers != 1 || view.Waiters != 1 || view.Settled != 1 || view.Tickets != 2 {
		t.Fatalf("BlockInfo after restore = %+v/%v, want the shared block continued", view, ok)
	}
	if ticket, ok := target.TicketInfo(settled.TicketID); !ok || !ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the settled ticket", ticket, ok)
	}
	granted, err := target.Settle(live.TicketID, 150)
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if !granted.Granted || granted.Readers != 0 {
		t.Fatalf("Settle after restore = %+v, want the queued writer granted", granted)
	}
	if budget := target.ReadBudget(); budget.Used != 0 || budget.Tickets != 2 {
		t.Fatalf("ReadBudget after restore = %+v, want the slot returned", budget)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	ticket := admitRead(t, l, "chunk-01", "reader-a", 200)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewBlockReadLease(leasePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-lease-table"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.ReadBudget(); budget.Used != 1 || budget.Tickets != 1 {
			t.Fatalf("ReadBudget after payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different block keys; the same key is exercised
// only by sequential admission tests.
func TestConcurrentDistinctBlocksAdmitIndependently(t *testing.T) {
	l := impl.NewBlockReadLease(leasePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			blockID := fmt.Sprintf("chunk-%02d", n)
			ticket, err := l.Admit(blockID, fmt.Sprintf("reader-%02d", n), 120)
			if err != nil {
				errs[n] = err
				return
			}
			_, errs[n] = l.Settle(ticket.TicketID, 100)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("reader %d: %v", i, err)
		}
	}
	if list := l.ListBlocks(); len(list) != writers {
		t.Fatalf("ListBlocks = %+v, want %d blocks", list, writers)
	}
	if budget := l.ReadBudget(); budget.Used != 0 || budget.Tickets != writers {
		t.Fatalf("ReadBudget = %+v, want every slot returned", budget)
	}
	if stats := l.Stats(); stats.Admitted != writers || stats.Settled != writers {
		t.Fatalf("Stats = %+v, want %d admissions and settlements", stats, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideBlockReadLeaseMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 40
	for _, total := range []int{30000, 60000} {
		policy := impl.LeasePolicy{
			MaxBlocks:      total,
			MaxTickets:     total,
			MaxReaders:     total,
			MaxWaiters:     8,
			MaxLeaseFrames: 1 << 30,
			MaxCompares:    maxCompare,
		}
		l := impl.NewBlockReadLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			blockID := fmt.Sprintf("blk-%07d", i)
			if _, err := l.Admit(blockID, "reader", 1000); err != nil {
				t.Fatalf("%d blocks: Admit(%q): %v", total, blockID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d blocks use %d bytes, want at most 48 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("blk-%07d#1", i%total)
			start := time.Now()
			view, err := l.Settle(ticketID, 1000)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d blocks: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d blocks: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 200*time.Microsecond {
			t.Fatalf("%d blocks p99 settle = %v, want at most 200us", total, p99)
		}
		if stats := l.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d blocks: Stats = %+v, want every block counted", total, stats)
		}
	}
}
