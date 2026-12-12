package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-infra-multicast-join-lease"
)

func multicastPolicy() impl.GroupPolicy {
	return impl.GroupPolicy{
		MaxGroups:         8,
		MaxTickets:        16,
		MaxPerGroup:       2,
		MaxSeatsPerGroup:  10,
		MaxSeatsPerTicket: 4,
		MaxBudget:         1000,
		MaxDeadline:       600,
		MaxCompare:        24,
	}
}

func joinGroup(t *testing.T, m *impl.MulticastJoinLease, groupID, memberID string, seats, deadline int) impl.JoinView {
	t.Helper()
	lease, err := m.Admit(groupID, memberID, seats, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", groupID, memberID, seats, deadline, err)
	}
	return lease
}

// Policy scenarios cover adopting new bounds and rejecting unusable ones.
func TestApplyPolicyAdoptsGroupBounds(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	next := impl.GroupPolicy{
		MaxGroups:         12,
		MaxTickets:        24,
		MaxPerGroup:       3,
		MaxSeatsPerGroup:  12,
		MaxSeatsPerTicket: 5,
		MaxBudget:         1500,
		MaxDeadline:       900,
		MaxCompare:        32,
	}
	if err := m.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := m.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	if budget := m.Budget(); budget.Capacity != 1500 || budget.Remaining != 1500 {
		t.Fatalf("Budget = %+v, want the new capacity", budget)
	}
	if got := m.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
}

func TestApplyPolicyRejectsInvalidGroupBounds(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	broken := []impl.GroupPolicy{
		{MaxGroups: 0, MaxTickets: 16, MaxPerGroup: 2, MaxSeatsPerGroup: 10, MaxSeatsPerTicket: 4, MaxBudget: 1000, MaxDeadline: 600, MaxCompare: 24},
		{MaxGroups: 8, MaxTickets: 0, MaxPerGroup: 2, MaxSeatsPerGroup: 10, MaxSeatsPerTicket: 4, MaxBudget: 1000, MaxDeadline: 600, MaxCompare: 24},
		{MaxGroups: 8, MaxTickets: 16, MaxPerGroup: 0, MaxSeatsPerGroup: 10, MaxSeatsPerTicket: 4, MaxBudget: 1000, MaxDeadline: 600, MaxCompare: 24},
		{MaxGroups: 8, MaxTickets: 16, MaxPerGroup: 2, MaxSeatsPerGroup: 0, MaxSeatsPerTicket: 4, MaxBudget: 1000, MaxDeadline: 600, MaxCompare: 24},
		{MaxGroups: 8, MaxTickets: 16, MaxPerGroup: 2, MaxSeatsPerGroup: 10, MaxSeatsPerTicket: 0, MaxBudget: 1000, MaxDeadline: 600, MaxCompare: 24},
		{MaxGroups: 8, MaxTickets: 16, MaxPerGroup: 2, MaxSeatsPerGroup: 10, MaxSeatsPerTicket: 4, MaxBudget: 0, MaxDeadline: 600, MaxCompare: 24},
		{MaxGroups: 8, MaxTickets: 16, MaxPerGroup: 2, MaxSeatsPerGroup: 10, MaxSeatsPerTicket: 4, MaxBudget: 1000, MaxDeadline: 0, MaxCompare: 24},
		{MaxGroups: 8, MaxTickets: 16, MaxPerGroup: 2, MaxSeatsPerGroup: 10, MaxSeatsPerTicket: 4, MaxBudget: 1000, MaxDeadline: 600, MaxCompare: 0},
	}
	for i, policy := range broken {
		if err := m.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := m.Policy(); got != multicastPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// Admission scenarios: a join reserves seats, and duplicate or out-of-range
// requests leave the membership untouched.
func TestAdmitReservesSeatsAndJoinsMember(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	lease := joinGroup(t, m, "room-a", "alice", 2, 120)
	want := impl.JoinView{
		TicketID:   "room-a/alice#1",
		GroupID:    "room-a",
		MemberID:   "alice",
		Seats:      2,
		Deadline:   120,
		Generation: 1,
		State:      impl.JoinJoined,
	}
	if lease != want {
		t.Fatalf("Admit = %+v, want %+v", lease, want)
	}
	group, ok := m.GroupInfo("room-a")
	if !ok || group.GroupID != "room-a" || group.Generation != 1 || group.Members != 1 || group.Seats != 2 || group.Capacity != 10 || group.Frozen {
		t.Fatalf("GroupInfo = %+v/%v, want one member holding two seats", group, ok)
	}
	budget := m.Budget()
	if budget.Capacity != 1000 || budget.Used != 2 || budget.Remaining != 998 || budget.Generation != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want two seats reserved", budget)
	}
	if stats := m.Stats(); stats.Groups != 1 || stats.Tickets != 1 || stats.Joined != 1 {
		t.Fatalf("Stats = %+v, want one admitted join", stats)
	}
	used, limit := m.CompareBudget()
	if limit != 24 || used < 1 || used > limit {
		t.Fatalf("CompareBudget = %d/%d, want 1..24 under a ceiling of 24", used, limit)
	}
}

func TestAdmitRejectsDuplicateMemberSameGeneration(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	first := joinGroup(t, m, "room-a", "alice", 2, 60)
	if _, err := m.Admit("room-a", "alice", 1, 90); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("second join by the same member = %v, want ErrMemberExists", err)
	}
	joinGroup(t, m, "room-a", "bob", 3, 60)
	if group, ok := m.GroupInfo("room-a"); !ok || group.Members != 2 || group.Seats != 5 {
		t.Fatalf("GroupInfo = %+v/%v, want two members on five seats", group, ok)
	}
	if _, err := m.Settle(first.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	rejoin := joinGroup(t, m, "room-a", "alice", 1, 60)
	if rejoin.TicketID != "room-a/alice#2" || rejoin.Generation != 1 {
		t.Fatalf("Admit after leaving = %+v, want the second lease of generation one", rejoin)
	}
	if group, ok := m.GroupInfo("room-a"); !ok || group.Members != 2 || group.Seats != 4 {
		t.Fatalf("GroupInfo = %+v/%v, want the rejoined member counted once", group, ok)
	}
	if budget := m.Budget(); budget.Used != 4 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want four seats on two live leases", budget)
	}
}

func TestAdmitRejectsGroupFullAndBadRanges(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	joinGroup(t, m, "room-a", "alice", 4, 60)
	joinGroup(t, m, "room-a", "bob", 4, 60)
	if _, err := m.Admit("room-a", "carol", 4, 60); !errors.Is(err, impl.ErrGroupFull) {
		t.Fatalf("join over the group seats = %v, want ErrGroupFull", err)
	}
	if _, err := m.Admit("room-a", "dave", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero seats = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.Admit("", "dave", 1, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.Admit("room-a", "", 1, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty member identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.Admit("room-a", "dave", 5, 60); !errors.Is(err, impl.ErrSeatsExceeded) {
		t.Fatalf("seats over the per-lease ceiling = %v, want ErrSeatsExceeded", err)
	}
	if _, err := m.Admit("room-a", "dave", 1, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := m.Admit("room-a", "dave", 1, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if members, err := m.Members("room-a"); err != nil || len(members) != 2 {
		t.Fatalf("Members = %+v/%v, want the two admitted members", members, err)
	}
	if budget := m.Budget(); budget.Used != 8 || budget.Remaining != 992 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want only the two admitted joins", budget)
	}
	if stats := m.Stats(); stats.Rejected != 7 || stats.Joined != 2 {
		t.Fatalf("Stats = %+v, want seven rejections and two admissions", stats)
	}
}

// Heartbeat scenarios: renewal only moves the deadline forward inside the
// policy window.
func TestRenewMovesMemberHeartbeat(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	lease := joinGroup(t, m, "room-a", "alice", 2, 60)
	renewed, err := m.Renew(lease.TicketID, 300)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Deadline != 300 || renewed.TicketID != lease.TicketID || renewed.State != impl.JoinJoined {
		t.Fatalf("Renew = %+v, want the deadline moved to 300", renewed)
	}
	if _, err := m.Renew(lease.TicketID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := m.Renew(lease.TicketID, 200); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("backward renewal = %v, want ErrDeadlineRange", err)
	}
	if _, err := m.Renew("ghost/alice#1", 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	members, err := m.Members("room-a")
	if err != nil || len(members) != 1 || members[0].Deadline != 300 {
		t.Fatalf("Members = %+v/%v, want the heartbeat kept at 300", members, err)
	}
	if _, err := m.Settle(lease.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := m.Renew(lease.TicketID, 400); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("renewal after settlement = %v, want ErrLeaseSettled", err)
	}
	if stats := m.Stats(); stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one accepted renewal", stats)
	}
}

// Settlement scenarios: leaving a group returns its seats.
func TestSettleLeaveReturnsSeats(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	lease := joinGroup(t, m, "room-a", "alice", 3, 90)
	settled, err := m.Settle(lease.TicketID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.TicketID != lease.TicketID || settled.GroupID != "room-a" || settled.MemberID != "alice" || settled.Seats != 3 || settled.Remaining != 1000 || settled.Generation != 1 {
		t.Fatalf("Settle = %+v, want three seats returned", settled)
	}
	if budget := m.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the whole reservation back", budget)
	}
	group, ok := m.GroupInfo("room-a")
	if !ok || group.Members != 0 || group.Seats != 0 {
		t.Fatalf("GroupInfo = %+v/%v, want the group empty after the leave", group, ok)
	}
	if ticket, ok := m.TicketInfo(lease.TicketID); !ok || ticket.State != impl.JoinSettled {
		t.Fatalf("TicketInfo = %+v/%v, want a settled lease", ticket, ok)
	}
	if _, err := m.Settle(lease.TicketID); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if stats := m.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settlement and a non-zero compare count", stats)
	}
}

func TestSettleRejectsReplayAndUnknownTicket(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	if _, err := m.Settle("ghost/alice#1"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	released := joinGroup(t, m, "room-a", "bob", 1, 60)
	if _, err := m.Release(released.TicketID); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, err := m.Settle(released.TicketID); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("settlement of a released lease = %v, want ErrLeaseReleased", err)
	}
	frozen := joinGroup(t, m, "room-b", "carol", 1, 60)
	if _, err := m.FreezeState("room-b"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := m.Settle(frozen.TicketID); !errors.Is(err, impl.ErrGroupFrozen) {
		t.Fatalf("settlement on a frozen group = %v, want ErrGroupFrozen", err)
	}
	stale := joinGroup(t, m, "room-c", "dave", 1, 60)
	if _, err := m.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := m.Settle(stale.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a stale lease = %v, want ErrStaleGeneration", err)
	}
	expired := joinGroup(t, m, "room-d", "erin", 1, 40)
	m.Expire(50)
	if _, err := m.Settle(expired.TicketID); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("settlement of an expired lease = %v, want ErrLeaseExpired", err)
	}
}

func TestReleaseJoinReturnsSeatsWithoutSettlement(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	lease := joinGroup(t, m, "room-a", "alice", 3, 60)
	released, err := m.Release(lease.TicketID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.State != impl.JoinReleased || released.Seats != 3 {
		t.Fatalf("Release = %+v, want the released lease", released)
	}
	if budget := m.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return every seat", budget)
	}
	if _, err := m.Release(lease.TicketID); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("repeated release = %v, want ErrLeaseReleased", err)
	}
	if _, err := m.Settle(lease.TicketID); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("settlement after release = %v, want ErrLeaseReleased", err)
	}
	if stats := m.Stats(); stats.Released != 1 || stats.Settled != 0 {
		t.Fatalf("Stats = %+v, want one release and no settlement", stats)
	}
}

// Expiry scenarios: overdue members exit their group and give the seats back.
func TestExpireExitsOverdueMembers(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	short := joinGroup(t, m, "room-a", "alice", 2, 40)
	kept := joinGroup(t, m, "room-a", "bob", 3, 90)
	view := m.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Groups != 1 || view.Released != 2 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one member exit returning two seats", view)
	}
	if ticket, ok := m.TicketInfo(short.TicketID); !ok || ticket.State != impl.JoinExpired {
		t.Fatalf("TicketInfo(%q) = %+v/%v, want the expired lease kept for audit", short.TicketID, ticket, ok)
	}
	if ticket, ok := m.TicketInfo(kept.TicketID); !ok || ticket.State != impl.JoinJoined {
		t.Fatalf("TicketInfo(%q) = %+v/%v, want the live lease", kept.TicketID, ticket, ok)
	}
	if budget := m.Budget(); budget.Used != 3 || budget.Remaining != 997 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want only the live lease reserved", budget)
	}
	members, err := m.Members("room-a")
	if err != nil || len(members) != 1 || members[0].MemberID != "bob" {
		t.Fatalf("Members = %+v/%v, want only bob left in the group", members, err)
	}
	if group, ok := m.GroupInfo("room-a"); !ok || group.Members != 1 || group.Seats != 3 {
		t.Fatalf("GroupInfo = %+v/%v, want one member on three seats", group, ok)
	}
	again := m.Expire(60)
	if again.Tickets != 0 || again.Released != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to expire", again)
	}
	if stats := m.Stats(); stats.Expired != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one expiry and one live lease", stats)
	}
}
