package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-conn-pool-lease"
)

func connPoolPolicy() impl.ConnPolicy {
	return impl.ConnPolicy{
		MaxConns:    8,
		MaxTickets:  16,
		MaxPerConn:  2,
		MaxUnits:    1000,
		MaxDeadline: 600,
		MaxCompare:  24,
	}
}

func borrowConn(t *testing.T, p *impl.ConnPoolLease, connID string, units, deadline int) impl.LeaseView {
	t.Helper()
	lease, err := p.Admit(connID, units, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", connID, units, deadline, err)
	}
	return lease
}

func findConn(t *testing.T, views []impl.ConnView, connID string) impl.ConnView {
	t.Helper()
	for _, view := range views {
		if view.ConnID == connID {
			return view
		}
	}
	t.Fatalf("connection key %q missing from %+v", connID, views)
	return impl.ConnView{}
}

// Policy scenarios cover adopting new bounds and rejecting unusable ones.
func TestApplyPolicyAdoptsConnBounds(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	next := impl.ConnPolicy{
		MaxConns:    12,
		MaxTickets:  24,
		MaxPerConn:  3,
		MaxUnits:    1500,
		MaxDeadline: 900,
		MaxCompare:  32,
	}
	if err := p.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := p.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	if budget := p.Budget(); budget.Capacity != 1500 || budget.Remaining != 1500 {
		t.Fatalf("Budget = %+v, want the new capacity", budget)
	}
	if got := p.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	broken := []impl.ConnPolicy{
		{MaxConns: 0, MaxTickets: 16, MaxPerConn: 2, MaxUnits: 1000, MaxDeadline: 600, MaxCompare: 24},
		{MaxConns: 8, MaxTickets: 0, MaxPerConn: 2, MaxUnits: 1000, MaxDeadline: 600, MaxCompare: 24},
		{MaxConns: 8, MaxTickets: 16, MaxPerConn: 0, MaxUnits: 1000, MaxDeadline: 600, MaxCompare: 24},
		{MaxConns: 8, MaxTickets: 16, MaxPerConn: 2, MaxUnits: 0, MaxDeadline: 600, MaxCompare: 24},
		{MaxConns: 8, MaxTickets: 16, MaxPerConn: 2, MaxUnits: 1000, MaxDeadline: 0, MaxCompare: 24},
		{MaxConns: 8, MaxTickets: 16, MaxPerConn: 2, MaxUnits: 1000, MaxDeadline: 600, MaxCompare: 0},
	}
	for i, policy := range broken {
		if err := p.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := p.Policy(); got != connPoolPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// Admission scenarios: a lease reserves units, and over-capacity, duplicate
// or out-of-range requests leave the pool untouched.
func TestAdmitReservesUnitsAndIssuesLease(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	lease := borrowConn(t, p, "edge-a", 30, 120)
	want := impl.LeaseView{
		TicketID:   "edge-a#1",
		ConnID:     "edge-a",
		Units:      30,
		Deadline:   120,
		Generation: 1,
		State:      impl.LeaseIssued,
	}
	if lease != want {
		t.Fatalf("Admit = %+v, want %+v", lease, want)
	}
	conn, ok := p.ConnInfo("edge-a")
	if !ok || conn.ConnID != "edge-a" || conn.Generation != 1 || conn.Leases != 1 || conn.Reserved != 30 || conn.Frozen {
		t.Fatalf("ConnInfo = %+v/%v, want one live lease holding 30 units", conn, ok)
	}
	budget := p.Budget()
	if budget.Capacity != 1000 || budget.Used != 30 || budget.Remaining != 970 || budget.Generation != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want thirty units reserved", budget)
	}
	if stats := p.Stats(); stats.Conns != 1 || stats.Tickets != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
	used, limit := p.CompareBudget()
	if limit != 24 || used < 1 || used > limit {
		t.Fatalf("CompareBudget = %d/%d, want 1..24 under a ceiling of 24", used, limit)
	}
}

func TestAdmitRejectsOverCapacityAndBadRanges(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	borrowConn(t, p, "edge-a", 10, 60)
	borrowConn(t, p, "edge-a", 10, 60)
	if _, err := p.Admit("edge-a", 10, 60); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("third lease on one key = %v, want ErrLeaseCap", err)
	}
	if _, err := p.Admit("", 10, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty connection key = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.Admit("edge-b", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero units = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.Admit("edge-b", 10, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := p.Admit("edge-b", 10, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := p.Admit("edge-b", 1200, 60); !errors.Is(err, impl.ErrUnitsExceeded) {
		t.Fatalf("units over the pool share = %v, want ErrUnitsExceeded", err)
	}
	if _, ok := p.ConnInfo("edge-b"); ok {
		t.Fatal("a rejected admission created a connection key")
	}
	budget := p.Budget()
	if budget.Used != 20 || budget.Remaining != 980 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want only the two admitted leases", budget)
	}
	if stats := p.Stats(); stats.Rejected != 6 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want six rejections and two admissions", stats)
	}
}

// Settlement scenarios: closing a lease returns the whole reservation and a
// used share is recorded only in the report.
func TestSettleReturnsWholeReservation(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	lease := borrowConn(t, p, "edge-a", 40, 90)
	settled, err := p.Settle(lease.TicketID, 15)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.TicketID != lease.TicketID || settled.ConnID != "edge-a" || settled.Units != 40 || settled.Used != 15 || settled.Released != 25 || settled.Remaining != 1000 || settled.Generation != 1 {
		t.Fatalf("Settle = %+v, want forty units closed with fifteen used", settled)
	}
	if budget := p.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the whole reservation back", budget)
	}
	conn, ok := p.ConnInfo("edge-a")
	if !ok || conn.Leases != 0 || conn.Reserved != 0 {
		t.Fatalf("ConnInfo = %+v/%v, want the key idle after settlement", conn, ok)
	}
	if ticket, ok := p.TicketInfo(lease.TicketID); !ok || ticket.State != impl.LeaseSettled {
		t.Fatalf("TicketInfo = %+v/%v, want a settled lease", ticket, ok)
	}
	if stats := p.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settlement and a non-zero compare count", stats)
	}
}

func TestSettleRejectsReplayAndOverUse(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	lease := borrowConn(t, p, "edge-a", 50, 60)
	if _, err := p.Settle(lease.TicketID, 70); !errors.Is(err, impl.ErrUnitsExceeded) {
		t.Fatalf("settlement over the lease units = %v, want ErrUnitsExceeded", err)
	}
	if _, err := p.Settle(lease.TicketID, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative used units = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.Settle("ghost#1", 1); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := p.Settle(lease.TicketID, 50); err != nil {
		t.Fatalf("settlement at the lease units: %v", err)
	}
	if _, err := p.Settle(lease.TicketID, 10); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if budget := p.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want rejected settlements to leave it alone", budget)
	}
}

func TestReleaseTicketReturnsUnitsWithoutSettlement(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	lease := borrowConn(t, p, "edge-a", 35, 60)
	released, err := p.ReleaseTicket(lease.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.State != impl.LeaseReleased || released.Units != 35 {
		t.Fatalf("ReleaseTicket = %+v, want the released lease", released)
	}
	if budget := p.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return every unit", budget)
	}
	if _, err := p.ReleaseTicket(lease.TicketID); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("repeated release = %v, want ErrLeaseReleased", err)
	}
	if _, err := p.Settle(lease.TicketID, 1); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("settlement after release = %v, want ErrLeaseReleased", err)
	}
	if stats := p.Stats(); stats.Released != 1 || stats.Settled != 0 {
		t.Fatalf("Stats = %+v, want one release and no settlement", stats)
	}
}

// Renewal scenarios: the deadline only moves forward inside the policy window.
func TestRenewMovesDeadlineInsidePolicyWindow(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	lease := borrowConn(t, p, "edge-a", 20, 60)
	renewed, err := p.Renew(lease.TicketID, 300)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Deadline != 300 || renewed.TicketID != lease.TicketID || renewed.State != impl.LeaseIssued {
		t.Fatalf("Renew = %+v, want the deadline moved to 300", renewed)
	}
	if _, err := p.Renew(lease.TicketID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := p.Renew(lease.TicketID, 200); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("backward renewal = %v, want ErrDeadlineRange", err)
	}
	if _, err := p.Renew("ghost#1", 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if ticket, ok := p.TicketInfo(lease.TicketID); !ok || ticket.Deadline != 300 {
		t.Fatalf("TicketInfo = %+v/%v, want the deadline kept at 300", ticket, ok)
	}
	if _, err := p.Settle(lease.TicketID, 20); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := p.Renew(lease.TicketID, 400); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("renewal after settlement = %v, want ErrLeaseSettled", err)
	}
}

// Expiry scenarios: overdue leases give their units back and disappear.
func TestExpireReclaimsOverdueLeases(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	short := borrowConn(t, p, "edge-a", 25, 40)
	kept := borrowConn(t, p, "edge-b", 30, 90)
	view := p.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Conns != 1 || view.Released != 25 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one overdue lease returning 25 units", view)
	}
	if _, ok := p.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired lease", short.TicketID)
	}
	if ticket, ok := p.TicketInfo(kept.TicketID); !ok || ticket.State != impl.LeaseIssued {
		t.Fatalf("TicketInfo(%q) = %+v/%v, want the live lease", kept.TicketID, ticket, ok)
	}
	if budget := p.Budget(); budget.Used != 30 || budget.Remaining != 970 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want only the live lease reserved", budget)
	}
	conns := p.ListConns()
	if len(conns) != 2 {
		t.Fatalf("ListConns = %+v, want both connection keys", conns)
	}
	if left := findConn(t, conns, "edge-a"); left.Leases != 0 || left.Reserved != 0 {
		t.Fatalf("edge-a after expiry = %+v, want it idle", left)
	}
	if right := findConn(t, conns, "edge-b"); right.Leases != 1 || right.Reserved != 30 {
		t.Fatalf("edge-b after expiry = %+v, want its lease kept", right)
	}
	if tickets, err := p.TicketsFor("edge-b"); err != nil || len(tickets) != 1 || tickets[0].TicketID != kept.TicketID {
		t.Fatalf("TicketsFor(edge-b) = %+v/%v, want the live lease", tickets, err)
	}
	if stats := p.Stats(); stats.Expired != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one expiry and one live lease", stats)
	}
}

// Freeze scenarios: a frozen key lends nothing and takes nothing back, and a
// thaw resumes the reservations held at freeze time.
func TestFreezeStateBlocksAdmissionAndSettlement(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	lease := borrowConn(t, p, "edge-a", 40, 60)
	frozen, err := p.FreezeState("edge-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.ConnID != "edge-a" || frozen.Leases != 1 || frozen.Reserved != 40 || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen key holding its lease", frozen)
	}
	if _, err := p.Admit("edge-a", 10, 60); !errors.Is(err, impl.ErrConnFrozen) {
		t.Fatalf("admission on a frozen key = %v, want ErrConnFrozen", err)
	}
	if _, err := p.Settle(lease.TicketID, 10); !errors.Is(err, impl.ErrConnFrozen) {
		t.Fatalf("settlement on a frozen key = %v, want ErrConnFrozen", err)
	}
	if _, err := p.ReleaseTicket(lease.TicketID); !errors.Is(err, impl.ErrConnFrozen) {
		t.Fatalf("release on a frozen key = %v, want ErrConnFrozen", err)
	}
	if _, err := p.Renew(lease.TicketID, 120); !errors.Is(err, impl.ErrConnFrozen) {
		t.Fatalf("renewal on a frozen key = %v, want ErrConnFrozen", err)
	}
	if _, err := p.FreezeState("edge-a"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	if _, err := p.FreezeState("ghost"); !errors.Is(err, impl.ErrConnMissing) {
		t.Fatalf("freeze on an unknown key = %v, want ErrConnMissing", err)
	}
	if budget := p.Budget(); budget.Used != 40 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the frozen reservation untouched", budget)
	}
	if stats := p.Stats(); stats.Frozen != 1 {
		t.Fatalf("Stats = %+v, want one freeze", stats)
	}
}

func TestThawStateResumesFromFrozenLeaseHold(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	lease := borrowConn(t, p, "edge-a", 40, 60)
	if _, err := p.FreezeState("edge-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	thawed, err := p.ThawState("edge-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Leases != 1 || thawed.Reserved != 40 {
		t.Fatalf("ThawState = %+v, want the lease held through the freeze", thawed)
	}
	settled, err := p.Settle(lease.TicketID, 10)
	if err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if settled.Used != 10 {
		t.Fatalf("Settle after thaw = %+v, want ten units used", settled)
	}
	fresh := borrowConn(t, p, "edge-a", 20, 60)
	if fresh.Generation != 1 || fresh.State != impl.LeaseIssued {
		t.Fatalf("Admit after thaw = %+v, want a fresh generation-one lease", fresh)
	}
	if _, err := p.ThawState("edge-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := p.Stats(); stats.Thawed != 1 || stats.Frozen != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

// Generation scenarios: rotation flushes the old leases and clears the budget.
func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	first := borrowConn(t, p, "edge-a", 20, 60)
	borrowConn(t, p, "edge-b", 30, 60)
	view, err := p.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Tickets != 2 || view.Conns != 2 || view.Released != 50 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed leases", view)
	}
	if got := p.Generation(); got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
	if _, err := p.Settle(first.TicketID, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	budget := p.Budget()
	if budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	conn, ok := p.ConnInfo("edge-a")
	if !ok || conn.Generation != 2 || conn.Leases != 0 || conn.Reserved != 0 {
		t.Fatalf("ConnInfo = %+v/%v, want the key idle in generation two", conn, ok)
	}
	fresh := borrowConn(t, p, "edge-a", 15, 60)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if _, err := p.Rotate(1); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("backward rotation = %v, want ErrGenerationOrder", err)
	}
	if _, err := p.Rotate(2); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("rotation to the current generation = %v, want ErrGenerationOrder", err)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the previous pool untouched.
func TestSnapshotRestoreKeepsPoolState(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	settled := borrowConn(t, p, "edge-a", 40, 60)
	held := borrowConn(t, p, "edge-b", 60, 90)
	if _, err := p.Settle(settled.TicketID, 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := p.FreezeState("edge-b"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewConnPoolLease(impl.ConnPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != connPoolPolicy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, connPoolPolicy())
	}
	if got := target.Generation(); got != 1 {
		t.Fatalf("Generation after restore = %d, want 1", got)
	}
	budget := target.Budget()
	if budget.Used != 60 || budget.Remaining != 940 || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want the held lease reserved", budget)
	}
	if ticket, ok := target.TicketInfo(settled.TicketID); !ok || ticket.State != impl.LeaseSettled {
		t.Fatalf("TicketInfo(settled) = %+v/%v, want the settled lease restored", ticket, ok)
	}
	conn, ok := target.ConnInfo("edge-b")
	if !ok || !conn.Frozen || conn.Leases != 1 || conn.Reserved != 60 {
		t.Fatalf("ConnInfo(edge-b) = %+v/%v, want the frozen key restored", conn, ok)
	}
	if _, err := target.Settle(held.TicketID, 60); !errors.Is(err, impl.ErrConnFrozen) {
		t.Fatalf("settlement on the restored frozen key = %v, want ErrConnFrozen", err)
	}
	if _, err := target.ThawState("edge-b"); err != nil {
		t.Fatalf("ThawState after restore: %v", err)
	}
	if _, err := target.Settle(held.TicketID, 60); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	source := impl.NewConnPoolLease(connPoolPolicy())
	sourceLease := borrowConn(t, source, "edge-a", 30, 60)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewConnPoolLease(connPoolPolicy())
	borrowConn(t, target, "edge-b", 10, 60)
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore of a valid payload: %v", err)
	}
	if ticket, ok := target.TicketInfo(sourceLease.TicketID); !ok || ticket.State != impl.LeaseIssued {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the source lease", ticket, ok)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-conn-pool"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 30 || budget.Tickets != 1 {
			t.Fatalf("Budget after payload %d = %+v, want the previous pool", i, budget)
		}
		if ticket, ok := target.TicketInfo(sourceLease.TicketID); !ok || ticket.State != impl.LeaseIssued {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the restored lease kept", i, ticket, ok)
		}
	}
}

// Concurrency scenarios use different connection keys; the same key is only
// exercised sequentially by the admission tests.
func TestConcurrentDistinctConnsBorrowIndependently(t *testing.T) {
	p := impl.NewConnPoolLease(connPoolPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = p.Admit(fmt.Sprintf("edge-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("borrower %d: Admit: %v", i, err)
		}
	}
	if conns := p.ListConns(); len(conns) != writers {
		t.Fatalf("ListConns = %+v, want %d connection keys", conns, writers)
	}
	budget := p.Budget()
	if budget.Used != writers*10 || budget.Tickets != writers {
		t.Fatalf("Budget = %+v, want %d units reserved", budget, writers*10)
	}
	if stats := p.Stats(); stats.Admitted != writers || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want %d admissions without rejections", stats, writers)
	}
}

// Wide scale: admission and settlement stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideConnPoolMeetsCompareAndLatencyBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{40000, 80000} {
		policy := impl.ConnPolicy{
			MaxConns:    total,
			MaxTickets:  total,
			MaxPerConn:  1,
			MaxUnits:    total * 4,
			MaxDeadline: 1 << 30,
			MaxCompare:  maxCompare,
		}
		p := impl.NewConnPoolLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			connID := fmt.Sprintf("edge-%07d", i)
			if _, err := p.Admit(connID, 2, 1000); err != nil {
				t.Fatalf("%d keys: Admit(%q): %v", total, connID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
			t.Fatalf("%d keys use %d bytes, want at most 56 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("edge-%07d#1", i%total)
			start := time.Now()
			view, err := p.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d keys: Settle(%q): %v", total, ticketID, err)
			}
			if view.Released != 1 {
				t.Fatalf("%d keys: released %d units, want 1", total, view.Released)
			}
			used, limit := p.CompareBudget()
			if limit != maxCompare || used <= 0 || used > maxCompare {
				t.Fatalf("%d keys: CompareBudget = %d/%d, want 1..%d", total, used, limit, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 260*time.Microsecond {
			t.Fatalf("%d keys: p99 settle = %v, want at most 260us", total, p99)
		}
		if stats := p.Stats(); stats.Admitted != int64(total) || stats.Settled != probes {
			t.Fatalf("%d keys: Stats = %+v, want every admission and probe counted", total, stats)
		}
	}
}
