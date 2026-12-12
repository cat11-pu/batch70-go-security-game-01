package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-instance-entry-lease"
)

func entryPolicy() impl.EntryPolicy {
	return impl.EntryPolicy{
		MaxInstances:  8,
		MaxTeams:      16,
		MaxSlots:      64,
		LeaseTTL:      20,
		CompareBudget: 24,
	}
}

func admitEntry(t *testing.T, w *impl.InstanceEntryLease, instance, team string, slots int) impl.EntryTicket {
	t.Helper()
	ticket, err := w.Admit(instance, team, slots)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d): %v", instance, team, slots, err)
	}
	return ticket
}

func settleEntry(t *testing.T, w *impl.InstanceEntryLease, ticketID string, now int) impl.EntryReceipt {
	t.Helper()
	receipt, err := w.Settle(ticketID, now)
	if err != nil {
		t.Fatalf("Settle(%q,%d): %v", ticketID, now, err)
	}
	return receipt
}

func TestApplyPolicyAdoptsLeaseBounds(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	want := impl.EntryPolicy{
		MaxInstances:  10,
		MaxTeams:      20,
		MaxSlots:      128,
		LeaseTTL:      30,
		CompareBudget: 16,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	noSlots := want
	noSlots.MaxSlots = 0
	if err := w.ApplyPolicy(noSlots); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero slots = %v, want ErrInvalidArgument", err)
	}
	noTTL := want
	noTTL.LeaseTTL = -1
	if err := w.ApplyPolicy(noTTL); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a negative lease ttl = %v, want ErrInvalidArgument", err)
	}
	noTeams := want
	noTeams.MaxTeams = 0
	if err := w.ApplyPolicy(noTeams); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero teams = %v, want ErrInvalidArgument", err)
	}
	noCompare := want
	noCompare.CompareBudget = 0
	if err := w.ApplyPolicy(noCompare); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := w.ListInstances(); len(list) != 0 {
		t.Fatalf("ListInstances() = %+v, want none", list)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitIssuesEntryTicket(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	ticket := admitEntry(t, w, "dungeon-01", "raid", 8)
	want := impl.EntryTicket{
		TicketID:   "dungeon-01/raid#1",
		InstanceID: "dungeon-01",
		TeamID:     "raid",
		Slots:      8,
		Seq:        1,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := w.TicketInfo("dungeon-01/raid#1")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	view, ok := w.InstanceInfo("dungeon-01")
	if !ok || view.InstanceID != "dungeon-01" || view.TeamID != "raid" || view.Slots != 8 || view.Entries != 1 || view.Expires != 0 || view.Generation != 1 {
		t.Fatalf("InstanceInfo = %+v/%v, want one entry ticket holding eight slots", view, ok)
	}
	if view.Frozen || view.Recycled {
		t.Fatalf("InstanceInfo = %+v, want an active unfrozen lease", view)
	}
	if list := w.ListInstances(); len(list) != 1 || list[0].InstanceID != "dungeon-01" {
		t.Fatalf("ListInstances() = %+v, want the dungeon-01 lease", list)
	}
}

func TestAdmitRejectsSecondTeam(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	if _, err := w.Admit("dungeon-01", "other", 4); !errors.Is(err, impl.ErrTeamConflict) {
		t.Fatalf("second team on one instance = %v, want ErrTeamConflict", err)
	}
	if _, err := w.Admit("dungeon-01", "", 4); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty team = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("dungeon-01", "raid", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero slots = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("dungeon-01", "raid", 65); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("slots above the instance capacity = %v, want ErrSlotLimit", err)
	}
	if _, err := w.Admit("dungeon-01", "raid", 4); err != nil {
		t.Fatalf("a second entry event of the same team = %v, want no error", err)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 4 || stats.Instances != 1 || stats.Tickets != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and four rejected", stats)
	}
}

func TestAdmitRejectsOverSlotRequest(t *testing.T) {
	policy := entryPolicy()
	policy.MaxSlots = 16
	w := impl.NewInstanceEntryLease(policy)
	admitEntry(t, w, "dungeon-01", "raid", 10)
	if _, err := w.Admit("dungeon-01", "raid", 7); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("entry above the remaining slots = %v, want ErrSlotLimit", err)
	}
	if remaining, ok := w.RemainingSlots("dungeon-01"); !ok || remaining != 6 {
		t.Fatalf("RemainingSlots = %d/%v, want 6", remaining, ok)
	}
	admitEntry(t, w, "dungeon-01", "raid", 6)
	view, ok := w.InstanceInfo("dungeon-01")
	if !ok || view.Slots != 16 || view.Entries != 2 {
		t.Fatalf("InstanceInfo = %+v/%v, want a full lease with two tickets", view, ok)
	}
	if remaining, ok := w.RemainingSlots("dungeon-01"); !ok || remaining != 0 {
		t.Fatalf("RemainingSlots = %d/%v, want 0", remaining, ok)
	}
	if _, err := w.Admit("dungeon-01", "raid", 1); !errors.Is(err, impl.ErrSlotLimit) {
		t.Fatalf("entry on a full instance = %v, want ErrSlotLimit", err)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and two rejected", stats)
	}
}

func TestFreezeStateRejectsNewEntry(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	view, err := w.FreezeState("dungeon-01")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Slots != 8 || view.Entries != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen lease keeping eight slots", view)
	}
	if _, err := w.Admit("dungeon-01", "other", 4); !errors.Is(err, impl.ErrInstanceFrozen) {
		t.Fatalf("Admit for another team on a frozen instance = %v, want ErrInstanceFrozen", err)
	}
	if _, err := w.Admit("dungeon-01", "raid", 4); !errors.Is(err, impl.ErrInstanceFrozen) {
		t.Fatalf("Admit for the same team on a frozen instance = %v, want ErrInstanceFrozen", err)
	}
	if _, err := w.FreezeState("ghost"); !errors.Is(err, impl.ErrInstanceMissing) {
		t.Fatalf("FreezeState on an unknown instance = %v, want ErrInstanceMissing", err)
	}
	if _, err := w.FreezeState("dungeon-01"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("FreezeState on a frozen instance = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one freeze and two rejections", stats)
	}
}

func TestThawStateResumesEntry(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 10)
	if _, err := w.FreezeState("dungeon-01"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := w.ThawState("dungeon-01")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen {
		t.Fatalf("ThawState = %+v, want an unfrozen lease", view)
	}
	ticket := admitEntry(t, w, "dungeon-01", "raid", 5)
	if ticket.Seq != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want the second entry event of generation one", ticket)
	}
	if _, err := w.ThawState("dungeon-01"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen instance = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Thawed != 1 || stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestExpireRecyclesIdleInstance(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	settleEntry(t, w, "dungeon-01/raid#1", 5)
	report, err := w.Expire(26)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Recycled != 1 || report.Expired != 1 || report.Instances != 0 || report.Tickets != 0 {
		t.Fatalf("Expire = %+v, want one recycled instance and one expired ticket", report)
	}
	view, ok := w.InstanceInfo("dungeon-01")
	if !ok || !view.Recycled || view.Slots != 0 || view.Entries != 0 || view.Expires != 0 {
		t.Fatalf("InstanceInfo after expiry = %+v/%v, want a recycled tombstone", view, ok)
	}
	if list := w.ListInstances(); len(list) != 0 {
		t.Fatalf("ListInstances after expiry = %+v, want none", list)
	}
	if _, ok := w.LeaseExpiry("dungeon-01"); ok {
		t.Fatal("LeaseExpiry reported a recycled instance")
	}
	if _, ok := w.UsedSlots("dungeon-01"); ok {
		t.Fatal("UsedSlots reported a recycled instance")
	}
	ticket := admitEntry(t, w, "dungeon-01", "solo", 4)
	if ticket.TicketID != "dungeon-01/solo#1" || ticket.Seq != 1 || ticket.Generation != 1 {
		t.Fatalf("Admit after recycle = %+v, want a fresh lease", ticket)
	}
	fresh, ok := w.InstanceInfo("dungeon-01")
	if !ok || fresh.Recycled || fresh.TeamID != "solo" || fresh.Slots != 4 || fresh.Entries != 1 {
		t.Fatalf("InstanceInfo after re-admission = %+v/%v, want a fresh solo lease", fresh, ok)
	}
	if stats := w.Stats(); stats.Recycled != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one recycle and two admissions", stats)
	}
}

func TestExpireKeepsActiveLease(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	settleEntry(t, w, "dungeon-01/raid#1", 5)
	admitEntry(t, w, "crypt-02", "solo", 4)
	kept, err := w.Expire(20)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if kept.Recycled != 0 || kept.Expired != 0 || kept.Instances != 2 || kept.Tickets != 2 {
		t.Fatalf("Expire = %+v, want both leases kept", kept)
	}
	recycled, err := w.Expire(25)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if recycled.Recycled != 1 || recycled.Expired != 1 || recycled.Instances != 1 || recycled.Tickets != 1 {
		t.Fatalf("second Expire = %+v, want the settled lock recycled", recycled)
	}
	if view, ok := w.InstanceInfo("dungeon-01"); !ok || !view.Recycled {
		t.Fatalf("InstanceInfo(dungeon-01) = %+v/%v, want a recycled tombstone", view, ok)
	}
	if view, ok := w.InstanceInfo("crypt-02"); !ok || view.Recycled || view.Entries != 1 {
		t.Fatalf("InstanceInfo(crypt-02) = %+v/%v, want an active pending lease", view, ok)
	}
}

func TestListInstancesOrdersByID(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "zeta", "raid", 2)
	admitEntry(t, w, "alpha", "raid", 2)
	admitEntry(t, w, "mid", "solo", 2)
	list := w.ListInstances()
	if len(list) != 3 {
		t.Fatalf("ListInstances returned %d leases, want 3", len(list))
	}
	want := []string{"alpha", "mid", "zeta"}
	for i, id := range want {
		if list[i].InstanceID != id {
			t.Fatalf("ListInstances[%d] = %q, want %q", i, list[i].InstanceID, id)
		}
	}
	if _, ok := w.InstanceInfo("ghost"); ok {
		t.Fatal("InstanceInfo reported an unknown instance")
	}
}

func TestTeamsAggregateLeases(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "a", "raid", 8)
	admitEntry(t, w, "b", "raid", 4)
	admitEntry(t, w, "b", "raid", 2)
	admitEntry(t, w, "c", "solo", 2)
	teams := w.Teams()
	if len(teams) != 2 {
		t.Fatalf("Teams returned %d teams, want 2", len(teams))
	}
	want := []impl.TeamView{
		{TeamID: "raid", Instances: 2, Slots: 14, Entries: 3},
		{TeamID: "solo", Instances: 1, Slots: 2, Entries: 1},
	}
	for i, view := range want {
		if teams[i] != view {
			t.Fatalf("Teams[%d] = %+v, want %+v", i, teams[i], view)
		}
	}
}
