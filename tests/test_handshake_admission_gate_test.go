package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-handshake-admission"
)

func handshakePolicy() impl.HandshakePolicy {
	return impl.HandshakePolicy{
		MaxPeers:    8,
		MaxLeases:   16,
		MaxPerPeer:  1,
		LeaseBudget: 1200,
		MaxLease:    600,
		MaxCompares: 64,
	}
}

func admitPeer(t *testing.T, g *impl.HandshakeAdmissionGate, peer string, reserved, deadline int) impl.LeaseView {
	t.Helper()
	lease, err := g.Admit(peer, reserved, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", peer, reserved, deadline, err)
	}
	return lease
}

func promoteLease(t *testing.T, g *impl.HandshakeAdmissionGate, leaseID string) impl.CompleteView {
	t.Helper()
	completed, err := g.CompleteHandshake(leaseID)
	if err != nil {
		t.Fatalf("CompleteHandshake(%q): %v", leaseID, err)
	}
	return completed
}

// Policy and admission scenarios: bounds are replaced atomically and one
// half-open lease is issued per peer on the current generation.
func TestApplyPolicyReplacesHandshakeBounds(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	next := impl.HandshakePolicy{
		MaxPeers:    12,
		MaxLeases:   24,
		MaxPerPeer:  2,
		LeaseBudget: 1800,
		MaxLease:    900,
		MaxCompares: 96,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	cases := []impl.HandshakePolicy{
		{MaxPeers: 0, MaxLeases: 16, MaxPerPeer: 1, LeaseBudget: 1200, MaxLease: 600, MaxCompares: 64},
		{MaxPeers: 8, MaxLeases: 0, MaxPerPeer: 1, LeaseBudget: 1200, MaxLease: 600, MaxCompares: 64},
		{MaxPeers: 8, MaxLeases: 16, MaxPerPeer: 0, LeaseBudget: 1200, MaxLease: 600, MaxCompares: 64},
		{MaxPeers: 8, MaxLeases: 16, MaxPerPeer: 1, LeaseBudget: 0, MaxLease: 600, MaxCompares: 64},
		{MaxPeers: 8, MaxLeases: 16, MaxPerPeer: 1, LeaseBudget: 1200, MaxLease: 0, MaxCompares: 64},
		{MaxPeers: 8, MaxLeases: 16, MaxPerPeer: 1, LeaseBudget: 1200, MaxLease: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != handshakePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesHalfOpenLeaseAndReservesBudget(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	lease := admitPeer(t, g, "peer-a", 100, 90)
	if lease.LeaseID == "" || lease.Peer != "peer-a" || lease.Reserved != 100 {
		t.Fatalf("Admit = %+v, want a half-open lease reserving 100", lease)
	}
	if lease.Consumed != 0 || lease.Deadline != 90 || lease.Generation != 1 || lease.Promoted {
		t.Fatalf("Admit = %+v, want a fresh generation one lease at deadline 90", lease)
	}
	info, ok := g.LeaseInfo(lease.LeaseID)
	if !ok || info.Peer != "peer-a" || info.Reserved != 100 || info.Promoted {
		t.Fatalf("LeaseInfo = %+v/%v, want the half-open lease", info, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1200 || budget.Used != 0 || budget.Remaining != 1200 || budget.Leases != 1 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the untouched handshake budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Leases != 1 || stats.Peers != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
	if got := g.HalfOpenLeases(); got != 1 {
		t.Fatalf("HalfOpenLeases = %d, want 1", got)
	}
	if got := g.PromotedTickets(); got != 0 {
		t.Fatalf("PromotedTickets = %d, want 0", got)
	}
	if got := g.PeerCount(); got != 1 {
		t.Fatalf("PeerCount = %d, want 1", got)
	}
	if got := g.OldestLeaseExpiry(); got != 90 {
		t.Fatalf("OldestLeaseExpiry = %d, want 90", got)
	}
}

func TestAdmitRejectsDuplicatePeerAndBadRanges(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	admitPeer(t, g, "peer-b", 80, 60)
	if _, err := g.Admit("peer-b", 40, 60); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("second lease on the same peer = %v, want ErrLeaseCap", err)
	}
	if _, err := g.Admit("", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty peer key = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("peer-c", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero reserved cost = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("peer-c", 40, 0); !errors.Is(err, impl.ErrLeaseRange) {
		t.Fatalf("deadline at tick zero = %v, want ErrLeaseRange", err)
	}
	if _, err := g.Admit("peer-c", 40, 601); !errors.Is(err, impl.ErrLeaseRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrLeaseRange", err)
	}
	if lease, ok := g.LeaseInfo("peer-c"); ok || lease.Reserved != 0 {
		t.Fatalf("LeaseInfo after rejected admissions = %+v/%v, want no lease", lease, ok)
	}
	if stats := g.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitRejectsBudgetExhausted(t *testing.T) {
	policy := handshakePolicy()
	policy.LeaseBudget = 100
	g := impl.NewHandshakeAdmissionGate(policy)
	first := admitPeer(t, g, "peer-d", 60, 60)
	if _, err := g.Admit("peer-e", 50, 60); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("lease over the remaining budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Leases != 1 || budget.Used != 0 || budget.Limit != 100 {
		t.Fatalf("Budget = %+v, want one lease and the original limit", budget)
	}
	if _, err := g.ReleaseLease(first.LeaseID); err != nil {
		t.Fatalf("ReleaseLease: %v", err)
	}
	if _, err := g.Admit("peer-e", 50, 60); err != nil {
		t.Fatalf("Admit after the budget returned: %v", err)
	}
}

// Promotion scenarios: a completed handshake produces one ticket, and an
// expired or promoted lease cannot be promoted again.
func TestCompleteHandshakePromotesLeaseOnce(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	lease := admitPeer(t, g, "peer-f", 100, 90)
	completed := promoteLease(t, g, lease.LeaseID)
	ticket := completed.Ticket
	if ticket.TicketID == "" || ticket.LeaseID != lease.LeaseID || ticket.Peer != "peer-f" {
		t.Fatalf("CompleteHandshake = %+v, want a ticket for the lease", completed)
	}
	if ticket.Cost != 100 || ticket.Consumed != 0 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("CompleteHandshake = %+v, want a fresh generation one ticket", completed)
	}
	if !completed.Lease.Promoted {
		t.Fatalf("CompleteHandshake lease = %+v, want it promoted", completed.Lease)
	}
	if info, ok := g.LeaseInfo(lease.LeaseID); !ok || !info.Promoted {
		t.Fatalf("LeaseInfo = %+v/%v, want the promoted lease", info, ok)
	}
	if _, err := g.CompleteHandshake(lease.LeaseID); !errors.Is(err, impl.ErrLeasePromoted) {
		t.Fatalf("second promotion = %v, want ErrLeasePromoted", err)
	}
	if _, err := g.CompleteHandshake("ghost#1"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("promotion of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if pending, err := g.PendingTickets(lease.LeaseID); err != nil || len(pending) != 1 {
		t.Fatalf("PendingTickets = %+v/%v, want the promoted ticket", pending, err)
	}
	if stats := g.Stats(); stats.Promoted != 1 || g.PromotedTickets() != 1 {
		t.Fatalf("Stats = %+v, want one promoted lease", stats)
	}
}

func TestCompleteHandshakeRejectsExpiredLease(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	lease := admitPeer(t, g, "peer-g", 100, 40)
	view := g.Expire(60)
	if view.Leases != 1 || view.Released != 100 {
		t.Fatalf("Expire = %+v, want the half-open lease released", view)
	}
	if _, err := g.CompleteHandshake(lease.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("promotion of an expired lease = %v, want ErrLeaseMissing", err)
	}
	if stats := g.Stats(); stats.Promoted != 0 {
		t.Fatalf("Stats = %+v, want no promotion after expiry", stats)
	}
}

// Settlement scenarios: cost is charged to the shared budget exactly once,
// overdrafts and replays leave the budget alone.
func TestSettleChargesSharedHandshakeBudget(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	lease := admitPeer(t, g, "peer-h", 100, 90)
	ticket := promoteLease(t, g, lease.LeaseID).Ticket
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
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 1160 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := g.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	lease := admitPeer(t, g, "peer-i", 50, 60)
	ticket := promoteLease(t, g, lease.LeaseID).Ticket
	if _, err := g.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket cost = %v, want ErrOverdraft", err)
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
	if budget := g.Budget(); budget.Used != 50 || budget.Remaining != 1150 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Lease maintenance scenarios: renewal moves the deadline, release returns the
// reservation, and a promoted lease stays out of the half-open set.
func TestRenewAndReleaseLease(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	lease := admitPeer(t, g, "peer-j", 70, 60)
	renewed, err := g.RenewLease(lease.LeaseID, 120)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.Deadline != 120 || renewed.LeaseID != lease.LeaseID {
		t.Fatalf("RenewLease = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := g.RenewLease(lease.LeaseID, 601); !errors.Is(err, impl.ErrLeaseRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrLeaseRange", err)
	}
	if _, err := g.RenewLease("ghost#1", 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	released, err := g.ReleaseLease(lease.LeaseID)
	if err != nil {
		t.Fatalf("ReleaseLease: %v", err)
	}
	if released.Reserved != 70 || released.LeaseID != lease.LeaseID {
		t.Fatalf("ReleaseLease = %+v, want the released lease", released)
	}
	if _, ok := g.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the released lease", lease.LeaseID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1200 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want the release to return the reservation", budget)
	}
	if _, err := g.ReleaseLease(lease.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("released lease repeated = %v, want ErrLeaseMissing", err)
	}
	promoted := admitPeer(t, g, "peer-k", 40, 60)
	promoteLease(t, g, promoted.LeaseID)
	if _, err := g.ReleaseLease(promoted.LeaseID); !errors.Is(err, impl.ErrLeasePromoted) {
		t.Fatalf("release of a promoted lease = %v, want ErrLeasePromoted", err)
	}
}

func TestExpireClearsHalfOpenLeases(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	half := admitPeer(t, g, "peer-l", 30, 40)
	live := admitPeer(t, g, "peer-m", 70, 90)
	ticket := promoteLease(t, g, live.LeaseID).Ticket
	view := g.Expire(60)
	if view.Now != 60 || view.Leases != 1 || view.Tickets != 0 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one half-open lease released", view)
	}
	if _, ok := g.LeaseInfo(half.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", half.LeaseID)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a live completion ticket", ticket.TicketID)
	}
	if got := g.HalfOpenLeases(); got != 1 {
		t.Fatalf("HalfOpenLeases = %d, want the promoted lease to stay out of the half-open set", got)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1200 || budget.Leases != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released reservation back", budget)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	lease := admitPeer(t, g, "peer-n", 80, 120)
	ticket := promoteLease(t, g, lease.LeaseID).Ticket
	view := g.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1200 {
		t.Fatalf("Rotate = %+v, want generation two and one released lease", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if _, err := g.CompleteHandshake(lease.LeaseID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("promotion of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1200 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := admitPeer(t, g, "peer-n", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawRejectsNewHandshakes(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	frozen, err := g.FreezeState("tls-drain")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "tls-drain" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if _, err := g.Admit("peer-o", 40, 60); !errors.Is(err, impl.ErrFrozen) {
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
	lease := admitPeer(t, g, "peer-o", 40, 60)
	if lease.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", lease)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous leases untouched.
func TestSnapshotRestoreKeepsHandshakeState(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	first := admitPeer(t, g, "peer-p", 100, 90)
	second := admitPeer(t, g, "peer-q", 60, 120)
	firstTicket := promoteLease(t, g, first.LeaseID).Ticket
	secondTicket := promoteLease(t, g, second.LeaseID).Ticket
	if _, err := g.Settle(firstTicket.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewHandshakeAdmissionGate(impl.HandshakePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1160 || budget.Limit != 1200 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.TicketInfo(firstTicket.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(secondTicket.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	lease := admitPeer(t, g, "peer-r", 100, 90)
	ticket := promoteLease(t, g, lease.LeaseID).Ticket
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewHandshakeAdmissionGate(handshakePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-handshake-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Leases != 1 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous leases", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct peer keys; the same peer key is exercised
// only by sequential admission tests.
func TestConcurrentDistinctPeersHandshakeIndependently(t *testing.T) {
	g := impl.NewHandshakeAdmissionGate(handshakePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("peer-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if leases := g.ListLeases(); len(leases) != writers {
		t.Fatalf("ListLeases = %+v, want %d leases", leases, writers)
	}
	if got := g.HalfOpenLeases(); got != writers {
		t.Fatalf("HalfOpenLeases = %d, want %d", got, writers)
	}
	if budget := g.Budget(); budget.Leases != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no settlement", budget, writers)
	}
}

// Wide scale: admission, promotion and settlement must stay inside the p99,
// memory and comparison budgets at both target sizes.
func TestWideHandshakeAdmissionMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 12
	for _, total := range []int{80000, 160000} {
		policy := impl.HandshakePolicy{
			MaxPeers:    total,
			MaxLeases:   total,
			MaxPerPeer:  1,
			LeaseBudget: total * 3,
			MaxLease:    1 << 30,
			MaxCompares: maxCompare,
		}
		g := impl.NewHandshakeAdmissionGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			peer := fmt.Sprintf("peer-%07d", i)
			lease, err := g.Admit(peer, 2, 1000)
			if err != nil {
				t.Fatalf("%d leases: Admit(%q): %v", total, peer, err)
			}
			if _, err := g.CompleteHandshake(lease.LeaseID); err != nil {
				t.Fatalf("%d leases: CompleteHandshake(%q): %v", total, lease.LeaseID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 104<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 104 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("peer-%07d#1", i%total)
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
		if p99 > 380*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 380us", total, p99)
		}
		if _, limit := g.CompareBudget(); limit != maxCompare {
			t.Fatalf("%d tickets: CompareBudget limit = %d, want %d", total, limit, maxCompare)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) || stats.Promoted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
