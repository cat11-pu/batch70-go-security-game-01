package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-snapshot-lease"
)

// 场景：结算
func TestSettleReleasesVolumeOnCompletion(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-j", "snap-j", 100, 1000)
	if _, err := lease.RenewLease("snap-j", 60, 1010); err != nil {
		t.Fatalf("first RenewLease: %v", err)
	}
	if _, err := lease.RenewLease("snap-j", 100, 1020); err != nil {
		t.Fatalf("second RenewLease: %v", err)
	}
	settled, err := lease.Settle("snap-j", 1030)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.Progress != 100 || settled.Charged != 100 || settled.Remaining != 900 || settled.Generation != 1 || settled.At != 1030 {
		t.Fatalf("Settle = %+v, want one hundred bytes charged with 900 left", settled)
	}
	if settled.Compared <= 0 || settled.Compared > 32 {
		t.Fatalf("Settle compared %d records, want 1..32", settled.Compared)
	}
	if _, ok := lease.LeaseInfo("vol-j"); ok {
		t.Fatalf("LeaseInfo(vol-j) still reports the completed lease")
	}
	if ticket, ok := lease.TicketInfo("snap-j"); !ok || ticket.State != impl.TicketSettled || ticket.SettledAt != 1030 {
		t.Fatalf("TicketInfo = %+v/%v, want the settled ticket", ticket, ok)
	}
	budget := lease.Budget()
	if budget.Used != 100 || budget.Reserved != 0 || budget.Remaining != 900 || budget.Volumes != 0 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want one hundred charged and no reservation", budget)
	}
	fresh := admitSnapshot(t, lease, "vol-j", "snap-j2", 40, 1035)
	if fresh.Generation != 1 || fresh.VolumeID != "vol-j" {
		t.Fatalf("Admit after completion = %+v, want the same volume at generation one", fresh)
	}
	if stats := lease.Stats(); stats.Settled != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one settlement and two admissions", stats)
	}
}

func TestSettleRejectsIncompleteAndReplay(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-k", "snap-k", 100, 1000)
	if _, err := lease.RenewLease("snap-k", 40, 1005); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if _, err := lease.Settle("snap-k", 1010); !errors.Is(err, impl.ErrIncomplete) {
		t.Fatalf("settlement of a half-created snapshot = %v, want ErrIncomplete", err)
	}
	if _, err := lease.Settle("snap-missing", 1010); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := lease.RenewLease("snap-k", 100, 1015); err != nil {
		t.Fatalf("completing RenewLease: %v", err)
	}
	if _, err := lease.Settle("snap-k", 1020); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := lease.Settle("snap-k", 1025); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := lease.Abandon("snap-k", "too-late", 1030); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("abandonment of a settled ticket = %v, want ErrTicketSettled", err)
	}
	if budget := lease.Budget(); budget.Used != 100 || budget.Reserved != 0 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred charged after the rejected retries", budget)
	}
	if stats := lease.Stats(); stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want three rejections", stats)
	}
}

// 场景：轮换
func TestRotateAdvancesGenerationAndVoidsTickets(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	old := admitSnapshot(t, lease, "vol-l", "snap-l", 40, 1000)
	admitSnapshot(t, lease, "vol-m", "snap-m", 60, 1000)
	view := lease.Rotate(1100)
	if view.Generation != 2 || view.Tickets != 2 || view.Volumes != 2 || view.Released != 100 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two with two released tickets", view)
	}
	if lease.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", lease.Generation())
	}
	if _, err := lease.Settle(old.TicketID, 1105); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if _, ok := lease.LeaseInfo("vol-l"); ok {
		t.Fatalf("LeaseInfo(vol-l) survived the rotation")
	}
	budget := lease.Budget()
	if budget.Generation != 2 || budget.Used != 0 || budget.Reserved != 0 || budget.Remaining != 1000 || budget.Volumes != 0 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := admitSnapshot(t, lease, "vol-l", "snap-l2", 25, 1110)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := lease.Stats(); stats.Rotations != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one rotation and three admissions", stats)
	}
}

func TestAbandonReleasesReservationWithoutCompletion(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-n", "snap-n", 120, 1000)
	abandoned, err := lease.Abandon("snap-n", "client-cancelled", 1010)
	if err != nil {
		t.Fatalf("Abandon: %v", err)
	}
	if abandoned.State != impl.TicketAbandoned || abandoned.VolumeID != "vol-n" || abandoned.Progress != 0 {
		t.Fatalf("Abandon = %+v, want the abandoned ticket unchanged", abandoned)
	}
	if _, ok := lease.LeaseInfo("vol-n"); ok {
		t.Fatalf("LeaseInfo(vol-n) keeps an abandoned lease")
	}
	budget := lease.Budget()
	if budget.Used != 0 || budget.Reserved != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the reservation returned", budget)
	}
	if _, err := lease.Abandon("snap-n", "again", 1015); !errors.Is(err, impl.ErrTicketAbandoned) {
		t.Fatalf("repeated abandonment = %v, want ErrTicketAbandoned", err)
	}
	if _, err := lease.Abandon("snap-missing", "again", 1015); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("abandonment of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if stats := lease.Stats(); stats.Abandoned != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one abandonment and two rejections", stats)
	}
}

// 场景：恢复
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	policy := snapshotPolicy()
	policy.MaxPerVolume = 2
	lease := impl.NewSnapshotLease(policy)
	admitSnapshot(t, lease, "vol-o", "snap-o", 100, 1000)
	if _, err := lease.RenewLease("snap-o", 40, 1010); err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	admitSnapshot(t, lease, "vol-p", "snap-p", 60, 1020)
	data, err := lease.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewSnapshotLease(impl.LeasePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	budget := target.Budget()
	if budget.Used != 0 || budget.Reserved != 160 || budget.Remaining != 840 || budget.Volumes != 2 || budget.Tickets != 2 {
		t.Fatalf("Budget after restore = %+v, want two reservations", budget)
	}
	if view, ok := target.LeaseInfo("vol-o"); !ok || view.Progress != 40 || view.Reserved != 100 {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want progress forty", view, ok)
	}
	if ticket, ok := target.TicketInfo("snap-o"); !ok || ticket.Progress != 40 || ticket.State != impl.TicketReserved {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the live ticket", ticket, ok)
	}
	if _, err := target.RenewLease("snap-p", 60, 1030); err != nil {
		t.Fatalf("RenewLease after restore: %v", err)
	}
	if _, err := target.Settle("snap-p", 1035); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 60 || budget.Reserved != 100 || budget.Remaining != 840 {
		t.Fatalf("Budget after restored settlement = %+v, want sixty charged", budget)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	lease := impl.NewSnapshotLease(snapshotPolicy())
	admitSnapshot(t, lease, "vol-q", "snap-q", 80, 1000)
	for i, payload := range [][]byte{nil, {}, []byte("not-a-snapshot-lease"), []byte("{")} {
		if err := lease.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := lease.Budget(); budget.Reserved != 80 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous lease", i, budget)
		}
		if ticket, ok := lease.TicketInfo("snap-q"); !ok || ticket.State != impl.TicketReserved {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, ticket, ok)
		}
	}
}

// 场景：并发续期
func TestConcurrentDistinctTicketsRenewIndependently(t *testing.T) {
	policy := snapshotPolicy()
	policy.MaxVolumes = 8
	policy.MaxTickets = 8
	lease := impl.NewSnapshotLease(policy)
	for i := 0; i < 8; i++ {
		admitSnapshot(t, lease, fmt.Sprintf("vol-r%02d", i), fmt.Sprintf("snap-r%02d", i), 10, 1000)
	}
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = lease.RenewLease(fmt.Sprintf("snap-r%02d", n), 10, 1010)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("renewer %d: RenewLease: %v", i, err)
		}
	}
	for i := 0; i < 8; i++ {
		view, ok := lease.LeaseInfo(fmt.Sprintf("vol-r%02d", i))
		if !ok || view.Progress != 10 {
			t.Fatalf("LeaseInfo(vol-r%02d) = %+v/%v, want progress ten", i, view, ok)
		}
	}
	if budget := lease.Budget(); budget.Reserved != 80 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want eighty reserved", budget)
	}
	if stats := lease.Stats(); stats.Renewed != 8 {
		t.Fatalf("Stats = %+v, want eight renewals", stats)
	}
}

// 场景：宽规模
func TestWideSnapshotLeaseMeetsLatencyAndCompareBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{60000, 120000} {
		policy := impl.LeasePolicy{
			MaxVolumes:   total,
			MaxTickets:   total,
			MaxPerVolume: 1,
			VolumeBudget: total * 4,
			MaxProgress:  1 << 20,
			TicketLife:   1 << 40,
			MaxCompares:  maxCompare,
		}
		lease := impl.NewSnapshotLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			volumeID := fmt.Sprintf("vol-%07d", i)
			ticketID := fmt.Sprintf("snap-%07d", i)
			if _, err := lease.Admit(impl.SnapshotRequest{VolumeID: volumeID, TicketID: ticketID, Reserve: 2}, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, volumeID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("snap-%07d", i%total)
			start := time.Now()
			view, err := lease.RenewLease(ticketID, 2, 1010)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: RenewLease(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: RenewLease compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 400*time.Microsecond {
			t.Fatalf("%d tickets p99 renew = %v, want at most 400us", total, p99)
		}
		if stats := lease.Stats(); stats.Tickets != total || stats.Admitted != int64(total) || stats.Renewed != probes {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
