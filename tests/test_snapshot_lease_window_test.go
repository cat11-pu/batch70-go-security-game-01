package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-infra-snapshot-lease"
)

func snapshotPolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxVolumes:   8,
		MaxTickets:   16,
		MaxPerVolume: 1,
		VolumeBudget: 1000,
		MaxProgress:  64,
		TicketLife:   50,
		MaxCompares:  32,
	}
}

func admitSnapshot(t *testing.T, lease *impl.SnapshotLease, volumeID, ticketID string, reserve int, at int64) impl.SnapshotTicketView {
	t.Helper()
	view, err := lease.Admit(impl.SnapshotRequest{VolumeID: volumeID, TicketID: ticketID, Reserve: reserve}, at)
	if err != nil {
		t.Fatalf("Admit(%s/%s,%d): %v", volumeID, ticketID, reserve, err)
	}
	return view
}

// 场景：策略
func TestApplyPolicyReplacesLeaseBounds(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	next := impl.LeasePolicy{
		MaxVolumes:   12,
		MaxTickets:   24,
		MaxPerVolume: 2,
		VolumeBudget: 1500,
		MaxProgress:  96,
		TicketLife:   80,
		MaxCompares:  48,
	}
	if err := lease.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := lease.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	cases := []impl.LeasePolicy{
		{MaxVolumes: 0, MaxTickets: 16, MaxPerVolume: 1, VolumeBudget: 1000, MaxProgress: 64, TicketLife: 50, MaxCompares: 32},
		{MaxVolumes: 8, MaxTickets: 0, MaxPerVolume: 1, VolumeBudget: 1000, MaxProgress: 64, TicketLife: 50, MaxCompares: 32},
		{MaxVolumes: 8, MaxTickets: 16, MaxPerVolume: 0, VolumeBudget: 1000, MaxProgress: 64, TicketLife: 50, MaxCompares: 32},
		{MaxVolumes: 8, MaxTickets: 16, MaxPerVolume: 1, VolumeBudget: 0, MaxProgress: 64, TicketLife: 50, MaxCompares: 32},
		{MaxVolumes: 8, MaxTickets: 16, MaxPerVolume: 1, VolumeBudget: 1000, MaxProgress: 0, TicketLife: 50, MaxCompares: 32},
		{MaxVolumes: 8, MaxTickets: 16, MaxPerVolume: 1, VolumeBudget: 1000, MaxProgress: 64, TicketLife: 0, MaxCompares: 32},
		{MaxVolumes: 8, MaxTickets: 16, MaxPerVolume: 1, VolumeBudget: 1000, MaxProgress: 64, TicketLife: 50, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := lease.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := lease.Policy(); got != snapshotPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// 场景：准入
func TestAdmitReservesVolumeAndIssuesTicket(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	ticket := admitSnapshot(t, lease, "vol-a", "snap-a", 120, 1000)
	if ticket.TicketID != "snap-a" || ticket.VolumeID != "vol-a" || ticket.State != impl.TicketReserved {
		t.Fatalf("Admit = %+v, want a reserved ticket on vol-a", ticket)
	}
	if ticket.Reserved != 120 || ticket.Progress != 0 || ticket.Generation != 1 {
		t.Fatalf("Admit = %+v, want 120 reserved at generation one with zero progress", ticket)
	}
	if ticket.IssuedAt != 1000 || ticket.ExpiresAt != 1050 || ticket.SettledAt != 0 {
		t.Fatalf("Admit = %+v, want an issue time of 1000 and a deadline of 1050", ticket)
	}
	view, ok := lease.LeaseInfo("vol-a")
	if !ok || view.State != impl.LeaseActive || view.Tickets != 1 || view.Reserved != 120 || view.Progress != 0 || view.ExpiresAt != 1050 {
		t.Fatalf("LeaseInfo = %+v/%v, want one active reservation on vol-a", view, ok)
	}
	if ids := lease.TicketsOf("vol-a"); len(ids) != 1 || ids[0] != "snap-a" {
		t.Fatalf("TicketsOf = %v, want [snap-a]", ids)
	}
	if all := lease.ListLeases(); len(all) != 1 || all[0].VolumeID != "vol-a" {
		t.Fatalf("ListLeases = %+v, want vol-a only", all)
	}
	budget := lease.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Reserved != 120 || budget.Remaining != 880 || budget.Volumes != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want 120 reserved with 880 left", budget)
	}
	if stats := lease.Stats(); stats.Admitted != 1 || stats.Volumes != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateVolumeAndBadRanges(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-b", "snap-b", 120, 1000)
	if _, err := lease.Admit(impl.SnapshotRequest{VolumeID: "vol-b", TicketID: "snap-b2", Reserve: 10}, 1000); !errors.Is(err, impl.ErrVolumeBusy) {
		t.Fatalf("second request on the same volume = %v, want ErrVolumeBusy", err)
	}
	if _, err := lease.Admit(impl.SnapshotRequest{VolumeID: "vol-c", TicketID: "snap-c", Reserve: 0}, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero reservation = %v, want ErrInvalidArgument", err)
	}
	if _, err := lease.Admit(impl.SnapshotRequest{VolumeID: "", TicketID: "snap-c", Reserve: 10}, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty volume identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := lease.Admit(impl.SnapshotRequest{VolumeID: "vol-c", TicketID: "snap-c", Reserve: 900}, 1000); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("reservation over the budget = %v, want ErrBudgetExhausted", err)
	}
	if _, err := lease.Admit(impl.SnapshotRequest{VolumeID: "vol-c", TicketID: "snap-b", Reserve: 10}, 1000); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate ticket identifier = %v, want ErrTicketExists", err)
	}
	if view, ok := lease.LeaseInfo("vol-c"); ok || view.Reserved != 0 {
		t.Fatalf("LeaseInfo(vol-c) = %+v/%v, want no lease after the rejected requests", view, ok)
	}
	if stats := lease.Stats(); stats.Rejected != 5 || stats.Admitted != 1 || stats.Volumes != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
	budget := lease.Budget()
	if budget.Reserved != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want the single reservation unchanged", budget)
	}
}

func TestAdmitBatchIsAllOrNothing(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	requests := []impl.SnapshotRequest{
		{VolumeID: "vol-1", TicketID: "snap-1", Reserve: 30},
		{VolumeID: "vol-2", TicketID: "snap-2", Reserve: 40},
		{VolumeID: "vol-3", TicketID: "snap-3", Reserve: 50},
	}
	group, err := lease.AdmitBatch(requests, 1000)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.VolumeID != requests[i].VolumeID || ticket.Reserved != requests[i].Reserve || ticket.State != impl.TicketReserved {
			t.Fatalf("batch ticket %d = %+v, want the requested reservation", i, ticket)
		}
	}
	if budget := lease.Budget(); budget.Reserved != 120 || budget.Tickets != 3 {
		t.Fatalf("Budget = %+v, want 120 reserved across three tickets", budget)
	}
	conflict := []impl.SnapshotRequest{
		{VolumeID: "vol-1", TicketID: "snap-1b", Reserve: 10},
		{VolumeID: "vol-4", TicketID: "snap-4", Reserve: 10},
	}
	if _, err := lease.AdmitBatch(conflict, 1010); !errors.Is(err, impl.ErrVolumeBusy) {
		t.Fatalf("batch with a busy volume = %v, want ErrVolumeBusy", err)
	}
	if _, ok := lease.LeaseInfo("vol-4"); ok {
		t.Fatalf("LeaseInfo(vol-4) reports a lease from a rejected batch")
	}
	if _, err := lease.AdmitBatch(nil, 1010); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if budget := lease.Budget(); budget.Reserved != 120 || budget.Tickets != 3 {
		t.Fatalf("Budget = %+v, want the batch rejection to leave the budget alone", budget)
	}
}

// 场景：续期
func TestRenewLeaseAdvancesCreationProgress(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-d", "snap-d", 120, 1000)
	renewed, err := lease.RenewLease("snap-d", 40, 1010)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.Progress != 40 || renewed.Advanced != 40 || renewed.Remaining != 80 || renewed.ExpiresAt != 1060 || renewed.Generation != 1 {
		t.Fatalf("RenewLease = %+v, want forty advanced and sixty left", renewed)
	}
	if renewed.Compared <= 0 || renewed.Compared > 32 {
		t.Fatalf("RenewLease compared %d records, want 1..32", renewed.Compared)
	}
	if view, ok := lease.LeaseInfo("vol-d"); !ok || view.Progress != 40 || view.Renewals != 1 || view.ExpiresAt != 1060 {
		t.Fatalf("LeaseInfo = %+v/%v, want progress forty after one renewal", view, ok)
	}
	if budget := lease.Budget(); budget.Reserved != 120 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want the reservation untouched by renewal", budget)
	}
	if stats := lease.Stats(); stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one renewal", stats)
	}
}

func TestRenewLeaseRejectsBackwardAndOversizedProgress(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-e", "snap-e", 120, 1000)
	if _, err := lease.RenewLease("snap-e", 40, 1005); err != nil {
		t.Fatalf("first RenewLease: %v", err)
	}
	if _, err := lease.RenewLease("snap-e", 40, 1006); !errors.Is(err, impl.ErrProgressOrder) {
		t.Fatalf("renewal with the same progress = %v, want ErrProgressOrder", err)
	}
	if _, err := lease.RenewLease("snap-e", 30, 1007); !errors.Is(err, impl.ErrProgressOrder) {
		t.Fatalf("renewal with backward progress = %v, want ErrProgressOrder", err)
	}
	if _, err := lease.RenewLease("snap-e", 105, 1008); !errors.Is(err, impl.ErrProgressRange) {
		t.Fatalf("renewal advancing past the policy step = %v, want ErrProgressRange", err)
	}
	if _, err := lease.RenewLease("snap-e", 121, 1009); !errors.Is(err, impl.ErrProgressRange) {
		t.Fatalf("renewal past the reservation = %v, want ErrProgressRange", err)
	}
	if _, err := lease.RenewLease("snap-missing", 10, 1009); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := lease.RenewLease("snap-e", 100, 1010); err != nil {
		t.Fatalf("second accepted RenewLease: %v", err)
	}
	renewed, err := lease.RenewLease("snap-e", 120, 1011)
	if err != nil {
		t.Fatalf("final RenewLease: %v", err)
	}
	if renewed.Progress != 120 || renewed.Remaining != 0 || renewed.Advanced != 20 {
		t.Fatalf("RenewLease = %+v, want the reservation fully covered", renewed)
	}
	if view, ok := lease.LeaseInfo("vol-e"); !ok || view.Progress != 120 || view.Renewals != 3 {
		t.Fatalf("LeaseInfo = %+v/%v, want three accepted renewals", view, ok)
	}
}

// 场景：到期
func TestExpireDropsStaleTicketsAndReleasesVolume(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-f", "snap-f", 30, 1000)
	admitSnapshot(t, lease, "vol-g", "snap-g", 70, 1020)
	view := lease.Expire(1050)
	if view.At != 1050 || view.Tickets != 1 || view.Volumes != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one stale ticket releasing thirty", view)
	}
	if ticket, ok := lease.TicketInfo("snap-f"); !ok || ticket.State != impl.TicketExpired {
		t.Fatalf("TicketInfo(snap-f) = %+v/%v, want the expired ticket", ticket, ok)
	}
	if _, ok := lease.LeaseInfo("vol-f"); ok {
		t.Fatalf("LeaseInfo(vol-f) keeps an expired lease")
	}
	if ticket, ok := lease.TicketInfo("snap-g"); !ok || ticket.State != impl.TicketReserved {
		t.Fatalf("TicketInfo(snap-g) = %+v/%v, want the live ticket", ticket, ok)
	}
	if budget := lease.Budget(); budget.Reserved != 70 || budget.Remaining != 930 || budget.Volumes != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want only snap-g reserved", budget)
	}
	if stats := lease.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expiry", stats)
	}
}

// 场景：冻结
func TestFreezeThawStopsSnapshotWork(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-h", "snap-h", 20, 1000)
	frozen, err := lease.FreezeState("volume-maintenance")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "volume-maintenance" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen lease holding one ticket", frozen)
	}
	if _, err := lease.Admit(impl.SnapshotRequest{VolumeID: "vol-i", TicketID: "snap-i", Reserve: 10}, 1005); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen lease = %v, want ErrFrozen", err)
	}
	if _, err := lease.RenewLease("snap-h", 10, 1006); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen lease = %v, want ErrFrozen", err)
	}
	if _, err := lease.Settle("snap-h", 1007); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen lease = %v, want ErrFrozen", err)
	}
	if _, err := lease.Abandon("snap-h", "cancelled", 1008); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("abandonment on a frozen lease = %v, want ErrFrozen", err)
	}
	if view := lease.Expire(2000); view.Tickets != 0 || view.Released != 0 {
		t.Fatalf("Expire on a frozen lease = %+v, want no expiry", view)
	}
	if view := lease.Rotate(2000); view.Generation != 0 {
		t.Fatalf("Rotate on a frozen lease = %+v, want no rotation", view)
	}
	if _, err := lease.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := lease.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running lease", thawed)
	}
	if ticket, ok := lease.TicketInfo("snap-h"); !ok || ticket.State != impl.TicketReserved || ticket.Progress != 0 {
		t.Fatalf("TicketInfo after thaw = %+v/%v, want the untouched ticket", ticket, ok)
	}
	if _, err := lease.RenewLease("snap-h", 20, 1010); err != nil {
		t.Fatalf("RenewLease after thaw: %v", err)
	}
	if _, err := lease.Settle("snap-h", 1015); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := lease.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := lease.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 || stats.Settled != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw, one admission and one settlement", stats)
	}
}

// 场景：并发
func TestConcurrentDistinctVolumesAdmitIndependently(t *testing.T) {
	policy := snapshotPolicy()
	policy.MaxVolumes = 8
	policy.MaxTickets = 8
	lease := impl.NewSnapshotLease(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = lease.Admit(impl.SnapshotRequest{
				VolumeID: fmt.Sprintf("vol-%02d", n),
				TicketID: fmt.Sprintf("snap-%02d", n),
				Reserve:  10,
			}, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if all := lease.ListLeases(); len(all) != writers {
		t.Fatalf("ListLeases = %+v, want %d leases", all, writers)
	}
	if budget := lease.Budget(); budget.Tickets != writers || budget.Reserved != writers*10 {
		t.Fatalf("Budget = %+v, want %d reservations", budget, writers)
	}
	if stats := lease.Stats(); stats.Admitted != int64(writers) {
		t.Fatalf("Stats = %+v, want %d admissions", stats, writers)
	}
}
