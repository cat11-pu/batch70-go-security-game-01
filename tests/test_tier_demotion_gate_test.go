package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-tier-demotion-gate"
)

func demotionPolicy() impl.DemotionPolicy {
	return impl.DemotionPolicy{
		MaxKeys:     8,
		MaxTickets:  16,
		MaxPerKey:   1,
		HotCapacity: 1000,
		ColdWindow:  50,
		TicketLife:  100,
		MaxCompares: 32,
	}
}

func touchKey(t *testing.T, gate *impl.TierDemotionGate, key string, at int64) impl.KeyView {
	t.Helper()
	view, err := gate.Touch(key, at)
	if err != nil {
		t.Fatalf("Touch(%s,%d): %v", key, at, err)
	}
	return view
}

func admitDemotion(t *testing.T, gate *impl.TierDemotionGate, key, ticketID string, bytes, at int64) impl.DemotionTicketView {
	t.Helper()
	view, err := gate.Admit(impl.DemotionRequest{Key: key, TicketID: ticketID, Bytes: bytes}, at)
	if err != nil {
		t.Fatalf("Admit(%s/%s,%d): %v", key, ticketID, bytes, err)
	}
	return view
}

// 场景：策略
func TestApplyPolicyReplacesDemotionBounds(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	next := impl.DemotionPolicy{
		MaxKeys:     12,
		MaxTickets:  24,
		MaxPerKey:   2,
		HotCapacity: 1600,
		ColdWindow:  80,
		TicketLife:  160,
		MaxCompares: 48,
	}
	if err := gate.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := gate.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	cases := []impl.DemotionPolicy{
		{MaxKeys: 0, MaxTickets: 16, MaxPerKey: 1, HotCapacity: 1000, ColdWindow: 50, TicketLife: 100, MaxCompares: 32},
		{MaxKeys: 8, MaxTickets: 0, MaxPerKey: 1, HotCapacity: 1000, ColdWindow: 50, TicketLife: 100, MaxCompares: 32},
		{MaxKeys: 8, MaxTickets: 16, MaxPerKey: 0, HotCapacity: 1000, ColdWindow: 50, TicketLife: 100, MaxCompares: 32},
		{MaxKeys: 8, MaxTickets: 16, MaxPerKey: 1, HotCapacity: 0, ColdWindow: 50, TicketLife: 100, MaxCompares: 32},
		{MaxKeys: 8, MaxTickets: 16, MaxPerKey: 1, HotCapacity: 1000, ColdWindow: 0, TicketLife: 100, MaxCompares: 32},
		{MaxKeys: 8, MaxTickets: 16, MaxPerKey: 1, HotCapacity: 1000, ColdWindow: 50, TicketLife: 0, MaxCompares: 32},
		{MaxKeys: 8, MaxTickets: 16, MaxPerKey: 1, HotCapacity: 1000, ColdWindow: 50, TicketLife: 100, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := gate.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := gate.Policy(); got != demotionPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// 场景：访问间隔
func TestTouchRecordsAccessInterval(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	view := touchKey(t, gate, "key-a", 1000)
	if view.Key != "key-a" || view.State != impl.KeyHot || view.Generation != 1 {
		t.Fatalf("Touch = %+v, want a hot key at generation one", view)
	}
	if view.LastAccess != 1000 || view.HotBytes != 0 || view.ColdBytes != 0 || view.Pending != 0 {
		t.Fatalf("Touch = %+v, want an empty key last seen at 1000", view)
	}
	touchKey(t, gate, "key-a", 1020)
	stored, ok := gate.KeyInfo("key-a")
	if !ok || stored.LastAccess != 1020 || stored.Tickets != 0 {
		t.Fatalf("KeyInfo = %+v/%v, want the refreshed access time", stored, ok)
	}
	if _, err := gate.Touch("", 1030); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty key identifier = %v, want ErrInvalidArgument", err)
	}
	if keys := gate.ListKeys(); len(keys) != 1 || keys[0].Key != "key-a" {
		t.Fatalf("ListKeys = %+v, want key-a only", keys)
	}
	if stats := gate.Stats(); stats.Touched != 2 || stats.Rejections != 1 {
		t.Fatalf("Stats = %+v, want two touches and one rejection", stats)
	}
}

// 场景：准入
func TestAdmitOnlyAfterColdWindowAndRejectsBadRanges(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-b", 1000)
	if _, err := gate.Admit(impl.DemotionRequest{Key: "key-b", TicketID: "ticket-b0", Bytes: 40}, 1049); !errors.Is(err, impl.ErrColdWindow) {
		t.Fatalf("demotion inside the cold window = %v, want ErrColdWindow", err)
	}
	ticket := admitDemotion(t, gate, "key-b", "ticket-b1", 40, 1050)
	if ticket.Key != "key-b" || ticket.State != impl.TicketPending || ticket.Generation != 1 {
		t.Fatalf("Admit = %+v, want a pending ticket on key-b", ticket)
	}
	if ticket.Bytes != 40 || ticket.AdmittedAt != 1050 || ticket.ExpiresAt != 1150 || ticket.SettledAt != 0 {
		t.Fatalf("Admit = %+v, want a 40 byte ticket expiring at 1150", ticket)
	}
	key, ok := gate.KeyInfo("key-b")
	if !ok || key.State != impl.KeyDemoting || key.HotBytes != 40 || key.Pending != 1 || key.Tickets != 1 {
		t.Fatalf("KeyInfo = %+v/%v, want the demoting key with one reservation", key, ok)
	}
	budget := gate.Budget()
	if budget.Capacity != 1000 || budget.HotBytes != 40 || budget.ColdBytes != 0 || budget.Reserved != 40 || budget.Remaining != 960 || budget.Keys != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want forty reserved in the hot tier", budget)
	}
	if gate.HotBytes() != 40 || gate.ColdBytes() != 0 || gate.PendingTickets() != 1 {
		t.Fatalf("byte counters = %d/%d/%d, want 40/0/1", gate.HotBytes(), gate.ColdBytes(), gate.PendingTickets())
	}
	if _, err := gate.Admit(impl.DemotionRequest{Key: "key-b", TicketID: "ticket-b2", Bytes: 10}, 1200); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("second ticket on the same key = %v, want ErrTicketExists", err)
	}
	if _, err := gate.Admit(impl.DemotionRequest{Key: "key-zz", TicketID: "ticket-z", Bytes: 10}, 1200); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("demotion of an untracked key = %v, want ErrKeyMissing", err)
	}
	touchKey(t, gate, "key-c", 1000)
	if _, err := gate.Admit(impl.DemotionRequest{Key: "key-c", TicketID: "ticket-c1", Bytes: 0}, 1100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero demotion bytes = %v, want ErrInvalidArgument", err)
	}
	if _, err := gate.Admit(impl.DemotionRequest{Key: "key-b", TicketID: "", Bytes: 10}, 1100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty ticket identifier = %v, want ErrInvalidArgument", err)
	}
	narrow := demotionPolicy()
	narrow.HotCapacity = 50
	capacityGate := impl.NewTierDemotionGate(narrow)
	touchKey(t, capacityGate, "key-d", 1000)
	if _, err := capacityGate.Admit(impl.DemotionRequest{Key: "key-d", TicketID: "ticket-d1", Bytes: 60}, 1100); !errors.Is(err, impl.ErrHotCapacity) {
		t.Fatalf("demotion over the hot capacity = %v, want ErrHotCapacity", err)
	}
	if budget := capacityGate.Budget(); budget.Reserved != 0 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the rejected admission to leave the hot tier alone", budget)
	}
	if stats := gate.Stats(); stats.Admitted != 1 || stats.Rejections != 5 {
		t.Fatalf("Stats = %+v, want one admission and five rejections", stats)
	}
}

func TestAdmitBatchIsAllOrNothing(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-e", 1000)
	touchKey(t, gate, "key-f", 1000)
	touchKey(t, gate, "key-g", 1000)
	group, err := gate.AdmitBatch([]impl.DemotionRequest{
		{Key: "key-e", TicketID: "ticket-e1", Bytes: 20},
		{Key: "key-f", TicketID: "ticket-f1", Bytes: 30},
	}, 1100)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 2 {
		t.Fatalf("AdmitBatch returned %d tickets, want 2", len(group))
	}
	if ticket := group[0]; ticket.Key != "key-e" || ticket.Bytes != 20 || ticket.State != impl.TicketPending {
		t.Fatalf("first batch ticket = %+v, want the key-e reservation", ticket)
	}
	if budget := gate.Budget(); budget.Reserved != 50 || budget.HotBytes != 50 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want fifty reserved across two tickets", budget)
	}
	if _, err := gate.AdmitBatch([]impl.DemotionRequest{
		{Key: "key-g", TicketID: "ticket-g1", Bytes: 10},
		{Key: "key-e", TicketID: "ticket-e2", Bytes: 10},
	}, 1200); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("batch with a busy key = %v, want ErrTicketExists", err)
	}
	if key, ok := gate.KeyInfo("key-g"); !ok || key.HotBytes != 0 || key.Pending != 0 {
		t.Fatalf("KeyInfo(key-g) = %+v/%v, want the key untouched by the rejected batch", key, ok)
	}
	if _, err := gate.AdmitBatch(nil, 1200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	touchKey(t, gate, "key-h", 1000)
	if _, err := gate.AdmitBatch([]impl.DemotionRequest{
		{Key: "key-h", TicketID: "ticket-h1", Bytes: 10},
		{Key: "key-h", TicketID: "ticket-h2", Bytes: 10},
	}, 1100); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("batch with the same key twice = %v, want ErrTicketExists", err)
	}
	if budget := gate.Budget(); budget.Reserved != 50 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want the rejected batches to leave the reservation alone", budget)
	}
}

// 场景：结算
func TestSettleMovesBytesToColdTier(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-i", 900)
	admitDemotion(t, gate, "key-i", "ticket-i1", 40, 1000)
	view, err := gate.Settle("ticket-i1", 1010)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.Key != "key-i" || view.State != impl.TicketSettled || view.ColdBytes != 40 || view.HotBytes != 0 || view.Remaining != 1000 || view.Generation != 1 || view.At != 1010 {
		t.Fatalf("Settle = %+v, want forty bytes moved to the cold tier", view)
	}
	if view.Compared <= 0 || view.Compared > 32 {
		t.Fatalf("Settle compared %d records, want 1..32", view.Compared)
	}
	key, ok := gate.KeyInfo("key-i")
	if !ok || key.State != impl.KeyCold || key.HotBytes != 0 || key.ColdBytes != 40 || key.Pending != 0 || key.Demotions != 1 {
		t.Fatalf("KeyInfo = %+v/%v, want the cold key with forty bytes", key, ok)
	}
	budget := gate.Budget()
	if budget.HotBytes != 0 || budget.ColdBytes != 40 || budget.Reserved != 0 || budget.Remaining != 1000 || budget.Keys != 1 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want forty cold bytes and nothing reserved", budget)
	}
	if ticket, ok := gate.TicketInfo("ticket-i1"); !ok || ticket.State != impl.TicketSettled || ticket.SettledAt != 1010 {
		t.Fatalf("TicketInfo = %+v/%v, want the settled ticket", ticket, ok)
	}
	if stats := gate.Stats(); stats.Settled != 1 || stats.Cold != 1 {
		t.Fatalf("Stats = %+v, want one settlement and one cold key", stats)
	}
}

func TestSettleRejectsMissingReplayAndExpired(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-j", 900)
	admitDemotion(t, gate, "key-j", "ticket-j1", 30, 1000)
	if _, err := gate.Settle("ticket-j1", 1010); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := gate.Settle("ticket-j1", 1020); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := gate.Settle("ticket-missing", 1020); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	touchKey(t, gate, "key-k", 900)
	admitDemotion(t, gate, "key-k", "ticket-k1", 20, 1000)
	if _, err := gate.Settle("ticket-k1", 1101); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("settlement after the ticket deadline = %v, want ErrTicketExpired", err)
	}
	budget := gate.Budget()
	if budget.HotBytes != 20 || budget.ColdBytes != 30 || budget.Reserved != 20 || budget.Remaining != 980 {
		t.Fatalf("Budget = %+v, want one cold key and one pending reservation", budget)
	}
	if stats := gate.Stats(); stats.Settled != 1 || stats.Rejections != 3 {
		t.Fatalf("Stats = %+v, want one settlement and three rejections", stats)
	}
}

func TestSettleRefusesKeyAccessedWhilePending(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-l", 900)
	admitDemotion(t, gate, "key-l", "ticket-l1", 25, 1000)
	touchKey(t, gate, "key-l", 1005)
	if _, err := gate.Settle("ticket-l1", 1010); !errors.Is(err, impl.ErrKeyAccessed) {
		t.Fatalf("settlement of an accessed key = %v, want ErrKeyAccessed", err)
	}
	if budget := gate.Budget(); budget.Reserved != 25 || budget.HotBytes != 25 || budget.ColdBytes != 0 {
		t.Fatalf("Budget = %+v, want the reservation untouched by the refused settlement", budget)
	}
	released, err := gate.ReleaseTicket("ticket-l1", "accessed-recently", 1015)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.State != impl.TicketReleased || released.Bytes != 25 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	if budget := gate.Budget(); budget.Reserved != 0 || budget.HotBytes != 0 || budget.ColdBytes != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the reservation returned to the hot tier", budget)
	}
	if key, ok := gate.KeyInfo("key-l"); !ok || key.Pending != 0 || key.HotBytes != 0 || key.Tickets != 1 {
		t.Fatalf("KeyInfo = %+v/%v, want the released key", key, ok)
	}
	if _, err := gate.ReleaseTicket("ticket-l1", "again", 1020); !errors.Is(err, impl.ErrTicketReleased) {
		t.Fatalf("repeated release = %v, want ErrTicketReleased", err)
	}
	if stats := gate.Stats(); stats.Released != 1 || stats.Rejections != 2 {
		t.Fatalf("Stats = %+v, want one release and two rejections", stats)
	}
}

// 场景：到期
func TestExpireReturnsReservedBytes(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-m", 900)
	admitDemotion(t, gate, "key-m", "ticket-m1", 35, 1000)
	view := gate.Expire(1100)
	if view.At != 1100 || view.Tickets != 1 || view.Keys != 1 || view.Returned != 35 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one ticket returning 35 bytes", view)
	}
	if ticket, ok := gate.TicketInfo("ticket-m1"); !ok || ticket.State != impl.TicketExpired {
		t.Fatalf("TicketInfo(ticket-m1) = %+v/%v, want the expired ticket", ticket, ok)
	}
	if key, ok := gate.KeyInfo("key-m"); !ok || key.State != impl.KeyHot || key.HotBytes != 0 || key.Pending != 0 {
		t.Fatalf("KeyInfo = %+v/%v, want the key back in the hot tier without reservation", key, ok)
	}
	if budget := gate.Budget(); budget.HotBytes != 0 || budget.Reserved != 0 || budget.ColdBytes != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the reservation returned", budget)
	}
	if stats := gate.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expiry", stats)
	}
}

// 场景：轮换
func TestRotateAdvancesGenerationAndClearsKeys(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-n", 900)
	old := admitDemotion(t, gate, "key-n", "ticket-n1", 40, 1000)
	view := gate.Rotate(1100)
	if view.Generation != 2 || view.Tickets != 1 || view.Keys != 1 {
		t.Fatalf("Rotate = %+v, want generation two with one voided ticket", view)
	}
	if gate.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", gate.Generation())
	}
	if _, ok := gate.KeyInfo("key-n"); ok {
		t.Fatalf("KeyInfo(key-n) survived the rotation")
	}
	if ticket, ok := gate.TicketInfo(old.TicketID); !ok || ticket.Generation != 1 || ticket.State != impl.TicketExpired {
		t.Fatalf("TicketInfo(old) = %+v/%v, want the expired generation-one record", ticket, ok)
	}
	if _, err := gate.ReleaseTicket(old.TicketID, "stale", 1105); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("release of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	budget := gate.Budget()
	if budget.Generation != 2 || budget.HotBytes != 0 || budget.ColdBytes != 0 || budget.Reserved != 0 || budget.Remaining != 1000 || budget.Keys != 0 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	touchKey(t, gate, "key-n", 1110)
	fresh := admitDemotion(t, gate, "key-n", "ticket-n2", 25, 1200)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := gate.Stats(); stats.Rotations != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one rotation and two admissions", stats)
	}
}

// 场景：冻结
func TestFreezeThawStopsDemotion(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-o", 900)
	admitDemotion(t, gate, "key-o", "ticket-o1", 20, 1000)
	frozen, err := gate.FreezeState("compaction")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "compaction" || frozen.Generation != 1 || frozen.Tickets != 1 || frozen.PendingBytes != 20 {
		t.Fatalf("FreezeState = %+v, want a frozen gate holding one reservation", frozen)
	}
	touchKey(t, gate, "key-p", 900)
	if _, err := gate.Admit(impl.DemotionRequest{Key: "key-p", TicketID: "ticket-p1", Bytes: 10}, 1000); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := gate.Settle("ticket-o1", 1005); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := gate.ReleaseTicket("ticket-o1", "cancelled", 1006); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("release on a frozen gate = %v, want ErrFrozen", err)
	}
	if view := gate.Expire(2000); view.Tickets != 0 || view.Returned != 0 {
		t.Fatalf("Expire on a frozen gate = %+v, want no expiry", view)
	}
	if view := gate.Rotate(2000); view.Generation != 0 {
		t.Fatalf("Rotate on a frozen gate = %+v, want no rotation", view)
	}
	if _, err := gate.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := gate.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running gate", thawed)
	}
	if _, err := gate.Settle("ticket-o1", 1010); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := gate.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := gate.Stats(); stats.Freezes != 1 || stats.Thaws != 1 || stats.Settled != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one settlement", stats)
	}
}

// 场景：回调
func TestRecallPromotesColdKey(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-q", 900)
	admitDemotion(t, gate, "key-q", "ticket-q1", 40, 1000)
	if _, err := gate.Settle("ticket-q1", 1010); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := gate.Recall("key-q", 1020)
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if view.State != impl.KeyHot || view.HotBytes != 40 || view.ColdBytes != 0 || view.LastAccess != 1020 {
		t.Fatalf("Recall = %+v, want forty bytes back in the hot tier", view)
	}
	budget := gate.Budget()
	if budget.HotBytes != 40 || budget.ColdBytes != 0 || budget.Reserved != 0 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty hot bytes", budget)
	}
	if gate.HotBytes() != 40 || gate.ColdBytes() != 0 {
		t.Fatalf("byte counters = %d/%d, want 40/0", gate.HotBytes(), gate.ColdBytes())
	}
	if _, err := gate.Recall("key-q", 1030); !errors.Is(err, impl.ErrKeyNotCold) {
		t.Fatalf("recall of a hot key = %v, want ErrKeyNotCold", err)
	}
	if _, err := gate.Recall("key-missing", 1030); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("recall of an untracked key = %v, want ErrKeyMissing", err)
	}
	if stats := gate.Stats(); stats.Recalled != 1 || stats.Hot != 1 {
		t.Fatalf("Stats = %+v, want one recall and one hot key", stats)
	}
}

// 场景：恢复
func TestSnapshotRestoreKeepsTierState(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-r", 900)
	admitDemotion(t, gate, "key-r", "ticket-r1", 40, 1000)
	if _, err := gate.Settle("ticket-r1", 1010); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	touchKey(t, gate, "key-s", 900)
	admitDemotion(t, gate, "key-s", "ticket-s1", 30, 1000)
	if _, err := gate.FreezeState("transfer"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewTierDemotionGate(impl.DemotionPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || !target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/true", target.Generation(), target.Frozen())
	}
	budget := target.Budget()
	if budget.HotBytes != 30 || budget.ColdBytes != 40 || budget.Reserved != 30 || budget.Remaining != 970 || budget.Keys != 2 || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want 30 hot and 40 cold", budget)
	}
	if key, ok := target.KeyInfo("key-s"); !ok || key.Pending != 1 || key.HotBytes != 30 {
		t.Fatalf("KeyInfo(key-s) after restore = %+v/%v, want the pending reservation", key, ok)
	}
	if ticket, ok := target.TicketInfo("ticket-r1"); !ok || ticket.State != impl.TicketSettled {
		t.Fatalf("TicketInfo(ticket-r1) after restore = %+v/%v, want the settled ticket", ticket, ok)
	}
	if _, err := target.ThawState("resume"); err != nil {
		t.Fatalf("ThawState after restore: %v", err)
	}
	if _, err := target.Settle("ticket-s1", 1020); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.ColdBytes != 70 || budget.HotBytes != 0 || budget.Reserved != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget after restored settlement = %+v, want seventy cold bytes", budget)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	gate := impl.NewTierDemotionGate(demotionPolicy())
	touchKey(t, gate, "key-t", 900)
	admitDemotion(t, gate, "key-t", "ticket-t1", 50, 1000)
	for i, payload := range [][]byte{nil, {}, []byte("not-a-demotion-gate"), []byte("{")} {
		if err := gate.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := gate.Budget(); budget.HotBytes != 50 || budget.Reserved != 50 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous gate", i, budget)
		}
		if ticket, ok := gate.TicketInfo("ticket-t1"); !ok || ticket.State != impl.TicketPending {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the pending ticket", i, ticket, ok)
		}
	}
}

// 场景：并发
func TestConcurrentDistinctKeysDemoteIndependently(t *testing.T) {
	policy := demotionPolicy()
	policy.MaxKeys = 8
	policy.MaxTickets = 8
	gate := impl.NewTierDemotionGate(policy)
	const workers = 8
	for i := 0; i < workers; i++ {
		touchKey(t, gate, fmt.Sprintf("key-%02d", i), 900)
	}
	var wg sync.WaitGroup
	tickets := make([]impl.DemotionTicketView, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			tickets[n], errs[n] = gate.Admit(impl.DemotionRequest{
				Key:      fmt.Sprintf("key-%02d", n),
				TicketID: fmt.Sprintf("ticket-%02d", n),
				Bytes:    10,
			}, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("admitter %d: Admit: %v", i, err)
		}
	}
	if keys := gate.ListKeys(); len(keys) != workers {
		t.Fatalf("ListKeys = %+v, want %d keys", keys, workers)
	}
	if budget := gate.Budget(); budget.Reserved != 80 || budget.HotBytes != 80 || budget.Tickets != workers {
		t.Fatalf("Budget = %+v, want eighty reserved", budget)
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = gate.Settle(tickets[n].TicketID, 1010)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := gate.Budget(); budget.ColdBytes != 80 || budget.HotBytes != 0 || budget.Reserved != 0 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty cold bytes", budget)
	}
	if stats := gate.Stats(); stats.Admitted != workers || stats.Settled != workers {
		t.Fatalf("Stats = %+v, want %d admissions and settlements", stats, workers)
	}
}

// 场景：宽规模
func TestWideTierGateMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 48
	for _, total := range []int{50000, 100000} {
		policy := impl.DemotionPolicy{
			MaxKeys:     total,
			MaxTickets:  total,
			MaxPerKey:   1,
			HotCapacity: int64(total) * 4,
			ColdWindow:  1,
			TicketLife:  1 << 40,
			MaxCompares: maxCompare,
		}
		gate := impl.NewTierDemotionGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			key := fmt.Sprintf("key-%07d", i)
			if _, err := gate.Touch(key, 1000); err != nil {
				t.Fatalf("%d keys: Touch(%q): %v", total, key, err)
			}
			if _, err := gate.Admit(impl.DemotionRequest{Key: key, TicketID: fmt.Sprintf("ticket-%07d", i), Bytes: 2}, 1001); err != nil {
				t.Fatalf("%d keys: Admit(%q): %v", total, key, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 128<<20 {
			t.Fatalf("%d keys use %d bytes, want at most 128 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("ticket-%07d", i%total)
			start := time.Now()
			view, err := gate.Settle(ticketID, 1010)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d keys: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d keys: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 600*time.Microsecond {
			t.Fatalf("%d keys p99 settle = %v, want at most 600us", total, p99)
		}
		if stats := gate.Stats(); stats.Tickets != total-probes || stats.Admitted != int64(total) || stats.Settled != probes {
			t.Fatalf("%d keys: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
