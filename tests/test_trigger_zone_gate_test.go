package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-trigger-zone-gate"
)

func gatePolicy() impl.ZonePolicy {
	return impl.ZonePolicy{
		MaxZones:      8,
		MaxActors:     32,
		MaxResidents:  8,
		DwellTTL:      20,
		CompareBudget: 16,
	}
}

func admitDwell(t *testing.T, w *impl.TriggerZoneGate, zone, actor string) impl.DwellTicket {
	t.Helper()
	ticket, err := w.Admit(zone, actor)
	if err != nil {
		t.Fatalf("Admit(%q,%q): %v", zone, actor, err)
	}
	return ticket
}

func settleDwell(t *testing.T, w *impl.TriggerZoneGate, ticketID string, detection, now int64) impl.DwellReceipt {
	t.Helper()
	receipt, err := w.Settle(ticketID, detection, now)
	if err != nil {
		t.Fatalf("Settle(%q,%d,%d): %v", ticketID, detection, now, err)
	}
	return receipt
}

func leaveDwell(t *testing.T, w *impl.TriggerZoneGate, zone, actor string, now int64) impl.DwellReceipt {
	t.Helper()
	receipt, err := w.Leave(zone, actor, now)
	if err != nil {
		t.Fatalf("Leave(%q,%q,%d): %v", zone, actor, now, err)
	}
	return receipt
}

func TestApplyPolicyAdoptsGateBounds(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	want := impl.ZonePolicy{
		MaxZones:      10,
		MaxActors:     40,
		MaxResidents:  6,
		DwellTTL:      30,
		CompareBudget: 12,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	noZones := want
	noZones.MaxZones = 0
	if err := w.ApplyPolicy(noZones); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero zones = %v, want ErrInvalidArgument", err)
	}
	noActors := want
	noActors.MaxActors = 0
	if err := w.ApplyPolicy(noActors); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero actors = %v, want ErrInvalidArgument", err)
	}
	noResidents := want
	noResidents.MaxResidents = 0
	if err := w.ApplyPolicy(noResidents); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero residents = %v, want ErrInvalidArgument", err)
	}
	noTTL := want
	noTTL.DwellTTL = -1
	if err := w.ApplyPolicy(noTTL); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a negative dwell ttl = %v, want ErrInvalidArgument", err)
	}
	noCompare := want
	noCompare.CompareBudget = 0
	if err := w.ApplyPolicy(noCompare); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := w.ListZones(); len(list) != 0 {
		t.Fatalf("ListZones() = %+v, want none", list)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitIssuesDwellTicket(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	ticket := admitDwell(t, w, "arena-01", "pilot")
	want := impl.DwellTicket{
		TicketID:   "arena-01/pilot#1",
		ZoneID:     "arena-01",
		ActorID:    "pilot",
		Seq:        1,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := w.TicketInfo("arena-01/pilot#1")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	view, ok := w.ZoneInfo("arena-01")
	if !ok || view.ZoneID != "arena-01" || view.Residents != 1 || view.Tickets != 1 || view.ExpiresAt != 0 || view.Generation != 1 {
		t.Fatalf("ZoneInfo = %+v/%v, want one resident holding one ticket", view, ok)
	}
	if view.Frozen || view.Sealed {
		t.Fatalf("ZoneInfo = %+v, want an active unfrozen zone", view)
	}
	if list := w.ListZones(); len(list) != 1 || list[0].ZoneID != "arena-01" {
		t.Fatalf("ListZones() = %+v, want the arena-01 zone", list)
	}
}

func TestAdmitRejectsDuplicateActor(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "arena-01", "pilot")
	if _, err := w.Admit("arena-01", "pilot"); !errors.Is(err, impl.ErrActorPresent) {
		t.Fatalf("second entry of one actor = %v, want ErrActorPresent", err)
	}
	if _, err := w.Admit("arena-01", ""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty actor = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("", "pilot"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty zone = %v, want ErrInvalidArgument", err)
	}
	second := admitDwell(t, w, "arena-01", "scout")
	if second.Seq != 2 || second.TicketID != "arena-01/scout#2" {
		t.Fatalf("second actor ticket = %+v, want the second ticket of the zone", second)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 3 || stats.Zones != 1 || stats.Tickets != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and three rejected", stats)
	}
}

func TestAdmitRejectsOverResidentCapacity(t *testing.T) {
	policy := gatePolicy()
	policy.MaxResidents = 2
	w := impl.NewTriggerZoneGate(policy)
	admitDwell(t, w, "arena-01", "alpha")
	admitDwell(t, w, "arena-01", "bravo")
	if _, err := w.Admit("arena-01", "charlie"); !errors.Is(err, impl.ErrResidentLimit) {
		t.Fatalf("entry above the resident cap = %v, want ErrResidentLimit", err)
	}
	if occupancy, ok := w.Occupancy("arena-01"); !ok || occupancy != 2 {
		t.Fatalf("Occupancy = %d/%v, want 2", occupancy, ok)
	}
	leaveDwell(t, w, "arena-01", "bravo", 4)
	third := admitDwell(t, w, "arena-01", "charlie")
	if third.Seq != 3 || third.TicketID != "arena-01/charlie#3" {
		t.Fatalf("admission after a release = %+v, want the third ticket of the zone", third)
	}
	if occupancy, ok := w.Occupancy("arena-01"); !ok || occupancy != 2 {
		t.Fatalf("Occupancy after the replacement = %d/%v, want 2", occupancy, ok)
	}
	if stats := w.Stats(); stats.Admitted != 3 || stats.Rejected != 1 || stats.Released != 1 {
		t.Fatalf("Stats() = %+v, want three admissions, one rejection and one release", stats)
	}
}

func TestSettleRenewsDwellWindow(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "arena-01", "pilot")
	receipt := settleDwell(t, w, "arena-01/pilot#1", 1, 10)
	want := impl.DwellReceipt{
		TicketID:   "arena-01/pilot#1",
		ZoneID:     "arena-01",
		ActorID:    "pilot",
		Detections: 1,
		ExpiresAt:  30,
		Generation: 1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	second := settleDwell(t, w, "arena-01/pilot#1", 2, 15)
	if second.Detections != 2 || second.ExpiresAt != 35 {
		t.Fatalf("second Settle = %+v, want two detections and an expiry of 35", second)
	}
	if expiry, ok := w.DwellExpiry("arena-01"); !ok || expiry != 35 {
		t.Fatalf("DwellExpiry = %d/%v, want 35", expiry, ok)
	}
	view, ok := w.ZoneInfo("arena-01")
	if !ok || view.Residents != 1 || view.Tickets != 1 || view.ExpiresAt != 35 {
		t.Fatalf("ZoneInfo = %+v/%v, want one resident and an expiry of 35", view, ok)
	}
}

func TestSettleRejectsStaleDetection(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "arena-01", "pilot")
	settleDwell(t, w, "arena-01/pilot#1", 4, 4)
	if _, err := w.Settle("arena-01/pilot#1", 4, 9); !errors.Is(err, impl.ErrDetectionStale) {
		t.Fatalf("repeated detection sequence = %v, want ErrDetectionStale", err)
	}
	if _, err := w.Settle("arena-01/pilot#1", 3, 9); !errors.Is(err, impl.ErrDetectionStale) {
		t.Fatalf("older detection sequence = %v, want ErrDetectionStale", err)
	}
	if _, err := w.Settle("arena-01/ghost#1", 5, 9); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	leaveDwell(t, w, "arena-01", "pilot", 10)
	if _, err := w.Settle("arena-01/pilot#1", 5, 11); !errors.Is(err, impl.ErrTicketReleased) {
		t.Fatalf("Settle on a released ticket = %v, want ErrTicketReleased", err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Rejected != 4 || stats.Released != 1 {
		t.Fatalf("Stats() = %+v, want one settlement, four rejections and one release", stats)
	}
}

func TestLeaveReleasesTicket(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "arena-01", "pilot")
	admitDwell(t, w, "arena-01", "scout")
	receipt := leaveDwell(t, w, "arena-01", "pilot", 5)
	if !receipt.Released || receipt.TicketID != "arena-01/pilot#1" || receipt.ExpiresAt != 0 {
		t.Fatalf("Leave = %+v, want a released pilot ticket", receipt)
	}
	if occupancy, ok := w.Occupancy("arena-01"); !ok || occupancy != 1 {
		t.Fatalf("Occupancy after one departure = %d/%v, want 1", occupancy, ok)
	}
	if _, err := w.Leave("arena-01", "pilot", 6); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("second Leave = %v, want ErrTicketMissing", err)
	}
	if view, ok := w.ZoneInfo("arena-01"); !ok || view.Sealed {
		t.Fatalf("ZoneInfo with one resident = %+v/%v, want an unsealed zone", view, ok)
	}
	leaveDwell(t, w, "arena-01", "scout", 7)
	view, ok := w.ZoneInfo("arena-01")
	if !ok || !view.Sealed || view.Residents != 0 || view.Tickets != 0 {
		t.Fatalf("ZoneInfo after the last departure = %+v/%v, want a sealed zone", view, ok)
	}
	if occupancy, ok := w.Occupancy("arena-01"); ok || occupancy != 0 {
		t.Fatalf("Occupancy on a sealed zone = %d/%v, want no occupancy", occupancy, ok)
	}
	fresh := admitDwell(t, w, "arena-01", "pilot")
	if fresh.Seq != 1 || fresh.TicketID != "arena-01/pilot#1" {
		t.Fatalf("Admit after sealing = %+v, want a fresh first ticket", fresh)
	}
	if reopened, ok := w.ZoneInfo("arena-01"); !ok || reopened.Sealed || reopened.Residents != 1 {
		t.Fatalf("ZoneInfo after reopening = %+v/%v, want an active zone", reopened, ok)
	}
}

func TestFreezeStateRejectsNewTickets(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "arena-01", "pilot")
	view, err := w.FreezeState("arena-01")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Residents != 1 || view.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen zone keeping its resident", view)
	}
	if _, err := w.Admit("arena-01", "scout"); !errors.Is(err, impl.ErrZoneFrozen) {
		t.Fatalf("Admit for a new actor on a frozen zone = %v, want ErrZoneFrozen", err)
	}
	if _, err := w.Admit("arena-01", "pilot"); !errors.Is(err, impl.ErrZoneFrozen) {
		t.Fatalf("Admit for the resident on a frozen zone = %v, want ErrZoneFrozen", err)
	}
	if _, err := w.FreezeState("ghost"); !errors.Is(err, impl.ErrZoneMissing) {
		t.Fatalf("FreezeState on an unknown zone = %v, want ErrZoneMissing", err)
	}
	if _, err := w.FreezeState("arena-01"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("FreezeState on a frozen zone = %v, want ErrInvalidArgument", err)
	}
	thawed, err := w.ThawState("arena-01")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen {
		t.Fatalf("ThawState = %+v, want an unfrozen zone", thawed)
	}
	if _, err := w.ThawState("arena-01"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen zone = %v, want ErrInvalidArgument", err)
	}
	ticket := admitDwell(t, w, "arena-01", "scout")
	if ticket.Seq != 2 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want the second ticket of generation one", ticket)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw, two admissions and five rejections", stats)
	}
}

func TestExpireReleasesTimedOutZone(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "arena-01", "pilot")
	settleDwell(t, w, "arena-01/pilot#1", 1, 5)
	admitDwell(t, w, "crypt-02", "scout")
	settleDwell(t, w, "crypt-02/scout#1", 1, 10)
	kept, err := w.Expire(24)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if kept.Released != 0 || kept.Sealed != 0 || kept.Zones != 2 || kept.Tickets != 2 {
		t.Fatalf("Expire = %+v, want both zones kept", kept)
	}
	released, err := w.Expire(25)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if released.Released != 1 || released.Sealed != 1 || released.Zones != 1 || released.Tickets != 1 {
		t.Fatalf("second Expire = %+v, want the arena dwell released", released)
	}
	view, ok := w.ZoneInfo("arena-01")
	if !ok || !view.Sealed || view.Residents != 0 || view.Tickets != 0 || view.ExpiresAt != 0 {
		t.Fatalf("ZoneInfo after expiry = %+v/%v, want a sealed tombstone", view, ok)
	}
	if list := w.ListZones(); len(list) != 1 || list[0].ZoneID != "crypt-02" {
		t.Fatalf("ListZones after expiry = %+v, want only crypt-02", list)
	}
	if _, ok := w.DwellExpiry("arena-01"); ok {
		t.Fatal("DwellExpiry reported a sealed zone")
	}
	if _, ok := w.Occupancy("arena-01"); ok {
		t.Fatal("Occupancy reported a sealed zone")
	}
	fresh := admitDwell(t, w, "arena-01", "pilot")
	if fresh.Seq != 1 || fresh.Generation != 1 {
		t.Fatalf("Admit after the tombstone = %+v, want a fresh first ticket", fresh)
	}
	if stats := w.Stats(); stats.Expired != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want one expiry and three admissions", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "arena-01", "pilot")
	admitDwell(t, w, "crypt-02", "scout")
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Zones != 0 || report.Tickets != 0 || report.Released != 2 {
		t.Fatalf("Rotate = %+v, want generation two with two released tickets", report)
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
	ticket := admitDwell(t, w, "arena-01", "pilot")
	if ticket.Seq != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want the first ticket of generation two", ticket)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Tickets != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want one rotation and one live ticket", stats)
	}
}

func TestZoneInfoAndListing(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "zeta", "raid")
	admitDwell(t, w, "alpha", "raid")
	admitDwell(t, w, "mid", "solo")
	admitDwell(t, w, "mid", "scout")
	settleDwell(t, w, "alpha/raid#1", 1, 3)
	settleDwell(t, w, "mid/solo#1", 1, 6)
	list := w.ListZones()
	if len(list) != 3 {
		t.Fatalf("ListZones returned %d zones, want 3", len(list))
	}
	want := []string{"alpha", "mid", "zeta"}
	for i, id := range want {
		if list[i].ZoneID != id {
			t.Fatalf("ListZones[%d] = %q, want %q", i, list[i].ZoneID, id)
		}
	}
	if _, ok := w.ZoneInfo("ghost"); ok {
		t.Fatal("ZoneInfo reported an unknown zone")
	}
	tickets, err := w.TicketsFor("mid")
	if err != nil || len(tickets) != 2 || tickets[0].ActorID != "scout" || tickets[1].ActorID != "solo" {
		t.Fatalf("TicketsFor = %+v/%v, want the scout ticket before the solo ticket", tickets, err)
	}
	if expiry, ok := w.DwellExpiry("mid"); !ok || expiry != 26 {
		t.Fatalf("DwellExpiry(mid) = %d/%v, want 26", expiry, ok)
	}
	if used, limit := w.CompareBudget(); limit != int64(gatePolicy().CompareBudget) {
		t.Fatalf("CompareBudget limit = %d, want %d", limit, gatePolicy().CompareBudget)
	} else if used < 0 || used > limit {
		t.Fatalf("CompareBudget used = %d, want 0..%d", used, limit)
	}
}

func TestConcurrentSettleDistinctTickets(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	const writers = 8
	for i := 0; i < writers; i++ {
		admitDwell(t, w, "arena-01", fmt.Sprintf("actor-%d", i))
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	expiries := make([]int64, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			receipt, err := w.Settle(fmt.Sprintf("arena-01/actor-%d#%d", n, n+1), 1, 7)
			errs[n] = err
			expiries[n] = receipt.ExpiresAt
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
	if expiry, ok := w.DwellExpiry("arena-01"); !ok || expiry != 27 {
		t.Fatalf("DwellExpiry after the race = %d/%v, want 27", expiry, ok)
	}
	view, ok := w.ZoneInfo("arena-01")
	if !ok || view.Residents != writers || view.Tickets != writers {
		t.Fatalf("ZoneInfo after the race = %+v/%v, want %d residents", view, ok, writers)
	}
	if stats := w.Stats(); stats.Settled != writers || stats.Tickets != writers {
		t.Fatalf("Stats() = %+v, want %d settled tickets", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsDwell(t *testing.T) {
	src := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, src, "arena-01", "pilot")
	settleDwell(t, src, "arena-01/pilot#1", 1, 5)
	admitDwell(t, src, "arena-01", "scout")
	admitDwell(t, src, "crypt-02", "solo")
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewTriggerZoneGate(impl.ZonePolicy{MaxZones: 1, MaxActors: 1, MaxResidents: 1, DwellTTL: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	view, ok := target.ZoneInfo("arena-01")
	if !ok || view.Residents != 2 || view.Tickets != 2 || view.ExpiresAt != 25 {
		t.Fatalf("ZoneInfo after restore = %+v/%v, want two residents and an expiry of 25", view, ok)
	}
	if occupancy, ok := target.Occupancy("arena-01"); !ok || occupancy != 2 {
		t.Fatalf("Occupancy after restore = %d/%v, want 2", occupancy, ok)
	}
	if expiry, ok := target.DwellExpiry("crypt-02"); !ok || expiry != 0 {
		t.Fatalf("DwellExpiry(crypt-02) after restore = %d/%v, want an unsettled window", expiry, ok)
	}
	if stats := target.Stats(); stats.Admitted != 3 || stats.Settled != 1 || stats.Tickets != 3 || stats.Zones != 2 {
		t.Fatalf("Stats after restore = %+v, want three admissions and one settlement", stats)
	}
	fresh := admitDwell(t, target, "arena-01", "pilot")
	if fresh.Seq != 3 || fresh.TicketID != "arena-01/pilot#3" || fresh.Generation != 1 {
		t.Fatalf("Admit after restore = %+v, want the third ticket of the zone", fresh)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewTriggerZoneGate(gatePolicy())
	admitDwell(t, w, "arena-01", "pilot")
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-zone-gate"),
		[]byte("{"),
		[]byte(`{"zones":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := w.ZoneInfo("arena-01")
		if !ok || view.Residents != 1 || view.Tickets != 1 {
			t.Fatalf("ZoneInfo after payload %d = %+v/%v, want the untouched zone", i, view, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Tickets != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleDwellMemory(t *testing.T) {
	policy := impl.ZonePolicy{
		MaxZones:      6000,
		MaxActors:     60000,
		MaxResidents:  16,
		DwellTTL:      100,
		CompareBudget: 16,
	}
	w := impl.NewTriggerZoneGate(policy)
	const zones = 6000
	const tickets = 50000

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	admitDurations := make([]time.Duration, 0, tickets)
	for i := 0; i < zones; i++ {
		zoneID := fmt.Sprintf("zone-%04d", i)
		residents := 8
		if i < 2000 {
			residents = 9
		}
		for n := 0; n < residents; n++ {
			actorID := fmt.Sprintf("actor-%05d-%02d", i, n)
			start := time.Now()
			ticket, err := w.Admit(zoneID, actorID)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s: Admit: %v", zoneID, err)
			}
			if ticket.ActorID != actorID {
				t.Fatalf("%s: actor = %q, want %q", zoneID, ticket.ActorID, actorID)
			}
			admitDurations = append(admitDurations, elapsed)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 32<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 32 MiB", tickets, used)
	}

	sort.Slice(admitDurations, func(i, j int) bool { return admitDurations[i] < admitDurations[j] })
	p99 := admitDurations[len(admitDurations)*99/100-1]
	if p99 > 250*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 250us", p99)
	}

	settled := 0
	for i := 0; i < zones; i++ {
		zoneID := fmt.Sprintf("zone-%04d", i)
		residents := 8
		if i < 2000 {
			residents = 9
		}
		for n := 0; n < residents; n++ {
			ticketID := fmt.Sprintf("%s/actor-%05d-%02d#%d", zoneID, i, n, n+1)
			receipt, err := w.Settle(ticketID, 1, 50)
			if err != nil {
				t.Fatalf("%s: Settle: %v", ticketID, err)
			}
			if receipt.ExpiresAt != 150 {
				t.Fatalf("%s: expiry = %d, want 150", ticketID, receipt.ExpiresAt)
			}
			used, limit := w.CompareBudget()
			if limit != int64(policy.CompareBudget) {
				t.Fatalf("%s: compare limit = %d, want %d", ticketID, limit, policy.CompareBudget)
			}
			if used <= 0 || used > limit {
				t.Fatalf("%s: entry check compared %d zones, want 1..%d", ticketID, used, limit)
			}
			settled++
		}
	}
	if settled != tickets {
		t.Fatalf("settled %d tickets, want %d", settled, tickets)
	}
	if stats := w.Stats(); stats.Admitted != tickets || stats.Settled != tickets || stats.Tickets != tickets || stats.Zones != zones {
		t.Fatalf("Stats() = %+v, want %d tickets on %d zones", stats, tickets, zones)
	}
	if occupancy, ok := w.Occupancy("zone-0000"); !ok || occupancy != 9 {
		t.Fatalf("Occupancy(zone-0000) = %d/%v, want 9", occupancy, ok)
	}
}
