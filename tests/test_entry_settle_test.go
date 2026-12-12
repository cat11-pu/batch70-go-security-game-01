package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-instance-entry-lease"
)

func TestSettleRenewsLeaseExpiry(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	receipt := settleEntry(t, w, "dungeon-01/raid#1", 5)
	want := impl.EntryReceipt{
		TicketID:   "dungeon-01/raid#1",
		InstanceID: "dungeon-01",
		TeamID:     "raid",
		Slots:      8,
		Expires:    25,
		Generation: 1,
		Settled:    1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	admitEntry(t, w, "dungeon-01", "raid", 4)
	second := settleEntry(t, w, "dungeon-01/raid#2", 12)
	if second.Expires != 32 || second.Settled != 2 {
		t.Fatalf("second Settle = %+v, want an expiry of 32 on the second settlement", second)
	}
	if expiry, ok := w.LeaseExpiry("dungeon-01"); !ok || expiry != 32 {
		t.Fatalf("LeaseExpiry = %d/%v, want 32", expiry, ok)
	}
}

func TestSettleConsumesTicketOnce(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	settleEntry(t, w, "dungeon-01/raid#1", 4)
	if _, err := w.Settle("dungeon-01/raid#1", 6); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle("dungeon-01/missing", 6); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	tickets, err := w.TicketsFor("dungeon-01")
	if err != nil || len(tickets) != 1 || !tickets[0].Settled {
		t.Fatalf("TicketsFor = %+v/%v, want one settled ticket", tickets, err)
	}
	if pending, err := w.Pending("dungeon-01"); err != nil || len(pending) != 0 {
		t.Fatalf("Pending = %+v/%v, want none", pending, err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats() = %+v, want one settled ticket", stats)
	}
}

func TestInstanceInfoReportsSlotsAndExpiry(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	admitEntry(t, w, "dungeon-01", "raid", 4)
	settleEntry(t, w, "dungeon-01/raid#1", 3)
	view, ok := w.InstanceInfo("dungeon-01")
	if !ok || view.Slots != 12 || view.Entries != 2 || view.Expires != 23 {
		t.Fatalf("InstanceInfo = %+v/%v, want twelve slots and an expiry of 23", view, ok)
	}
	if used, ok := w.UsedSlots("dungeon-01"); !ok || used != 12 {
		t.Fatalf("UsedSlots = %d/%v, want 12", used, ok)
	}
	if remaining, ok := w.RemainingSlots("dungeon-01"); !ok || remaining != 52 {
		t.Fatalf("RemainingSlots = %d/%v, want 52", remaining, ok)
	}
	if count, ok := w.EventCount("dungeon-01"); !ok || count != 2 {
		t.Fatalf("EventCount = %d/%v, want 2", count, ok)
	}
	if ticket, ok := w.TicketInfo("dungeon-01/raid#2"); !ok || ticket.Settled || ticket.Slots != 4 {
		t.Fatalf("TicketInfo = %+v/%v, want the pending second ticket", ticket, ok)
	}
	if _, ok := w.InstanceInfo("ghost"); ok {
		t.Fatal("InstanceInfo reported an unknown instance")
	}
}

func TestConcurrentSettleDistinctTickets(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	const writers = 8
	for i := 0; i < writers; i++ {
		admitEntry(t, w, "dungeon-01", "raid", 1)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	expiries := make([]int, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			receipt, err := w.Settle(fmt.Sprintf("dungeon-01/raid#%d", n+1), 7)
			errs[n] = err
			expiries[n] = receipt.Expires
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Settle: %v", i, err)
		}
		if expiries[i] != 27 {
			t.Fatalf("writer %d: expiry = %d, want 27", i, expiries[i])
		}
	}
	if expiry, ok := w.LeaseExpiry("dungeon-01"); !ok || expiry != 27 {
		t.Fatalf("LeaseExpiry after the race = %d/%v, want 27", expiry, ok)
	}
	view, ok := w.InstanceInfo("dungeon-01")
	if !ok || view.Slots != writers || view.Entries != writers {
		t.Fatalf("InstanceInfo after the race = %+v/%v, want %d slots", view, ok, writers)
	}
	if stats := w.Stats(); stats.Settled != writers || stats.Tickets != writers {
		t.Fatalf("Stats() = %+v, want %d settled tickets", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsLeases(t *testing.T) {
	src := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, src, "dungeon-01", "raid", 8)
	settleEntry(t, src, "dungeon-01/raid#1", 5)
	admitEntry(t, src, "dungeon-01", "raid", 4)
	admitEntry(t, src, "crypt-02", "solo", 2)
	payload, err := src.Capture()
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("Capture returned an empty payload")
	}

	target := impl.NewInstanceEntryLease(impl.EntryPolicy{MaxInstances: 1, MaxTeams: 1, MaxSlots: 1, LeaseTTL: 1, CompareBudget: 1})
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	view, ok := target.InstanceInfo("dungeon-01")
	if !ok || view.Slots != 12 || view.Entries != 2 || view.Expires != 25 || view.TeamID != "raid" {
		t.Fatalf("InstanceInfo after restore = %+v/%v, want the raid lease with an expiry of 25", view, ok)
	}
	if expiry, ok := target.LeaseExpiry("dungeon-01"); !ok || expiry != 25 {
		t.Fatalf("LeaseExpiry after restore = %d/%v, want 25", expiry, ok)
	}
	if remaining, ok := target.RemainingSlots("dungeon-01"); !ok || remaining != 52 {
		t.Fatalf("RemainingSlots after restore = %d/%v, want 52", remaining, ok)
	}
	if stats := target.Stats(); stats.Admitted != 3 || stats.Settled != 1 || stats.Tickets != 3 {
		t.Fatalf("Stats after restore = %+v, want three admissions and one settlement", stats)
	}
	ticket := admitEntry(t, target, "dungeon-01", "raid", 1)
	if ticket.Seq != 3 || ticket.Generation != 1 || ticket.TicketID != "dungeon-01/raid#3" {
		t.Fatalf("Admit after restore = %+v, want the third entry event of generation one", ticket)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-an-entry-lease"),
		[]byte("{"),
		[]byte(`{"instances":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := w.Restore(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := w.InstanceInfo("dungeon-01")
		if !ok || view.Slots != 8 || view.Entries != 1 || view.TeamID != "raid" {
			t.Fatalf("InstanceInfo after payload %d = %+v/%v, want the untouched lease", i, view, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Tickets != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewInstanceEntryLease(entryPolicy())
	admitEntry(t, w, "dungeon-01", "raid", 8)
	admitEntry(t, w, "crypt-02", "solo", 4)
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Instances != 0 || report.Recycled != 2 || report.Tickets != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed leases", report)
	}
	if got := w.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := w.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := w.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	ticket := admitEntry(t, w, "dungeon-01", "raid", 2)
	if ticket.Seq != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want the first entry event of generation two", ticket)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one live ticket", stats)
	}
}

func TestWideScaleEntryCompareBudget(t *testing.T) {
	policy := impl.EntryPolicy{
		MaxInstances:  8000,
		MaxTeams:      8000,
		MaxSlots:      16,
		LeaseTTL:      100,
		CompareBudget: 24,
	}
	w := impl.NewInstanceEntryLease(policy)
	const instances = 8000
	const tickets = 60000

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	admitDurations := make([]time.Duration, 0, tickets)
	for i := 0; i < instances; i++ {
		instanceID := fmt.Sprintf("instance-%04d", i)
		teamID := fmt.Sprintf("team-%04d", i)
		entries := 7
		if i < 4000 {
			entries = 8
		}
		for n := 0; n < entries; n++ {
			start := time.Now()
			ticket, err := w.Admit(instanceID, teamID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s: Admit: %v", instanceID, err)
			}
			if ticket.Slots != 1 {
				t.Fatalf("%s: slots = %d, want 1", instanceID, ticket.Slots)
			}
			admitDurations = append(admitDurations, elapsed)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 36<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 36 MiB", tickets, used)
	}

	sort.Slice(admitDurations, func(i, j int) bool { return admitDurations[i] < admitDurations[j] })
	p99 := admitDurations[len(admitDurations)*99/100-1]
	if p99 > 220*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 220us", p99)
	}

	settled := 0
	for i := 0; i < instances; i++ {
		instanceID := fmt.Sprintf("instance-%04d", i)
		teamID := fmt.Sprintf("team-%04d", i)
		entries := 7
		if i < 4000 {
			entries = 8
		}
		for n := 1; n <= entries; n++ {
			ticketID := fmt.Sprintf("%s/%s#%d", instanceID, teamID, n)
			receipt, err := w.Settle(ticketID, 50)
			if err != nil {
				t.Fatalf("%s: Settle: %v", ticketID, err)
			}
			if receipt.Expires != 150 {
				t.Fatalf("%s: expiry = %d, want 150", ticketID, receipt.Expires)
			}
			used, limit := w.CompareBudget()
			if limit != int64(policy.CompareBudget) {
				t.Fatalf("%s: compare limit = %d, want %d", ticketID, limit, policy.CompareBudget)
			}
			if used <= 0 || used > limit {
				t.Fatalf("%s: entry check compared %d leases, want 1..%d", ticketID, used, limit)
			}
			settled++
		}
	}
	if settled != tickets {
		t.Fatalf("settled %d tickets, want %d", settled, tickets)
	}

	if stats := w.Stats(); stats.Admitted != tickets || stats.Settled != tickets || stats.Tickets != tickets || stats.Instances != instances {
		t.Fatalf("Stats() = %+v, want %d tickets on %d instances", stats, tickets, instances)
	}
	remaining, ok := w.RemainingSlots("instance-0000")
	if !ok || remaining != policy.MaxSlots-8 {
		t.Fatalf("RemainingSlots(instance-0000) = %d/%v, want %d", remaining, ok, policy.MaxSlots-8)
	}
}
