package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-bandwidth-lease"
)

func sharePolicy() impl.SharePolicy {
	return impl.SharePolicy{
		MaxStreams:   8,
		MaxTickets:   16,
		MaxPerStream: 2,
		MaxShare:     100,
		MaxBudget:    1000,
		MaxDeadline:  600,
		FloorShare:   10,
		MaxCompare:   16,
	}
}

func lendStream(t *testing.T, b *impl.BandwidthLease, streamID string, share, deadline int) impl.LeaseView {
	t.Helper()
	lease, err := b.Admit(streamID, share, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", streamID, share, deadline, err)
	}
	return lease
}

func findStream(t *testing.T, views []impl.StreamView, streamID string) impl.StreamView {
	t.Helper()
	for _, view := range views {
		if view.StreamID == streamID {
			return view
		}
	}
	t.Fatalf("stream %q missing from %+v", streamID, views)
	return impl.StreamView{}
}

// Policy scenarios cover adopting new bounds and rejecting unusable ones.
func TestApplyPolicyAdoptsShareBounds(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	next := impl.SharePolicy{
		MaxStreams:   12,
		MaxTickets:   24,
		MaxPerStream: 3,
		MaxShare:     150,
		MaxBudget:    1500,
		MaxDeadline:  900,
		FloorShare:   12,
		MaxCompare:   32,
	}
	if err := b.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := b.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	if budget := b.Budget(); budget.Capacity != 1500 || budget.Remaining != 1500 {
		t.Fatalf("Budget = %+v, want the new capacity", budget)
	}
	if got := b.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	broken := []impl.SharePolicy{
		{MaxStreams: 0, MaxTickets: 16, MaxPerStream: 2, MaxShare: 100, MaxBudget: 1000, MaxDeadline: 600, FloorShare: 10, MaxCompare: 16},
		{MaxStreams: 8, MaxTickets: 0, MaxPerStream: 2, MaxShare: 100, MaxBudget: 1000, MaxDeadline: 600, FloorShare: 10, MaxCompare: 16},
		{MaxStreams: 8, MaxTickets: 16, MaxPerStream: 0, MaxShare: 100, MaxBudget: 1000, MaxDeadline: 600, FloorShare: 10, MaxCompare: 16},
		{MaxStreams: 8, MaxTickets: 16, MaxPerStream: 2, MaxShare: 0, MaxBudget: 1000, MaxDeadline: 600, FloorShare: 10, MaxCompare: 16},
		{MaxStreams: 8, MaxTickets: 16, MaxPerStream: 2, MaxShare: 100, MaxBudget: 0, MaxDeadline: 600, FloorShare: 10, MaxCompare: 16},
		{MaxStreams: 8, MaxTickets: 16, MaxPerStream: 2, MaxShare: 100, MaxBudget: 1000, MaxDeadline: 0, FloorShare: 10, MaxCompare: 16},
		{MaxStreams: 8, MaxTickets: 16, MaxPerStream: 2, MaxShare: 100, MaxBudget: 1000, MaxDeadline: 600, FloorShare: 10, MaxCompare: 0},
		{MaxStreams: 8, MaxTickets: 16, MaxPerStream: 2, MaxShare: 100, MaxBudget: 1000, MaxDeadline: 600, FloorShare: 200, MaxCompare: 16},
	}
	for i, policy := range broken {
		if err := b.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := b.Policy(); got != sharePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// Admission scenarios: a lease reserves its share, and over-capacity or
// out-of-range requests leave the lease untouched.
func TestAdmitReservesShareForStream(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	lease := lendStream(t, b, "cam-a", 40, 120)
	want := impl.LeaseView{
		TicketID:   "cam-a/bw#1",
		StreamID:   "cam-a",
		Share:      40,
		Deadline:   120,
		Generation: 1,
		State:      impl.LeaseIssued,
	}
	if lease != want {
		t.Fatalf("Admit = %+v, want %+v", lease, want)
	}
	stream, ok := b.StreamInfo("cam-a")
	if !ok || stream.StreamID != "cam-a" || stream.Generation != 1 || stream.Share != 40 || stream.Floor != 10 || stream.Tickets != 1 || stream.Deadline != 120 || stream.Frozen || stream.Degraded {
		t.Fatalf("StreamInfo = %+v/%v, want one live lease holding a share of 40", stream, ok)
	}
	budget := b.Budget()
	if budget.Capacity != 1000 || budget.Used != 40 || budget.Remaining != 960 || budget.Generation != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want forty units reserved", budget)
	}
	if stats := b.Stats(); stats.Streams != 1 || stats.Tickets != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
	used, limit := b.CompareBudget()
	if limit != 16 || used < 1 || used > limit {
		t.Fatalf("CompareBudget = %d/%d, want 1..16 under a ceiling of 16", used, limit)
	}
}

func TestAdmitRejectsOverShareAndBadRanges(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	lendStream(t, b, "cam-a", 20, 60)
	lendStream(t, b, "cam-a", 20, 60)
	if _, err := b.Admit("cam-a", 20, 60); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("third lease on one stream = %v, want ErrLeaseCap", err)
	}
	if _, err := b.Admit("", 10, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty stream identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := b.Admit("cam-b", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero share = %v, want ErrInvalidArgument", err)
	}
	if _, err := b.Admit("cam-b", 101, 60); !errors.Is(err, impl.ErrShareExceeded) {
		t.Fatalf("share over the policy ceiling = %v, want ErrShareExceeded", err)
	}
	if _, err := b.Admit("cam-b", 10, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := b.Admit("cam-b", 10, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, ok := b.StreamInfo("cam-b"); ok {
		t.Fatal("a rejected admission created a stream session")
	}
	budget := b.Budget()
	if budget.Used != 40 || budget.Remaining != 960 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want only the two admitted leases", budget)
	}
	if stats := b.Stats(); stats.Rejected != 6 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want six rejections and two admissions", stats)
	}
}

// Heartbeat scenarios: renewal only moves the deadline forward inside the
// policy window.
func TestRenewPushesHeartbeatDeadline(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	lease := lendStream(t, b, "cam-a", 40, 60)
	renewed, err := b.Renew(lease.TicketID, 300)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Deadline != 300 || renewed.TicketID != lease.TicketID || renewed.State != impl.LeaseIssued {
		t.Fatalf("Renew = %+v, want the deadline moved to 300", renewed)
	}
	if _, err := b.Renew(lease.TicketID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := b.Renew(lease.TicketID, 200); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("backward renewal = %v, want ErrDeadlineRange", err)
	}
	if _, err := b.Renew("ghost/bw#1", 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	stream, ok := b.StreamInfo("cam-a")
	if !ok || stream.Deadline != 300 {
		t.Fatalf("StreamInfo = %+v/%v, want the heartbeat kept at 300", stream, ok)
	}
	if _, err := b.Settle(lease.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := b.Renew(lease.TicketID, 400); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("renewal after settlement = %v, want ErrLeaseSettled", err)
	}
	if stats := b.Stats(); stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one accepted renewal", stats)
	}
}

func TestRenewRejectsBackwardAndClosedLeases(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	released := lendStream(t, b, "cam-a", 20, 60)
	if _, err := b.Release(released.TicketID); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, err := b.Renew(released.TicketID, 120); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("renewal of a released lease = %v, want ErrLeaseReleased", err)
	}
	frozen := lendStream(t, b, "cam-b", 20, 60)
	if _, err := b.FreezeState("cam-b"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := b.Renew(frozen.TicketID, 120); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("renewal on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	stale := lendStream(t, b, "cam-c", 20, 60)
	if _, err := b.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := b.Renew(stale.TicketID, 120); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("renewal of a stale lease = %v, want ErrStaleGeneration", err)
	}
	expired := lendStream(t, b, "cam-d", 20, 40)
	b.Expire(50)
	if _, err := b.Renew(expired.TicketID, 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an expired lease = %v, want ErrLeaseMissing", err)
	}
}

// Settlement scenarios: closing a lease returns its whole share.
func TestSettleReleasesShareToBudget(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	lease := lendStream(t, b, "cam-a", 40, 90)
	settled, err := b.Settle(lease.TicketID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.TicketID != lease.TicketID || settled.StreamID != "cam-a" || settled.Share != 40 || settled.Returned != 40 || settled.Remaining != 1000 || settled.Generation != 1 {
		t.Fatalf("Settle = %+v, want the whole share of 40 returned", settled)
	}
	if budget := b.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the whole share back", budget)
	}
	stream, ok := b.StreamInfo("cam-a")
	if !ok || stream.Share != 0 || stream.Tickets != 0 {
		t.Fatalf("StreamInfo = %+v/%v, want the stream idle after settlement", stream, ok)
	}
	if ticket, ok := b.TicketInfo(lease.TicketID); !ok || ticket.State != impl.LeaseSettled {
		t.Fatalf("TicketInfo = %+v/%v, want a settled lease", ticket, ok)
	}
	if _, err := b.Settle(lease.TicketID); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if stats := b.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settlement and a non-zero compare count", stats)
	}
}

func TestSettleRejectsUnknownFrozenAndStaleLeases(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	if _, err := b.Settle("ghost/bw#1"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	frozen := lendStream(t, b, "cam-a", 20, 60)
	if _, err := b.FreezeState("cam-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := b.Settle(frozen.TicketID); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("settlement on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	released := lendStream(t, b, "cam-b", 20, 60)
	if _, err := b.Release(released.TicketID); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, err := b.Settle(released.TicketID); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("settlement of a released lease = %v, want ErrLeaseReleased", err)
	}
	stale := lendStream(t, b, "cam-c", 20, 60)
	if _, err := b.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := b.Settle(stale.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a stale lease = %v, want ErrStaleGeneration", err)
	}
	expired := lendStream(t, b, "cam-d", 20, 40)
	b.Expire(50)
	if _, err := b.Settle(expired.TicketID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an expired lease = %v, want ErrLeaseMissing", err)
	}
	if stream, ok := b.StreamInfo("cam-d"); !ok || stream.Share != 10 {
		t.Fatalf("StreamInfo(cam-d) = %+v/%v, want the degraded floor share", stream, ok)
	}
}

func TestReleaseReturnsShareWithoutSettlement(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	lease := lendStream(t, b, "cam-a", 35, 60)
	released, err := b.Release(lease.TicketID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.State != impl.LeaseReleased || released.Share != 35 {
		t.Fatalf("Release = %+v, want the released lease", released)
	}
	if budget := b.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return every unit", budget)
	}
	if _, err := b.Release(lease.TicketID); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("repeated release = %v, want ErrLeaseReleased", err)
	}
	if _, err := b.Settle(lease.TicketID); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("settlement after release = %v, want ErrLeaseReleased", err)
	}
	if stats := b.Stats(); stats.Released != 1 || stats.Settled != 0 {
		t.Fatalf("Stats = %+v, want one release and no settlement", stats)
	}
}

// Expiry scenarios: an overdue lease drops the stream to the policy floor.
func TestExpireDegradesShareToFloor(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	short := lendStream(t, b, "cam-a", 60, 40)
	kept := lendStream(t, b, "cam-b", 30, 90)
	view := b.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Streams != 1 || view.Degraded != 1 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one lease degraded from 60 to the floor", view)
	}
	if _, ok := b.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired lease", short.TicketID)
	}
	if ticket, ok := b.TicketInfo(kept.TicketID); !ok || ticket.State != impl.LeaseIssued {
		t.Fatalf("TicketInfo(%q) = %+v/%v, want the live lease", kept.TicketID, ticket, ok)
	}
	degraded, ok := b.StreamInfo("cam-a")
	if !ok || degraded.Share != 10 || !degraded.Degraded || degraded.Tickets != 0 || degraded.Deadline != 0 {
		t.Fatalf("StreamInfo(cam-a) = %+v/%v, want it sitting at the floor", degraded, ok)
	}
	if live, ok := b.StreamInfo("cam-b"); !ok || live.Share != 30 || live.Degraded || live.Tickets != 1 {
		t.Fatalf("StreamInfo(cam-b) = %+v/%v, want its lease untouched", live, ok)
	}
	if budget := b.Budget(); budget.Used != 30 || budget.Remaining != 970 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want only the live lease reserved", budget)
	}
	again := b.Expire(60)
	if again.Tickets != 0 || again.Released != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to degrade", again)
	}
	if stats := b.Stats(); stats.Expired != 1 || stats.Degraded != 1 {
		t.Fatalf("Stats = %+v, want one expired and degraded lease", stats)
	}
}

// Freeze scenarios: a frozen stream keeps its share and accepts nothing.
func TestFreezeStateHoldsShareAndBlocksRenewal(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	lease := lendStream(t, b, "cam-a", 40, 60)
	frozen, err := b.FreezeState("cam-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.StreamID != "cam-a" || frozen.Share != 40 || frozen.Tickets != 1 || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen stream holding its share", frozen)
	}
	if _, err := b.Admit("cam-a", 10, 60); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("admission on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := b.Renew(lease.TicketID, 120); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("renewal on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := b.Settle(lease.TicketID); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("settlement on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := b.Release(lease.TicketID); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("release on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := b.FreezeState("cam-a"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	if _, err := b.FreezeState("ghost"); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("freeze on an unknown stream = %v, want ErrStreamMissing", err)
	}
	if view := b.Expire(600); view.Tickets != 0 {
		t.Fatalf("Expire over a frozen stream = %+v, want it skipped", view)
	}
	if budget := b.Budget(); budget.Used != 40 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the frozen share untouched", budget)
	}
	if stats := b.Stats(); stats.Frozen != 1 {
		t.Fatalf("Stats = %+v, want one freeze", stats)
	}
}

func TestThawStateResumesAtHeldShare(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	lease := lendStream(t, b, "cam-a", 40, 60)
	if _, err := b.FreezeState("cam-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	thawed, err := b.ThawState("cam-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Share != 40 || thawed.Tickets != 1 {
		t.Fatalf("ThawState = %+v, want the share held through the freeze", thawed)
	}
	settled, err := b.Settle(lease.TicketID)
	if err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if settled.Share != 40 {
		t.Fatalf("Settle after thaw = %+v, want the held share returned", settled)
	}
	fresh := lendStream(t, b, "cam-a", 20, 60)
	if fresh.Generation != 1 || fresh.State != impl.LeaseIssued {
		t.Fatalf("Admit after thaw = %+v, want a fresh generation-one lease", fresh)
	}
	if _, err := b.ThawState("cam-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := b.Stats(); stats.Thawed != 1 || stats.Frozen != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

// Generation scenarios: rotation flushes the old leases and clears the budget.
func TestRotateFlushesPreviousGenerationLeases(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	stale := lendStream(t, b, "cam-a", 40, 60)
	lendStream(t, b, "cam-b", 30, 60)
	view, err := b.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Tickets != 2 || view.Streams != 2 || view.Released != 70 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed leases", view)
	}
	if got := b.Generation(); got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
	if _, err := b.Settle(stale.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	budget := b.Budget()
	if budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	stream, ok := b.StreamInfo("cam-a")
	if !ok || stream.Generation != 2 || stream.Share != 0 || stream.Tickets != 0 {
		t.Fatalf("StreamInfo = %+v/%v, want the stream idle in generation two", stream, ok)
	}
	fresh := lendStream(t, b, "cam-a", 15, 60)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if _, err := b.Rotate(1); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("backward rotation = %v, want ErrGenerationOrder", err)
	}
	if _, err := b.Rotate(2); !errors.Is(err, impl.ErrGenerationOrder) {
		t.Fatalf("rotation to the current generation = %v, want ErrGenerationOrder", err)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the previous lease untouched.
func TestSnapshotRestoreKeepsBandwidthState(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	settled := lendStream(t, b, "cam-a", 40, 60)
	held := lendStream(t, b, "cam-b", 60, 90)
	if _, err := b.Settle(settled.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := b.FreezeState("cam-b"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewBandwidthLease(impl.SharePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != sharePolicy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, sharePolicy())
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
	stream, ok := target.StreamInfo("cam-b")
	if !ok || !stream.Frozen || stream.Share != 60 || stream.Tickets != 1 {
		t.Fatalf("StreamInfo(cam-b) = %+v/%v, want the frozen stream restored", stream, ok)
	}
	if _, err := target.Settle(held.TicketID); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("settlement on the restored frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := target.ThawState("cam-b"); err != nil {
		t.Fatalf("ThawState after restore: %v", err)
	}
	if _, err := target.Settle(held.TicketID); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	source := impl.NewBandwidthLease(sharePolicy())
	sourceLease := lendStream(t, source, "cam-a", 30, 60)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewBandwidthLease(sharePolicy())
	lendStream(t, target, "cam-b", 10, 60)
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore of a valid payload: %v", err)
	}
	if ticket, ok := target.TicketInfo(sourceLease.TicketID); !ok || ticket.State != impl.LeaseIssued {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the source lease", ticket, ok)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-bandwidth-lease"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 30 || budget.Tickets != 1 {
			t.Fatalf("Budget after payload %d = %+v, want the previous lease", i, budget)
		}
		if ticket, ok := target.TicketInfo(sourceLease.TicketID); !ok || ticket.State != impl.LeaseIssued {
			t.Fatalf("TicketInfo after payload %d = %+v/%v, want the restored lease kept", i, ticket, ok)
		}
	}
}

// Concurrency scenarios use different stream keys; the same key is only
// exercised sequentially by the admission tests.
func TestConcurrentDistinctStreamsAdmitIndependently(t *testing.T) {
	b := impl.NewBandwidthLease(sharePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = b.Admit(fmt.Sprintf("cam-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("stream %d: Admit: %v", i, err)
		}
	}
	if streams := b.ListStreams(); len(streams) != writers {
		t.Fatalf("ListStreams = %+v, want %d stream sessions", streams, writers)
	}
	if left := findStream(t, b.ListStreams(), "cam-00"); left.Share != 10 || left.Tickets != 1 {
		t.Fatalf("cam-00 = %+v, want its own share", left)
	}
	budget := b.Budget()
	if budget.Used != writers*10 || budget.Tickets != writers {
		t.Fatalf("Budget = %+v, want %d units reserved", budget, writers*10)
	}
	if stats := b.Stats(); stats.Admitted != writers || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want %d admissions without rejections", stats, writers)
	}
}

// Wide scale: heartbeats stay inside the p99, memory and comparison budgets at
// both target sizes.
func TestWideBandwidthLeaseMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 16
	for _, total := range []int{50000, 100000} {
		policy := impl.SharePolicy{
			MaxStreams:   total,
			MaxTickets:   total,
			MaxPerStream: 1,
			MaxShare:     100,
			MaxBudget:    total * 4,
			MaxDeadline:  1 << 30,
			FloorShare:   1,
			MaxCompare:   maxCompare,
		}
		b := impl.NewBandwidthLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			streamID := fmt.Sprintf("cam-%07d", i)
			if _, err := b.Admit(streamID, 2, 1000); err != nil {
				t.Fatalf("%d streams: Admit(%q): %v", total, streamID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d streams use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("cam-%07d/bw#1", i%total)
			start := time.Now()
			view, err := b.Renew(ticketID, 2000)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d streams: Renew(%q): %v", total, ticketID, err)
			}
			if view.Deadline != 2000 {
				t.Fatalf("%d streams: deadline = %d, want 2000", total, view.Deadline)
			}
			used, limit := b.CompareBudget()
			if limit != maxCompare || used <= 0 || used > maxCompare {
				t.Fatalf("%d streams: CompareBudget = %d/%d, want 1..%d", total, used, limit, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 320*time.Microsecond {
			t.Fatalf("%d streams: p99 renewal = %v, want at most 320us", total, p99)
		}
		if stats := b.Stats(); stats.Admitted != int64(total) || stats.Renewed != probes {
			t.Fatalf("%d streams: Stats = %+v, want every admission and probe counted", total, stats)
		}
	}
}
