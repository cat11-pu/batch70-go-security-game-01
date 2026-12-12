package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-save-request-lease"
)

func leasePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxSlots:      8,
		MaxTickets:    16,
		ByteBudget:    1 << 20,
		MaxWriteBytes: 4096,
		MaxDeadline:   600,
		CompareBudget: 64,
	}
}

func admitLease(t *testing.T, l *impl.SaveRequestLease, slotID, holderID string, deadline int) impl.LeaseView {
	t.Helper()
	view, err := l.Admit(slotID, holderID, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d): %v", slotID, holderID, deadline, err)
	}
	return view
}

func beginWrite(t *testing.T, l *impl.SaveRequestLease, slotID, holderID string, bytes int) impl.WriteTicket {
	t.Helper()
	ticket, err := l.BeginWrite(slotID, holderID, bytes)
	if err != nil {
		t.Fatalf("BeginWrite(%q,%q,%d): %v", slotID, holderID, bytes, err)
	}
	return ticket
}

func settleWrite(t *testing.T, l *impl.SaveRequestLease, ticketID string) impl.WriteReceipt {
	t.Helper()
	receipt, err := l.Settle(ticketID)
	if err != nil {
		t.Fatalf("Settle(%q): %v", ticketID, err)
	}
	return receipt
}

func TestApplyPolicyAdoptsLeaseBounds(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	want := impl.LeasePolicy{
		MaxSlots:      16,
		MaxTickets:    32,
		ByteBudget:    1 << 21,
		MaxWriteBytes: 8192,
		MaxDeadline:   1200,
		CompareBudget: 32,
	}
	if err := l.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	noBudget := want
	noBudget.ByteBudget = 0
	if err := l.ApplyPolicy(noBudget); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero byte budget = %v, want ErrInvalidArgument", err)
	}
	noBytes := want
	noBytes.MaxWriteBytes = 0
	if err := l.ApplyPolicy(noBytes); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero write ceiling = %v, want ErrInvalidArgument", err)
	}
	if got := l.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := l.ListLeases(); len(list) != 0 {
		t.Fatalf("ListLeases() = %+v, want none", list)
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitGrantsOneHolderPerSlot(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	view := admitLease(t, l, "slot-01", "alice", 50)
	want := impl.LeaseView{
		SlotID:     "slot-01",
		HolderID:   "alice",
		Deadline:   50,
		Generation: 1,
		Held:       true,
	}
	if view != want {
		t.Fatalf("Admit = %+v, want %+v", view, want)
	}
	if _, err := l.Admit("slot-01", "bob", 60); !errors.Is(err, impl.ErrSlotHeld) {
		t.Fatalf("second holder on the same slot = %v, want ErrSlotHeld", err)
	}
	if _, err := l.Admit("slot-01", "alice", 60); !errors.Is(err, impl.ErrSlotHeld) {
		t.Fatalf("the same holder renewed through admission = %v, want ErrSlotHeld", err)
	}
	if _, err := l.Admit("", "alice", 50); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty slot identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("slot-03", "", 50); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty holder identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("slot-03", "alice", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("deadline at zero = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("slot-03", "alice", 601); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("deadline beyond the policy window = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("slot-02", "alice", 60); err != nil {
		t.Fatalf("the same holder on another slot = %v, want no error", err)
	}
	if stats := l.Stats(); stats.Admitted != 2 || stats.Rejected != 6 || stats.Slots != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and six rejected", stats)
	}
}

func TestRenewExtendsOnlyHolderLease(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "slot-01", "alice", 50)
	view, err := l.Renew("slot-01", "alice", 80)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if view.Deadline != 80 || view.HolderID != "alice" {
		t.Fatalf("Renew = %+v, want the deadline moved to 80", view)
	}
	if _, err := l.Renew("slot-01", "bob", 90); !errors.Is(err, impl.ErrHolderMismatch) {
		t.Fatalf("renewal by another holder = %v, want ErrHolderMismatch", err)
	}
	if _, err := l.Renew("slot-01", "alice", 70); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("renewal behind the current deadline = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Renew("slot-01", "alice", 601); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("renewal beyond the policy window = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Renew("ghost", "alice", 80); !errors.Is(err, impl.ErrSlotMissing) {
		t.Fatalf("renewal of an unknown slot = %v, want ErrSlotMissing", err)
	}
	if stats := l.Stats(); stats.Renewed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want one renewal", stats)
	}
}

func TestReleaseFreesSlotForNextHolder(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "slot-01", "alice", 50)
	if _, err := l.Release("slot-01", "bob"); !errors.Is(err, impl.ErrHolderMismatch) {
		t.Fatalf("release by another holder = %v, want ErrHolderMismatch", err)
	}
	view, err := l.Release("slot-01", "alice")
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if view.Held || view.HolderID != "" || view.Writes != 0 {
		t.Fatalf("Release = %+v, want a free slot", view)
	}
	admitLease(t, l, "slot-01", "bob", 60)
	if _, err := l.Release("slot-01", "bob"); err != nil {
		t.Fatalf("second Release: %v", err)
	}
	if _, err := l.Release("slot-01", "bob"); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("release of a free slot = %v, want ErrLeaseExpired", err)
	}
	if _, err := l.Release("ghost", "bob"); !errors.Is(err, impl.ErrSlotMissing) {
		t.Fatalf("release of an unknown slot = %v, want ErrSlotMissing", err)
	}
	if stats := l.Stats(); stats.Released != 2 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want two releases", stats)
	}
}

func TestBeginWriteRequiresCurrentHolder(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "slot-01", "alice", 100)
	ticket := beginWrite(t, l, "slot-01", "alice", 2048)
	want := impl.WriteTicket{
		TicketID:   "slot-01#1",
		SlotID:     "slot-01",
		HolderID:   "alice",
		Bytes:      2048,
		Deadline:   100,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("BeginWrite = %+v, want %+v", ticket, want)
	}
	if _, err := l.BeginWrite("slot-01", "bob", 100); !errors.Is(err, impl.ErrHolderMismatch) {
		t.Fatalf("write by another holder = %v, want ErrHolderMismatch", err)
	}
	if _, err := l.BeginWrite("ghost", "alice", 100); !errors.Is(err, impl.ErrSlotMissing) {
		t.Fatalf("write on an unknown slot = %v, want ErrSlotMissing", err)
	}
	if _, err := l.BeginWrite("slot-01", "alice", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-byte write = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.BeginWrite("slot-01", "alice", -4); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative write = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.BeginWrite("slot-01", "alice", 5000); !errors.Is(err, impl.ErrByteLimit) {
		t.Fatalf("write beyond the ticket ceiling = %v, want ErrByteLimit", err)
	}
	second := beginWrite(t, l, "slot-01", "alice", 1024)
	if second.TicketID != "slot-01#2" {
		t.Fatalf("second ticket identifier = %q, want slot-01#2", second.TicketID)
	}
	if stats := l.Stats(); stats.Issued != 2 || stats.Tickets != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want two issued tickets and five rejections", stats)
	}
}

func TestSettleCommitsWriteOnce(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "slot-01", "alice", 100)
	ticket := beginWrite(t, l, "slot-01", "alice", 2048)
	receipt := settleWrite(t, l, ticket.TicketID)
	want := impl.WriteReceipt{
		TicketID:        "slot-01#1",
		SlotID:          "slot-01",
		HolderID:        "alice",
		Bytes:           2048,
		SettledBytes:    2048,
		BudgetUsed:      2048,
		BudgetRemaining: (1 << 20) - 2048,
		Generation:      1,
		Settled:         1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if _, err := l.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := l.Settle("slot-01#9"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	view, ok := l.LeaseInfo("slot-01")
	if !ok || view.SettledBytes != 2048 || view.Writes != 0 || !view.Held {
		t.Fatalf("LeaseInfo = %+v/%v, want 2048 settled bytes under a held lease", view, ok)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Bytes != 2048 {
		t.Fatalf("Stats() = %+v, want one settlement of 2048 bytes", stats)
	}
}

func TestBeginWriteRejectsOverBudget(t *testing.T) {
	policy := leasePolicy()
	policy.ByteBudget = 3000
	policy.MaxWriteBytes = 4096
	l := impl.NewSaveRequestLease(policy)
	admitLease(t, l, "slot-01", "alice", 100)
	first := beginWrite(t, l, "slot-01", "alice", 2048)
	if _, err := l.BeginWrite("slot-01", "alice", 2048); !errors.Is(err, impl.ErrByteLimit) {
		t.Fatalf("write over the shared budget = %v, want ErrByteLimit", err)
	}
	if _, err := l.BeginWrite("slot-01", "alice", 4095); !errors.Is(err, impl.ErrByteLimit) {
		t.Fatalf("second write over the shared budget = %v, want ErrByteLimit", err)
	}
	settleWrite(t, l, first.TicketID)
	if _, err := l.BeginWrite("slot-01", "alice", 2048); !errors.Is(err, impl.ErrByteLimit) {
		t.Fatalf("write over the settled budget = %v, want ErrByteLimit", err)
	}
	last := beginWrite(t, l, "slot-01", "alice", 900)
	if last.Bytes != 900 {
		t.Fatalf("write inside the remaining budget = %+v, want 900 bytes", last)
	}
	if stats := l.Stats(); stats.Issued != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two issued tickets and three rejections", stats)
	}
}

func TestExpireReleasesTimedOutLease(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "slot-01", "alice", 20)
	first := beginWrite(t, l, "slot-01", "alice", 1000)
	admitLease(t, l, "slot-02", "bob", 60)
	second := beginWrite(t, l, "slot-02", "bob", 500)
	report, err := l.Expire(30)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Released != 1 || report.Expired != 1 || report.Slots != 1 || report.Bytes != 1000 {
		t.Fatalf("Expire = %+v, want one lease and one ticket expired", report)
	}
	view, ok := l.LeaseInfo("slot-01")
	if !ok || view.Held {
		t.Fatalf("LeaseInfo = %+v/%v, want the expired lease free", view, ok)
	}
	expired, ok := l.TicketInfo(first.TicketID)
	if !ok || !expired.Expired {
		t.Fatalf("TicketInfo = %+v/%v, want the expired ticket", expired, ok)
	}
	if _, err := l.Settle(first.TicketID); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("settlement of an expired ticket = %v, want ErrTicketExpired", err)
	}
	if held, ok := l.LeaseInfo("slot-02"); !ok || !held.Held {
		t.Fatalf("LeaseInfo = %+v/%v, want the live lease kept", held, ok)
	}
	again, err := l.Expire(30)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Released != 0 || again.Expired != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to release", again)
	}
	final, err := l.Expire(61)
	if err != nil {
		t.Fatalf("final Expire: %v", err)
	}
	if final.Released != 1 || final.Expired != 1 || final.Slots != 0 {
		t.Fatalf("final Expire = %+v, want the second lease released", final)
	}
	if _, err := l.Settle(second.TicketID); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("settlement of the second expired ticket = %v, want ErrTicketExpired", err)
	}
	if stats := l.Stats(); stats.Expired != 2 || stats.Released != 2 || stats.Bytes != 1500 {
		t.Fatalf("Stats() = %+v, want two expired tickets and 1500 released bytes", stats)
	}
}

func TestRotateDropsOldGenerationLeases(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "slot-01", "alice", 100)
	ticket := beginWrite(t, l, "slot-01", "alice", 1000)
	report, err := l.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Released != 1 || report.Expired != 1 || report.Slots != 0 || report.Bytes != 1000 {
		t.Fatalf("Rotate = %+v, want generation two with one lease released", report)
	}
	if _, ok := l.LeaseInfo("slot-01"); ok {
		t.Fatal("LeaseInfo still reports an old-generation slot")
	}
	if _, ok := l.TicketInfo(ticket.TicketID); ok {
		t.Fatal("TicketInfo still reports an old-generation ticket")
	}
	if _, err := l.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := l.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := l.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	fresh := admitLease(t, l, "slot-01", "alice", 100)
	if fresh.Generation != 2 || !fresh.Held {
		t.Fatalf("Admit after rotate = %+v, want a held generation two lease", fresh)
	}
	if stats := l.Stats(); stats.Rotated != 1 || stats.Slots != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one live slot", stats)
	}
}

func TestFreezeThawBlocksAndResumesWrites(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "slot-01", "alice", 100)
	ticket := beginWrite(t, l, "slot-01", "alice", 1000)
	view, err := l.FreezeState("slot-01")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || !view.Held {
		t.Fatalf("FreezeState = %+v, want a frozen slot with its lease", view)
	}
	if _, err := l.Admit("slot-01", "bob", 200); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("Admit on a frozen slot = %v, want ErrSlotFrozen", err)
	}
	if _, err := l.Renew("slot-01", "alice", 200); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("Renew on a frozen slot = %v, want ErrSlotFrozen", err)
	}
	if _, err := l.BeginWrite("slot-01", "alice", 500); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("BeginWrite on a frozen slot = %v, want ErrSlotFrozen", err)
	}
	if _, err := l.Settle(ticket.TicketID); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("Settle on a frozen slot = %v, want ErrSlotFrozen", err)
	}
	if _, err := l.FreezeState("slot-01"); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("second FreezeState = %v, want ErrSlotFrozen", err)
	}
	if _, err := l.FreezeState("ghost"); !errors.Is(err, impl.ErrSlotMissing) {
		t.Fatalf("FreezeState on an unknown slot = %v, want ErrSlotMissing", err)
	}
	thawed, err := l.ThawState("slot-01")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || !thawed.Held {
		t.Fatalf("ThawState = %+v, want the held lease resumed", thawed)
	}
	receipt := settleWrite(t, l, ticket.TicketID)
	if receipt.Bytes != 1000 {
		t.Fatalf("Settle after thaw = %+v, want 1000 bytes", receipt)
	}
	beginWrite(t, l, "slot-01", "alice", 500)
	if _, err := l.ThawState("slot-01"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen slot = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.ThawState("ghost"); !errors.Is(err, impl.ErrSlotMissing) {
		t.Fatalf("ThawState on an unknown slot = %v, want ErrSlotMissing", err)
	}
	if stats := l.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Settled != 1 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and one settlement", stats)
	}
}

func TestLeaseInfoAndListOrder(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "slot-09", "carol", 100)
	admitLease(t, l, "slot-02", "alice", 100)
	admitLease(t, l, "slot-05", "alice", 100)
	list := l.ListLeases()
	if len(list) != 3 {
		t.Fatalf("ListLeases returned %d slots, want 3", len(list))
	}
	want := []string{"slot-02", "slot-05", "slot-09"}
	for i, id := range want {
		if list[i].SlotID != id {
			t.Fatalf("ListLeases[%d] = %q, want %q", i, list[i].SlotID, id)
		}
	}
	alice := l.HolderLeases("alice")
	if len(alice) != 2 || alice[0].SlotID != "slot-02" || alice[1].SlotID != "slot-05" {
		t.Fatalf("HolderLeases(alice) = %+v, want slot-02 and slot-05", alice)
	}
	if ghosts := l.HolderLeases("ghost"); len(ghosts) != 0 {
		t.Fatalf("HolderLeases(ghost) = %+v, want none", ghosts)
	}
	first := beginWrite(t, l, "slot-09", "carol", 128)
	beginWrite(t, l, "slot-05", "alice", 256)
	tickets, err := l.TicketsFor("slot-09")
	if err != nil || len(tickets) != 1 || tickets[0].TicketID != first.TicketID {
		t.Fatalf("TicketsFor = %+v/%v, want the carol ticket", tickets, err)
	}
	pending, err := l.Pending("slot-05")
	if err != nil || len(pending) != 1 || pending[0].Settled {
		t.Fatalf("Pending = %+v/%v, want one unsettled ticket", pending, err)
	}
	if _, err := l.TicketsFor("ghost"); !errors.Is(err, impl.ErrSlotMissing) {
		t.Fatalf("TicketsFor on an unknown slot = %v, want ErrSlotMissing", err)
	}
}

func TestCaptureRestoreKeepsLeaseState(t *testing.T) {
	src := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, src, "slot-01", "alice", 100)
	first := beginWrite(t, src, "slot-01", "alice", 1024)
	settleWrite(t, src, first.TicketID)
	pending := beginWrite(t, src, "slot-01", "alice", 512)
	admitLease(t, src, "slot-02", "bob", 200)
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewSaveRequestLease(impl.LeasePolicy{MaxSlots: 1, MaxTickets: 1, ByteBudget: 1, MaxWriteBytes: 1, MaxDeadline: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	view, ok := target.LeaseInfo("slot-01")
	if !ok || !view.Held || view.Deadline != 100 || view.SettledBytes != 1024 {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want the held lease with 1024 settled bytes", view, ok)
	}
	budget := target.SlotBudget()
	if budget.Held != 2 || budget.Pending != 1 || budget.BytesUsed != 1024 || budget.ByteLimit != (1<<20) {
		t.Fatalf("SlotBudget after restore = %+v, want two held slots and 1024 used bytes", budget)
	}
	receipt, err := target.Settle(pending.TicketID)
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if receipt.BudgetUsed != 1536 || receipt.BudgetRemaining != (1<<20)-1536 {
		t.Fatalf("Settle after restore = %+v, want 1536 used bytes", receipt)
	}
	if stats := target.Stats(); stats.Admitted != 2 || stats.Settled != 2 || stats.Tickets != 2 {
		t.Fatalf("Stats after restore = %+v, want two admissions and two settlements", stats)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	admitLease(t, l, "keep", "alice", 100)
	ticket := beginWrite(t, l, "keep", "alice", 700)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-save-lease"),
		[]byte("{"),
		[]byte(`{"slots":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := l.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := l.LeaseInfo("keep")
		if !ok || !view.Held || view.Writes != 1 || view.SettledBytes != 0 {
			t.Fatalf("LeaseInfo after payload %d = %+v/%v, want the untouched lease", i, view, ok)
		}
		stored, ok := l.TicketInfo(ticket.TicketID)
		if !ok || stored.Settled || stored.Expired {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the untouched ticket", i, stored, ok)
		}
		if stats := l.Stats(); stats.Admitted != 1 || stats.Issued != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestConcurrentDistinctSlotsWriteIndependently(t *testing.T) {
	l := impl.NewSaveRequestLease(leasePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			slotID := fmt.Sprintf("slot-%02d", n)
			if _, err := l.Admit(slotID, "alice", 100); err != nil {
				errs[n] = err
				return
			}
			_, errs[n] = l.BeginWrite(slotID, "alice", 100)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: %v", i, err)
		}
	}
	if list := l.ListLeases(); len(list) != writers {
		t.Fatalf("ListLeases() = %+v, want %d slots", list, writers)
	}
	budget := l.SlotBudget()
	if budget.Held != writers || budget.Pending != writers || budget.BytesUsed != 0 || budget.ByteLimit != 1<<20 {
		t.Fatalf("SlotBudget() = %+v, want %d held slots and %d pending tickets", budget, writers, writers)
	}
	if stats := l.Stats(); stats.Issued != writers || stats.Admitted != writers {
		t.Fatalf("Stats() = %+v, want %d leases and %d tickets", stats, writers, writers)
	}
}

func TestWideLeaseCompareBudget(t *testing.T) {
	const slots = 60000
	const ticketsPerSlot = 2
	policy := impl.LeasePolicy{
		MaxSlots:      slots,
		MaxTickets:    slots * ticketsPerSlot,
		ByteBudget:    slots * ticketsPerSlot * 1024,
		MaxWriteBytes: 4096,
		MaxDeadline:   1 << 30,
		CompareBudget: 64,
	}
	l := impl.NewSaveRequestLease(policy)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for slot := 0; slot < slots; slot++ {
		slotID := fmt.Sprintf("slot-%05d", slot)
		holderID := fmt.Sprintf("holder-%05d", slot)
		if _, err := l.Admit(slotID, holderID, 1000); err != nil {
			t.Fatalf("%s: Admit: %v", slotID, err)
		}
		for i := 0; i < ticketsPerSlot; i++ {
			if _, err := l.BeginWrite(slotID, holderID, 1024); err != nil {
				t.Fatalf("%s: BeginWrite(%d): %v", slotID, i, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 64 MiB", slots*ticketsPerSlot, used)
	}

	const probes = 2000
	durations := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		ticketID := fmt.Sprintf("slot-%05d#1", i%slots)
		start := time.Now()
		receipt, err := l.Settle(ticketID)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("%s: Settle: %v", ticketID, err)
		}
		if receipt.Bytes != 1024 {
			t.Fatalf("%s: settled bytes = %d, want 1024", ticketID, receipt.Bytes)
		}
		used, limit := l.CompareBudget()
		if limit != int64(policy.CompareBudget) {
			t.Fatalf("%s: compare limit = %d, want %d", ticketID, limit, policy.CompareBudget)
		}
		if used <= 0 || used > limit {
			t.Fatalf("%s: settlement compared %d tickets, want 1..%d", ticketID, used, limit)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 700*time.Microsecond {
		t.Fatalf("p99 settlement = %v, want at most 700us", p99)
	}

	if stats := l.Stats(); stats.Admitted != slots || stats.Issued != slots*ticketsPerSlot || stats.Settled != probes {
		t.Fatalf("Stats() = %+v, want %d leases and %d tickets", stats, slots, slots*ticketsPerSlot)
	}
}
