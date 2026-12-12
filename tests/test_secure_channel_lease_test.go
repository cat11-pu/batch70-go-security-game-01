package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-secure-channel-lease"
)

func channelPolicy() impl.ChannelPolicy {
	return impl.ChannelPolicy{
		MaxChannels:   8,
		MaxLeases:     16,
		MaxPerChannel: 4,
		SessionBudget: 1000,
		MaxHeartbeats: 200,
		MaxTTL:        600,
		MaxBatch:      4,
		MaxCompares:   10,
	}
}

func openChannel(t *testing.T, c *impl.SecureChannelLease, channelID, peer string, heartbeats, ttl int) impl.ChannelLeaseView {
	t.Helper()
	lease, err := c.Admit(channelID, peer, heartbeats, ttl)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", channelID, peer, heartbeats, ttl, err)
	}
	return lease
}

// Establishment scenarios: a channel lease carries heartbeats and a key ticket,
// a repeated channel-peer pair is refused, and a batch respects the ceiling.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	next := impl.ChannelPolicy{
		MaxChannels:   12,
		MaxLeases:     24,
		MaxPerChannel: 6,
		SessionBudget: 1500,
		MaxHeartbeats: 300,
		MaxTTL:        900,
		MaxBatch:      6,
		MaxCompares:   18,
	}
	if err := c.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := c.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.ChannelPolicy{
		{MaxChannels: 0, MaxLeases: 24, MaxPerChannel: 6, SessionBudget: 1500, MaxHeartbeats: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 18},
		{MaxChannels: 12, MaxLeases: 0, MaxPerChannel: 6, SessionBudget: 1500, MaxHeartbeats: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 18},
		{MaxChannels: 12, MaxLeases: 24, MaxPerChannel: 0, SessionBudget: 1500, MaxHeartbeats: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 18},
		{MaxChannels: 12, MaxLeases: 24, MaxPerChannel: 6, SessionBudget: 0, MaxHeartbeats: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 18},
		{MaxChannels: 12, MaxLeases: 24, MaxPerChannel: 6, SessionBudget: 1500, MaxHeartbeats: 300, MaxTTL: 0, MaxBatch: 6, MaxCompares: 18},
		{MaxChannels: 12, MaxLeases: 24, MaxPerChannel: 6, SessionBudget: 1500, MaxHeartbeats: 300, MaxTTL: 900, MaxBatch: 0, MaxCompares: 18},
		{MaxChannels: 12, MaxLeases: 24, MaxPerChannel: 6, SessionBudget: 1500, MaxHeartbeats: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := c.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := c.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitEstablishesChannelLease(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	lease := openChannel(t, c, "tls-edge", "10.0.0.7:443", 100, 120)
	if lease.LeaseID != "tls-edge#10.0.0.7:443" || lease.ChannelID != "tls-edge" || lease.Peer != "10.0.0.7:443" {
		t.Fatalf("Admit = %+v, want the lease for tls-edge and its peer", lease)
	}
	if lease.KeyID != "tls-edge#10.0.0.7:443#key" || lease.Heartbeats != 100 || lease.Consumed != 0 || lease.Deadline != 120 || lease.Generation != 1 || lease.Exhausted {
		t.Fatalf("Admit = %+v, want a fresh generation-one lease with a key", lease)
	}
	channel, ok := c.ChannelInfo("tls-edge")
	if !ok || channel.Leases != 1 || channel.Heartbeats != 0 || channel.Generation != 1 {
		t.Fatalf("ChannelInfo = %+v/%v, want one live lease", channel, ok)
	}
	key, ok := c.KeyInfo(lease.KeyID)
	if !ok || key.ChannelID != "tls-edge" || key.LeaseID != lease.LeaseID || key.Generation != 1 {
		t.Fatalf("KeyInfo = %+v/%v, want the key of the lease", key, ok)
	}
	if budget := c.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Channels != 1 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the untouched session budget", budget)
	}
	if stats := c.Stats(); stats.Admitted != 1 || stats.Channels != 1 || stats.Leases != 1 || stats.Keys != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease and one key", stats)
	}
}

func TestAdmitRejectsDuplicateChannelLease(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	openChannel(t, c, "tls-edge", "10.0.0.7:443", 100, 120)
	cases := []struct {
		channelID  string
		peer       string
		heartbeats int
		ttl        int
		want       error
	}{
		{"tls-edge", "10.0.0.7:443", 50, 120, impl.ErrLeaseExists},
		{"", "10.0.0.8:443", 50, 120, impl.ErrInvalidArgument},
		{"tls-edge", "", 50, 120, impl.ErrInvalidArgument},
		{"tls-edge", "10.0.0.8:443", 0, 120, impl.ErrInvalidArgument},
		{"tls-edge", "10.0.0.8:443", 50, 0, impl.ErrInvalidArgument},
		{"tls-edge", "10.0.0.8:443", 50, 601, impl.ErrDeadlineRange},
	}
	for i, item := range cases {
		if _, err := c.Admit(item.channelID, item.peer, item.heartbeats, item.ttl); !errors.Is(err, item.want) {
			t.Fatalf("case %d: Admit = %v, want %v", i, err, item.want)
		}
	}
	if channel, ok := c.ChannelInfo("tls-edge"); !ok || channel.Leases != 1 {
		t.Fatalf("ChannelInfo = %+v/%v, want the single accepted lease", channel, ok)
	}
	if stats := c.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerChannelCeiling(t *testing.T) {
	policy := channelPolicy()
	policy.MaxChannels = 4
	policy.MaxLeases = 8
	policy.MaxPerChannel = 3
	c := impl.NewSecureChannelLease(policy)
	batch, err := c.AdmitBatch("tls-batch", []string{"a:1", "b:1", "c:1"}, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(batch))
	}
	for i, lease := range batch {
		if lease.ChannelID != "tls-batch" || lease.Peer == "" || lease.Heartbeats != 50 || lease.Exhausted {
			t.Fatalf("AdmitBatch lease %d = %+v, want a live batch lease", i, lease)
		}
	}
	if _, err := c.AdmitBatch("tls-batch", []string{"d:1"}, 50, 120); !errors.Is(err, impl.ErrChannelCap) {
		t.Fatalf("batch over the per-channel ceiling = %v, want ErrChannelCap", err)
	}
	if _, err := c.AdmitBatch("tls-batch", nil, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.AdmitBatch("tls-batch", []string{"a:1", "a:1"}, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated peer = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.AdmitBatch("tls-batch", []string{"a:1", "b:1", "c:1", "d:1"}, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch wider than the policy = %v, want ErrInvalidArgument", err)
	}
	if channel, ok := c.ChannelInfo("tls-batch"); !ok || channel.Leases != 3 {
		t.Fatalf("ChannelInfo = %+v/%v, want three live leases", channel, ok)
	}
}

// Heartbeat scenarios: a heartbeat consumes allowance and extends the
// deadline, a replay or overdraft leaves the budget alone, and a channel
// settles as a unit.
func TestSettleAdvancesHeartbeatAndChargesBudget(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	lease := openChannel(t, c, "tls-impact", "peer-a", 100, 90)
	first, err := c.Settle(lease.LeaseID, 40, 180)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Lease.Deadline != 180 || first.Lease.Exhausted {
		t.Fatalf("Settle = %+v, want forty consumed and the deadline moved", first)
	}
	if first.Compared < 0 || first.Compared > 10 {
		t.Fatalf("Settle compared %d records, want 0..10", first.Compared)
	}
	if budget := c.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := c.Settle(lease.LeaseID, 60, 240)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Exhausted || second.Lease.Deadline != 240 {
		t.Fatalf("second Settle = %+v, want the lease exhausted", second)
	}
	if budget := c.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := c.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled lease and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	lease := openChannel(t, c, "tls-recoil", "peer-a", 50, 60)
	if _, err := c.Settle(lease.LeaseID, 70, 120); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("heartbeat over the lease allowance = %v, want ErrOverdraft", err)
	}
	if _, err := c.Settle("ghost#peer", 10, 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("heartbeat on an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := c.Settle(lease.LeaseID, 0, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero heartbeat = %v, want ErrInvalidArgument", err)
	}
	if _, err := c.Settle(lease.LeaseID, 10, 60); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline that does not advance = %v, want ErrDeadlineRange", err)
	}
	if _, err := c.Settle(lease.LeaseID, 50, 120); err != nil {
		t.Fatalf("full heartbeat: %v", err)
	}
	if _, err := c.Settle(lease.LeaseID, 10, 180); !errors.Is(err, impl.ErrLeaseExhausted) {
		t.Fatalf("heartbeat after exhaustion = %v, want ErrLeaseExhausted", err)
	}
	if budget := c.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

func TestSettleChannelSettlesLiveLeases(t *testing.T) {
	policy := channelPolicy()
	policy.MaxPerChannel = 3
	c := impl.NewSecureChannelLease(policy)
	if _, err := c.AdmitBatch("tls-multi", []string{"a:1", "b:1", "c:1"}, 30, 90); err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	views, err := c.SettleChannel("tls-multi", 10, 150)
	if err != nil {
		t.Fatalf("SettleChannel: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleChannel returned %d settlements, want 3", len(views))
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 20 || view.Lease.Deadline != 150 {
			t.Fatalf("settlement %d = %+v, want ten consumed and the deadline moved", i, view)
		}
	}
	if budget := c.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty used across the channel", budget)
	}
	if _, err := c.SettleChannel("tls-missing", 10, 150); !errors.Is(err, impl.ErrChannelMissing) {
		t.Fatalf("settlement of an unknown channel = %v, want ErrChannelMissing", err)
	}
	if _, err := c.SettleChannel("tls-multi", 0, 150); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero channel settlement = %v, want ErrInvalidArgument", err)
	}
}

// Teardown and rotation scenarios: a deadline tears down the lease and voids
// its key, a new generation drops the old one, and freezing holds the table.
func TestExpireTearsDownChannelsAndVoidsKeys(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	short := openChannel(t, c, "tls-a", "peer-a", 30, 40)
	long := openChannel(t, c, "tls-b", "peer-b", 70, 90)
	if _, err := c.Settle(long.LeaseID, 20, 120); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := c.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Leases != 1 || view.Channels != 1 || view.Released != 30 || view.Keys != 1 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one lease and one key torn down", view)
	}
	if _, ok := c.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := c.KeyInfo(short.KeyID); ok {
		t.Fatalf("KeyInfo(%q) still reports the voided key", short.KeyID)
	}
	if _, ok := c.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its deadline", long.LeaseID)
	}
	if budget := c.Budget(); budget.Used != 20 || budget.Remaining != 980 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want twenty used and the released allowance back", budget)
	}
	channels := c.ListChannels()
	if len(channels) != 1 || channels[0].ChannelID != "tls-b" {
		t.Fatalf("ListChannels = %+v, want the channel with a live lease", channels)
	}
	if stats := c.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsPreviousSessionKeys(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	lease := openChannel(t, c, "tls-c", "peer-a", 80, 120)
	view, err := c.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Keys != 1 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and one released lease", view)
	}
	if c.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", c.Generation())
	}
	if _, err := c.Settle(lease.LeaseID, 10, 180); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("heartbeat on an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if _, ok := c.KeyInfo(lease.KeyID); ok {
		t.Fatalf("KeyInfo(%q) still reports a key of the old generation", lease.KeyID)
	}
	if budget := c.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := openChannel(t, c, "tls-c", "peer-a", 50, 90)
	if fresh.Generation != 2 || fresh.LeaseID != "tls-c#peer-a" {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsNewChannels(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	frozen, err := c.FreezeState("channel-incident")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "channel-incident" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen table at generation one", frozen)
	}
	if _, err := c.Admit("tls-d", "peer-a", 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("establishment on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := c.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := c.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running table", thawed)
	}
	lease := openChannel(t, c, "tls-d", "peer-a", 40, 60)
	if lease.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", lease)
	}
	if _, err := c.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := c.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the previous table untouched.
func TestSnapshotRestoreKeepsChannelState(t *testing.T) {
	policy := channelPolicy()
	policy.MaxPerChannel = 2
	c := impl.NewSecureChannelLease(policy)
	first := openChannel(t, c, "tls-x", "peer-a", 100, 90)
	second := openChannel(t, c, "tls-y", "peer-b", 60, 120)
	if _, err := c.Settle(first.LeaseID, 40, 180); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewSecureChannelLease(impl.ChannelPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if lease, ok := target.LeaseInfo(first.LeaseID); !ok || lease.Consumed != 40 || lease.Deadline != 180 || lease.Exhausted {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty consumed and still live", lease, ok)
	}
	if _, ok := target.KeyInfo(first.KeyID); !ok {
		t.Fatalf("KeyInfo(%q) lost the key after restore", first.KeyID)
	}
	if _, err := target.Settle(second.LeaseID, 60, 240); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	lease := openChannel(t, c, "tls-x", "peer-a", 100, 90)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewSecureChannelLease(channelPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-secure-channel"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.LeaseInfo(lease.LeaseID); !ok || restored.Exhausted {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different channels; the repeated heartbeat on one
// lease is the only same-key case.
func TestConcurrentDistinctChannelsAdmitIndependently(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = c.Admit(fmt.Sprintf("tls-%02d", n), "peer-a", 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if channels := c.ListChannels(); len(channels) != writers {
		t.Fatalf("ListChannels = %+v, want %d channels", channels, writers)
	}
	if budget := c.Budget(); budget.Leases != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no settlement", budget, writers)
	}
}

func TestConcurrentSameLeaseHeartbeatAdvancesOnce(t *testing.T) {
	c := impl.NewSecureChannelLease(channelPolicy())
	lease := openChannel(t, c, "tls-dup", "peer-a", 50, 90)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = c.Settle(lease.LeaseID, 10, 180)
		}(i)
	}
	wg.Wait()
	advanced, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			advanced++
		case errors.Is(err, impl.ErrDeadlineRange):
			refused++
		default:
			t.Fatalf("concurrent heartbeat = %v, want nil or ErrDeadlineRange", err)
		}
	}
	if advanced != 1 || refused != 1 {
		t.Fatalf("concurrent heartbeats = %d advanced / %d refused, want 1/1", advanced, refused)
	}
	restored, ok := c.LeaseInfo(lease.LeaseID)
	if !ok || restored.Consumed != 10 || restored.Deadline != 180 {
		t.Fatalf("LeaseInfo = %+v/%v, want one heartbeat charged", restored, ok)
	}
	if budget := c.Budget(); budget.Used != 10 {
		t.Fatalf("Budget = %+v, want ten used", budget)
	}
}

func TestChannelAndKeyQueriesReportLiveState(t *testing.T) {
	policy := channelPolicy()
	policy.MaxPerChannel = 2
	c := impl.NewSecureChannelLease(policy)
	if _, err := c.AdmitBatch("tls-query", []string{"peer-a", "peer-b"}, 30, 90); err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if _, err := c.Settle("tls-query#peer-a", 10, 150); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	channel, ok := c.ChannelInfo("tls-query")
	if !ok || channel.Leases != 2 || channel.Heartbeats != 10 || channel.Generation != 1 {
		t.Fatalf("ChannelInfo = %+v/%v, want two leases and ten heartbeats", channel, ok)
	}
	if leases := c.ListLeases("tls-query"); len(leases) != 2 {
		t.Fatalf("ListLeases = %+v, want two leases", leases)
	}
	if keys := c.ListKeys("tls-query#peer-a"); len(keys) != 1 || keys[0].LeaseID != "tls-query#peer-a" {
		t.Fatalf("ListKeys = %+v, want the key of peer-a", keys)
	}
	if count, err := c.LeaseCount("tls-query"); err != nil || count != 2 {
		t.Fatalf("LeaseCount = %d/%v, want 2", count, err)
	}
	if heartbeats, err := c.HeartbeatCount("tls-query#peer-a"); err != nil || heartbeats != 10 {
		t.Fatalf("HeartbeatCount = %d/%v, want 10", heartbeats, err)
	}
	if _, err := c.HeartbeatCount("tls-query#peer-z"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("HeartbeatCount of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	usage, err := c.Usage("tls-query")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Leases != 2 || usage.Consumed != 10 || usage.Remaining != 90 || usage.Generation != 1 {
		t.Fatalf("Usage = %+v, want two leases and ninety allowance left", usage)
	}
	if c.Pending() != 2 {
		t.Fatalf("Pending() = %d, want 2", c.Pending())
	}
	window := c.WindowInfo()
	if window.Generation != 1 || window.Channels != 1 || window.Leases != 2 || window.Admitted != 2 || window.Settled != 1 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one channel with one settled lease", window)
	}
}

// Wide scale: establishment and heartbeats must stay inside the p99, memory
// and comparison budgets at both target sizes.
func TestWideSecureChannelMeetsCompareBudget(t *testing.T) {
	const maxCompare = 10
	for _, total := range []int{30000, 60000} {
		policy := impl.ChannelPolicy{
			MaxChannels:   total,
			MaxLeases:     total * 2,
			MaxPerChannel: 2,
			SessionBudget: total * 8,
			MaxHeartbeats: 1 << 30,
			MaxTTL:        1 << 30,
			MaxBatch:      2,
			MaxCompares:   maxCompare,
		}
		c := impl.NewSecureChannelLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			channelID := fmt.Sprintf("chan-%07d", i)
			if _, err := c.AdmitBatch(channelID, []string{"peer-0", "peer-1"}, 2, 1000); err != nil {
				t.Fatalf("%d leases: AdmitBatch(%q): %v", total, channelID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			leaseID := fmt.Sprintf("chan-%07d#peer-0", i%total)
			start := time.Now()
			view, err := c.Settle(leaseID, 1, 2000)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, leaseID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 380*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 380us", total, p99)
		}
		if stats := c.Stats(); stats.Leases != total*2 || stats.Admitted != int64(total*2) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
