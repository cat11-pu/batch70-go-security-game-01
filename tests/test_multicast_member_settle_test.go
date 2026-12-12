package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-multicast-join-lease"
)

func findGroup(t *testing.T, views []impl.GroupView, groupID string) impl.GroupView {
	t.Helper()
	for _, view := range views {
		if view.GroupID == groupID {
			return view
		}
	}
	t.Fatalf("group %q missing from %+v", groupID, views)
	return impl.GroupView{}
}

// Freeze scenarios: a frozen group accepts neither joins nor leaves and keeps
// its membership.
func TestFreezeStateBlocksJoinAndLeave(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	lease := joinGroup(t, m, "room-a", "alice", 2, 60)
	frozen, err := m.FreezeState("room-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.GroupID != "room-a" || frozen.Members != 1 || frozen.Seats != 2 || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen group holding one member", frozen)
	}
	if _, err := m.Admit("room-a", "bob", 1, 60); !errors.Is(err, impl.ErrGroupFrozen) {
		t.Fatalf("join on a frozen group = %v, want ErrGroupFrozen", err)
	}
	if _, err := m.Renew(lease.TicketID, 120); !errors.Is(err, impl.ErrGroupFrozen) {
		t.Fatalf("renewal on a frozen group = %v, want ErrGroupFrozen", err)
	}
	if _, err := m.Settle(lease.TicketID); !errors.Is(err, impl.ErrGroupFrozen) {
		t.Fatalf("settlement on a frozen group = %v, want ErrGroupFrozen", err)
	}
	if _, err := m.Release(lease.TicketID); !errors.Is(err, impl.ErrGroupFrozen) {
		t.Fatalf("release on a frozen group = %v, want ErrGroupFrozen", err)
	}
	if _, err := m.FreezeState("room-a"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	if _, err := m.FreezeState("ghost"); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("freeze on an unknown group = %v, want ErrGroupMissing", err)
	}
	if view := m.Expire(600); view.Tickets != 0 {
		t.Fatalf("Expire over a frozen group = %+v, want it skipped", view)
	}
	if budget := m.Budget(); budget.Used != 2 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the frozen membership untouched", budget)
	}
	if stats := m.Stats(); stats.Frozen != 1 {
		t.Fatalf("Stats = %+v, want one freeze", stats)
	}
}

func TestThawStateResumesAtFrozenMembership(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	lease := joinGroup(t, m, "room-a", "alice", 2, 60)
	if _, err := m.FreezeState("room-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	thawed, err := m.ThawState("room-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Members != 1 || thawed.Seats != 2 {
		t.Fatalf("ThawState = %+v, want the membership held through the freeze", thawed)
	}
	settled, err := m.Settle(lease.TicketID)
	if err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if settled.Seats != 2 {
		t.Fatalf("Settle after thaw = %+v, want the held seats returned", settled)
	}
	bob := joinGroup(t, m, "room-a", "bob", 1, 60)
	if bob.Generation != 1 || bob.State != impl.JoinJoined {
		t.Fatalf("Admit after thaw = %+v, want a fresh generation-one lease", bob)
	}
	if _, err := m.ThawState("room-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := m.Stats(); stats.Thawed != 1 || stats.Frozen != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

// Generation scenarios: rotation drops the old joins and clears the budget.
func TestRotateDropsPreviousGenerationJoins(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	stale := joinGroup(t, m, "room-a", "alice", 2, 60)
	joinGroup(t, m, "room-a", "bob", 3, 60)
	view, err := m.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Tickets != 2 || view.Groups != 1 || view.Released != 5 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed joins", view)
	}
	if got := m.Generation(); got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
	if _, err := m.Settle(stale.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	budget := m.Budget()
	if budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	group, ok := m.GroupInfo("room-a")
	if !ok || group.Generation != 2 || group.Members != 0 || group.Seats != 0 {
		t.Fatalf("GroupInfo = %+v/%v, want the group empty in generation two", group, ok)
	}
	fresh := joinGroup(t, m, "room-a", "alice", 1, 60)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if _, err := m.Rotate(1); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("backward rotation = %v, want ErrGenerationOrder", err)
	}
	if _, err := m.Rotate(2); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("rotation to the current generation = %v, want ErrGenerationOrder", err)
	}
}

// Membership scenarios: member, pending and settled views come back in
// identifier order.
func TestMembersOrdersActiveLeases(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	joinGroup(t, m, "room-a", "carol", 1, 60)
	alice := joinGroup(t, m, "room-a", "alice", 2, 90)
	joinGroup(t, m, "room-b", "bob", 1, 60)

	members, err := m.Members("room-a")
	if err != nil || len(members) != 2 {
		t.Fatalf("Members(room-a) = %+v/%v, want two members", members, err)
	}
	if members[0].MemberID != "alice" || members[1].MemberID != "carol" {
		t.Fatalf("Members(room-a) = %+v, want alice before carol", members)
	}
	if members[0].Seats != 2 || members[0].TicketID != alice.TicketID || members[0].Deadline != 90 {
		t.Fatalf("Members(room-a)[0] = %+v, want alice's lease", members[0])
	}
	pending, err := m.Pending("room-a")
	if err != nil || len(pending) != 2 || pending[0].MemberID != "alice" || pending[1].MemberID != "carol" {
		t.Fatalf("Pending(room-a) = %+v/%v, want both leases in ticket order", pending, err)
	}
	if _, err := m.Settle(alice.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	settled, err := m.Settled("room-a")
	if err != nil || len(settled) != 1 || settled[0].MemberID != "alice" || settled[0].State != impl.JoinSettled {
		t.Fatalf("Settled(room-a) = %+v/%v, want alice's settled lease", settled, err)
	}
	pending, err = m.Pending("room-a")
	if err != nil || len(pending) != 1 || pending[0].MemberID != "carol" {
		t.Fatalf("Pending(room-a) after leave = %+v/%v, want carol only", pending, err)
	}
	usage, err := m.SeatUsage("room-a")
	if err != nil || usage.Members != 1 || usage.Seats != 1 || usage.Capacity != 10 || usage.Generation != 1 || usage.Frozen {
		t.Fatalf("SeatUsage(room-a) = %+v/%v, want one member on one seat", usage, err)
	}
	groups := m.ListGroups()
	if len(groups) != 2 {
		t.Fatalf("ListGroups = %+v, want two groups", groups)
	}
	if left := findGroup(t, groups, "room-a"); left.Members != 1 || left.Seats != 1 {
		t.Fatalf("ListGroups room-a = %+v, want one member on one seat", left)
	}
	if got := m.GroupCount(); got != 2 {
		t.Fatalf("GroupCount = %d, want 2", got)
	}
	if got := m.TicketCount(); got != 2 {
		t.Fatalf("TicketCount = %d, want 2", got)
	}
	if _, err := m.Members("ghost"); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("Members on an unknown group = %v, want ErrGroupMissing", err)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the previous membership untouched.
func TestSnapshotRestoreKeepsGroupState(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	settled := joinGroup(t, m, "room-a", "alice", 2, 60)
	held := joinGroup(t, m, "room-a", "bob", 3, 90)
	if _, err := m.Settle(settled.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	frozen := joinGroup(t, m, "room-b", "carol", 1, 90)
	if _, err := m.FreezeState("room-b"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewMulticastJoinLease(impl.GroupPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != multicastPolicy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, multicastPolicy())
	}
	if got := target.Generation(); got != 1 {
		t.Fatalf("Generation after restore = %d, want 1", got)
	}
	budget := target.Budget()
	if budget.Used != 4 || budget.Remaining != 996 || budget.Tickets != 2 {
		t.Fatalf("Budget after restore = %+v, want the held seats reserved", budget)
	}
	if ticket, ok := target.TicketInfo(settled.TicketID); !ok || ticket.State != impl.JoinSettled {
		t.Fatalf("TicketInfo(settled) = %+v/%v, want the settled lease restored", ticket, ok)
	}
	group, ok := target.GroupInfo("room-b")
	if !ok || !group.Frozen || group.Members != 1 || group.Seats != 1 {
		t.Fatalf("GroupInfo(room-b) = %+v/%v, want the frozen group restored", group, ok)
	}
	if ticket, ok := target.TicketInfo(frozen.TicketID); !ok || ticket.State != impl.JoinJoined {
		t.Fatalf("TicketInfo(frozen) = %+v/%v, want the live join restored", ticket, ok)
	}
	if _, err := target.Settle(frozen.TicketID); !errors.Is(err, impl.ErrGroupFrozen) {
		t.Fatalf("settlement on the restored frozen group = %v, want ErrGroupFrozen", err)
	}
	if _, err := target.ThawState("room-b"); err != nil {
		t.Fatalf("ThawState after restore: %v", err)
	}
	if _, err := target.Settle(frozen.TicketID); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := target.Settle(held.TicketID); err != nil {
		t.Fatalf("Settle held lease: %v", err)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	source := impl.NewMulticastJoinLease(multicastPolicy())
	sourceLease := joinGroup(t, source, "room-a", "alice", 2, 60)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewMulticastJoinLease(multicastPolicy())
	joinGroup(t, target, "room-b", "bob", 1, 60)
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore of a valid payload: %v", err)
	}
	if ticket, ok := target.TicketInfo(sourceLease.TicketID); !ok || ticket.State != impl.JoinJoined {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the source lease", ticket, ok)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-multicast-lease"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 2 || budget.Tickets != 1 {
			t.Fatalf("Budget after payload %d = %+v, want the previous membership", i, budget)
		}
		if ticket, ok := target.TicketInfo(sourceLease.TicketID); !ok || ticket.State != impl.JoinJoined {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the restored join kept", i, ticket, ok)
		}
	}
}

// Concurrency scenarios use different group keys; the same group is only
// exercised sequentially by the admission tests.
func TestConcurrentDistinctGroupsAdmitIndependently(t *testing.T) {
	m := impl.NewMulticastJoinLease(multicastPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = m.Admit(fmt.Sprintf("room-%02d", n), "member", 1, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("group %d: Admit: %v", i, err)
		}
	}
	groups := m.ListGroups()
	if len(groups) != writers {
		t.Fatalf("ListGroups = %+v, want %d groups", groups, writers)
	}
	for _, group := range groups {
		if group.Members != 1 || group.Seats != 1 {
			t.Fatalf("group %q = %+v, want one member on one seat", group.GroupID, group)
		}
	}
	budget := m.Budget()
	if budget.Used != writers || budget.Tickets != writers {
		t.Fatalf("Budget = %+v, want %d seats reserved", budget, writers)
	}
	if stats := m.Stats(); stats.Joined != writers || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want %d joins without rejections", stats, writers)
	}
}

// Wide scale: joins stay inside the p99, memory and comparison budgets at the
// target size.
func TestWideMulticastJoinMeetsMemoryBudget(t *testing.T) {
	const groups = 6000
	const perGroup = 25
	const total = groups * perGroup
	const maxCompare = 24
	policy := impl.GroupPolicy{
		MaxGroups:         groups,
		MaxTickets:        total,
		MaxPerGroup:       perGroup,
		MaxSeatsPerGroup:  100,
		MaxSeatsPerTicket: 4,
		MaxBudget:         total * 4,
		MaxDeadline:       1 << 30,
		MaxCompare:        maxCompare,
	}
	m := impl.NewMulticastJoinLease(policy)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for g := 0; g < groups; g++ {
		groupID := fmt.Sprintf("grp-%05d", g)
		for i := 0; i < perGroup; i++ {
			memberID := fmt.Sprintf("mem-%02d", i)
			if _, err := m.Admit(groupID, memberID, 1, 1000); err != nil {
				t.Fatalf("%d joins: Admit(%q,%q): %v", total, groupID, memberID, err)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 120<<20 {
		t.Fatalf("%d joins use %d bytes, want at most 120 MiB", total, used)
	}

	const probes = 2000
	durations := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		index := i % total
		groupID := fmt.Sprintf("grp-%05d", index/perGroup)
		memberID := fmt.Sprintf("mem-%02d", index%perGroup)
		ticketID := fmt.Sprintf("%s/%s#1", groupID, memberID)
		if _, err := m.Settle(ticketID); err != nil {
			t.Fatalf("Settle(%q): %v", ticketID, err)
		}
		start := time.Now()
		view, err := m.Admit(groupID, memberID, 1, 2000)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Admit(%q,%q) after leave: %v", groupID, memberID, err)
		}
		if view.Deadline != 2000 || view.State != impl.JoinJoined {
			t.Fatalf("Admit after leave = %+v, want a fresh lease at deadline 2000", view)
		}
		used, limit := m.CompareBudget()
		if limit != maxCompare || used <= 0 || used > maxCompare {
			t.Fatalf("CompareBudget = %d/%d, want 1..%d", used, limit, maxCompare)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 400*time.Microsecond {
		t.Fatalf("p99 join = %v, want at most 400us", p99)
	}
	stats := m.Stats()
	if stats.Joined != total+probes || stats.Settled != probes || stats.Tickets != total {
		t.Fatalf("Stats = %+v, want %d joins and %d live leases", stats, total+probes, total)
	}
	if budget := m.Budget(); budget.Used != total || budget.Tickets != total {
		t.Fatalf("Budget = %+v, want %d seats reserved", budget, total)
	}
}
