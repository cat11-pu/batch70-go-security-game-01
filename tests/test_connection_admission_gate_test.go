package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-connection-admission-gate"
)

func testGatePolicy() impl.GatePolicy {
	return impl.GatePolicy{
		MaxLeases:  6,
		MaxPerPeer: 2,
		MaxTickets: 12,
		LeaseTTL:   100,
		TicketTTL:  80,
	}
}

func mustAdmit(t *testing.T, gate *impl.ConnectionAdmissionGate, connKey, peer string, now int64) impl.TicketView {
	t.Helper()
	ticket, err := gate.Admit(impl.AdmitRequest{ConnKey: connKey, Peer: peer}, now)
	if err != nil {
		t.Fatalf("Admit(%s,%s) failed: %v", connKey, peer, err)
	}
	return ticket
}

// 场景：策略
func TestApplyPolicyReplacesGateBounds(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	next := impl.GatePolicy{
		MaxLeases:  9,
		MaxPerPeer: 3,
		MaxTickets: 18,
		LeaseTTL:   150,
		TicketTTL:  120,
	}
	if err := gate.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy failed: %v", err)
	}
	if got := gate.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	cases := []impl.GatePolicy{
		{MaxLeases: 0, MaxPerPeer: 2, MaxTickets: 12, LeaseTTL: 100, TicketTTL: 80},
		{MaxLeases: 6, MaxPerPeer: 0, MaxTickets: 12, LeaseTTL: 100, TicketTTL: 80},
		{MaxLeases: 6, MaxPerPeer: 2, MaxTickets: 0, LeaseTTL: 100, TicketTTL: 80},
		{MaxLeases: 6, MaxPerPeer: 2, MaxTickets: 12, LeaseTTL: 0, TicketTTL: 80},
		{MaxLeases: 6, MaxPerPeer: 2, MaxTickets: 12, LeaseTTL: 100, TicketTTL: 0},
	}
	for i, policy := range cases {
		if err := gate.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) error = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := gate.Policy(); got != testGatePolicy() {
		t.Fatalf("Policy() = %+v, want the original policy after every rejection", got)
	}
}

// 场景：准入
func TestAdmitRecordsActiveLease(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	ticket := mustAdmit(t, gate, "conn-a", "peer-a", 1000)
	if ticket.Phase != impl.TicketPending || ticket.Generation != 1 || ticket.ExpiresAt != 1080 {
		t.Fatalf("ticket = %+v, want a pending generation-1 ticket expiring at 1080", ticket)
	}
	if ticket.LeaseID == "" || ticket.ConnKey != "conn-a" || ticket.Peer != "peer-a" {
		t.Fatalf("ticket = %+v, want it bound to conn-a and peer-a", ticket)
	}
	lease, ok := gate.LeaseOf("conn-a")
	if !ok || lease.LeaseID != ticket.LeaseID || lease.Phase != impl.LeaseActive ||
		lease.ExpiresAt != 1100 || lease.Generation != 1 || lease.Tickets != 1 {
		t.Fatalf("lease = %+v/%v, want the active lease of the ticket", lease, ok)
	}
	if gate.LeaseCount() != 1 || gate.ActiveLeases() != 1 || gate.TicketCount() != 1 {
		t.Fatalf("counts = leases %d active %d tickets %d, want 1/1/1",
			gate.LeaseCount(), gate.ActiveLeases(), gate.TicketCount())
	}
	if gate.PendingTickets() != 1 || gate.PeerCount() != 1 || gate.PeerLeases("peer-a") != 1 {
		t.Fatalf("pending %d peers %d peer-leases %d, want 1/1/1",
			gate.PendingTickets(), gate.PeerCount(), gate.PeerLeases("peer-a"))
	}
	if ids := gate.LeaseIDs(); len(ids) != 1 || ids[0] != "conn-a" {
		t.Fatalf("LeaseIDs() = %v, want [conn-a]", ids)
	}
	if oldest := gate.OldestExpiry(); oldest != 1100 {
		t.Fatalf("OldestExpiry() = %d, want 1100", oldest)
	}
	if stats := gate.Stats(); stats.Admits != 1 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want one admit and one active lease", stats)
	}
}

func TestAdmitRejectsFrozenGate(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	if err := gate.FreezeState(1000); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if !gate.Frozen() {
		t.Fatalf("Frozen() = false after FreezeState")
	}
	if _, err := gate.Admit(impl.AdmitRequest{ConnKey: "conn-b", Peer: "peer-b"}, 1000); !errors.Is(err, impl.ErrGateFrozen) {
		t.Fatalf("admission on a frozen gate error = %v, want ErrGateFrozen", err)
	}
	if gate.LeaseCount() != 0 || gate.TicketCount() != 0 {
		t.Fatalf("counts = %d/%d, want zero after the rejected admission", gate.LeaseCount(), gate.TicketCount())
	}
	if stats := gate.Stats(); stats.Freezes != 1 || stats.Rejections != 1 {
		t.Fatalf("stats = %+v, want one freeze and one rejection", stats)
	}
}

func TestAdmitRejectsPeerQuota(t *testing.T) {
	policy := testGatePolicy()
	policy.MaxPerPeer = 1
	gate := impl.NewConnectionAdmissionGate(policy)
	mustAdmit(t, gate, "conn-c", "peer-c", 1000)
	if _, err := gate.Admit(impl.AdmitRequest{ConnKey: "conn-d", Peer: "peer-c"}, 1000); !errors.Is(err, impl.ErrPeerQuota) {
		t.Fatalf("second admission for the same peer error = %v, want ErrPeerQuota", err)
	}
	if gate.LeaseCount() != 1 || gate.ActiveLeases() != 1 {
		t.Fatalf("counts = %d/%d, want the admitted lease only", gate.LeaseCount(), gate.ActiveLeases())
	}
}

func TestAdmitRejectsLeaseQuota(t *testing.T) {
	policy := testGatePolicy()
	policy.MaxLeases = 1
	gate := impl.NewConnectionAdmissionGate(policy)
	mustAdmit(t, gate, "conn-e", "peer-e", 1000)
	if _, err := gate.Admit(impl.AdmitRequest{ConnKey: "conn-f", Peer: "peer-f"}, 1000); !errors.Is(err, impl.ErrLeaseQuota) {
		t.Fatalf("admission over the lease quota error = %v, want ErrLeaseQuota", err)
	}
	if gate.LeaseCount() != 1 || gate.PeerCount() != 1 {
		t.Fatalf("counts = %d/%d, want only the first lease", gate.LeaseCount(), gate.PeerCount())
	}
}

// 场景：结算
func TestSettleReleasesLease(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	ticket := mustAdmit(t, gate, "conn-g", "peer-g", 1000)
	lease, err := gate.Settle(ticket.TicketID, 1010)
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if lease.Phase != impl.LeaseSettled {
		t.Fatalf("lease = %+v, want the settled phase", lease)
	}
	stored, ok := gate.LeaseOf("conn-g")
	if !ok || stored.Phase != impl.LeaseSettled {
		t.Fatalf("lease = %+v/%v, want the settled lease", stored, ok)
	}
	if gate.ActiveLeases() != 0 || gate.PendingTickets() != 0 {
		t.Fatalf("active %d pending %d, want zero after settlement", gate.ActiveLeases(), gate.PendingTickets())
	}
	if gate.SettledTickets() != 1 || gate.PeerLeases("peer-g") != 0 || gate.PeerCount() != 0 {
		t.Fatalf("settled %d peer-leases %d peers %d, want 1/0/0",
			gate.SettledTickets(), gate.PeerLeases("peer-g"), gate.PeerCount())
	}
	if stats := gate.Stats(); stats.Settles != 1 {
		t.Fatalf("stats = %+v, want one settlement", stats)
	}
}

func TestSettleRejectsUnknownTicket(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	if _, err := gate.Settle("ticket-missing", 1010); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settle of an unknown ticket error = %v, want ErrTicketMissing", err)
	}
	if gate.SettledTickets() != 0 || gate.LeaseCount() != 0 {
		t.Fatalf("counts = %d/%d, want zero after the rejected settlement", gate.SettledTickets(), gate.LeaseCount())
	}
}

// 场景：到期与轮换
func TestExpireReclaimsLeases(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	ticket := mustAdmit(t, gate, "conn-h", "peer-h", 1000)
	expired, err := gate.Expire(1101)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("Expire() = %d, want 1 reclaimed lease", expired)
	}
	if gate.ActiveLeases() != 0 || gate.PeerLeases("peer-h") != 0 || gate.PeerCount() != 0 {
		t.Fatalf("active %d peer-leases %d peers %d, want zero after expiry",
			gate.ActiveLeases(), gate.PeerLeases("peer-h"), gate.PeerCount())
	}
	stored, ok := gate.LeaseOf("conn-h")
	if !ok || stored.Phase != impl.LeaseExpired {
		t.Fatalf("lease = %+v/%v, want the expired lease", stored, ok)
	}
	if view, ok := gate.TicketOf(ticket.TicketID); !ok || view.Phase != impl.TicketExpired {
		t.Fatalf("ticket = %+v/%v, want the expired ticket", view, ok)
	}
	if gate.ExpiredTickets() != 1 || gate.Stats().Expirations != 1 {
		t.Fatalf("expired tickets %d stats %+v, want one expiry", gate.ExpiredTickets(), gate.Stats())
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	first := mustAdmit(t, gate, "conn-i", "peer-i", 1000)
	mustAdmit(t, gate, "conn-j", "peer-j", 1000)
	generation, err := gate.Rotate(1050)
	if err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if generation != 2 || gate.Generation() != 2 {
		t.Fatalf("generation = %d/%d, want 2 after one rotation", generation, gate.Generation())
	}
	if gate.ActiveLeases() != 0 || gate.PendingTickets() != 0 {
		t.Fatalf("active %d pending %d, want zero after rotation", gate.ActiveLeases(), gate.PendingTickets())
	}
	if _, err := gate.Settle(first.TicketID, 1055); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("settlement of a rotated ticket error = %v, want ErrTicketExpired", err)
	}
	fresh := mustAdmit(t, gate, "conn-k", "peer-k", 1055)
	if fresh.Generation != 2 || fresh.ExpiresAt != 1135 {
		t.Fatalf("ticket = %+v, want a generation-2 ticket expiring at 1135", fresh)
	}
	if stats := gate.Stats(); stats.Rotations != 1 {
		t.Fatalf("stats = %+v, want one rotation", stats)
	}
}

// 场景：冻结与恢复
func TestFreezeThenThawResumesAdmissions(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	if err := gate.FreezeState(1000); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if _, err := gate.Admit(impl.AdmitRequest{ConnKey: "conn-l", Peer: "peer-l"}, 1005); !errors.Is(err, impl.ErrGateFrozen) {
		t.Fatalf("admission during the freeze error = %v, want ErrGateFrozen", err)
	}
	if err := gate.ThawState(1010); err != nil {
		t.Fatalf("ThawState failed: %v", err)
	}
	if gate.Frozen() {
		t.Fatalf("Frozen() = true after ThawState")
	}
	ticket := mustAdmit(t, gate, "conn-l", "peer-l", 1010)
	if ticket.Generation != 1 || ticket.ExpiresAt != 1090 {
		t.Fatalf("ticket = %+v, want a generation-1 ticket expiring at 1090", ticket)
	}
	if stats := gate.Stats(); stats.Freezes != 1 || stats.Thaws != 1 {
		t.Fatalf("stats = %+v, want one freeze and one thaw", stats)
	}
}

func TestSnapshotRestorePreservesGateState(t *testing.T) {
	policy := testGatePolicy()
	gate := impl.NewConnectionAdmissionGate(policy)
	settled := mustAdmit(t, gate, "conn-m", "peer-m", 1000)
	if _, err := gate.Settle(settled.TicketID, 1010); err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	mustAdmit(t, gate, "conn-n", "peer-n", 1020)
	if err := gate.FreezeState(1030); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	data := gate.Snapshot()
	if len(data) == 0 {
		t.Fatalf("Snapshot() returned an empty payload")
	}
	restored := impl.NewConnectionAdmissionGate(policy)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.Frozen() || restored.Generation() != gate.Generation() {
		t.Fatalf("restored frozen %v generation %d, want frozen %v generation %d",
			restored.Frozen(), restored.Generation(), gate.Frozen(), gate.Generation())
	}
	if restored.LeaseCount() != 2 || restored.ActiveLeases() != 1 || restored.SettledTickets() != 1 {
		t.Fatalf("restored counts = %d/%d/%d, want 2/1/1",
			restored.LeaseCount(), restored.ActiveLeases(), restored.SettledTickets())
	}
	old, ok := restored.LeaseOf("conn-m")
	if !ok || old.Phase != impl.LeaseSettled || old.ExpiresAt != 1100 {
		t.Fatalf("restored settled lease = %+v/%v, want it settled and expiring at 1100", old, ok)
	}
	live, ok := restored.LeaseOf("conn-n")
	if !ok || live.Phase != impl.LeaseActive || live.ExpiresAt != 1120 {
		t.Fatalf("restored active lease = %+v/%v, want it active and expiring at 1120", live, ok)
	}
	if restored.Stats().Admits != 2 || restored.Stats().Settles != 1 {
		t.Fatalf("restored stats = %+v, want two admits and one settlement", restored.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	cases := [][]byte{
		nil,
		[]byte("{"),
		[]byte(`{"generation":`),
	}
	for i, data := range cases {
		if err := gate.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("case %d: Restore error = %v, want ErrBadSnapshot", i, err)
		}
	}
	if gate.LeaseCount() != 0 || gate.TicketCount() != 0 {
		t.Fatalf("counts = %d/%d, want the gate untouched by malformed payloads",
			gate.LeaseCount(), gate.TicketCount())
	}
}

// 场景：并发
func TestConcurrentDistinctPeersAdmitted(t *testing.T) {
	gate := impl.NewConnectionAdmissionGate(testGatePolicy())
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = gate.Admit(impl.AdmitRequest{
				ConnKey: fmt.Sprintf("conn-%02d", i),
				Peer:    fmt.Sprintf("peer-%02d", i),
			}, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("admission %d failed: %v", i, err)
		}
	}
	if gate.ActiveLeases() != workers || gate.LeaseCount() != workers {
		t.Fatalf("counts = %d/%d, want %d active leases", gate.ActiveLeases(), gate.LeaseCount(), workers)
	}
	if stats := gate.Stats(); stats.Admits != workers {
		t.Fatalf("stats = %+v, want %d admits", stats, workers)
	}
}

// 场景：宽规模
func TestAdmissionLatencyAtWideScale(t *testing.T) {
	policy := impl.GatePolicy{
		MaxLeases:  40000,
		MaxPerPeer: 40000,
		MaxTickets: 80000,
		LeaseTTL:   1 << 40,
		TicketTTL:  1 << 40,
	}
	gate := impl.NewConnectionAdmissionGate(policy)
	const admissions = 40000
	durations := make([]time.Duration, 0, admissions)
	for i := 0; i < admissions; i++ {
		begin := time.Now()
		_, err := gate.Admit(impl.AdmitRequest{
			ConnKey: fmt.Sprintf("conn-%05d", i),
			Peer:    fmt.Sprintf("peer-%04d", i%4000),
		}, 1000)
		if err != nil {
			t.Fatalf("admission %d failed: %v", i, err)
		}
		durations = append(durations, time.Since(begin))
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	if p99 > 240*time.Microsecond {
		t.Fatalf("p99 = %v, want at most 240us over %d admissions", p99, admissions)
	}
	if stats := gate.Stats(); stats.Compared > int64(48*admissions) {
		t.Fatalf("compared %d records, want at most %d", stats.Compared, 48*admissions)
	}
	var mem runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&mem)
	if mem.HeapAlloc > 80<<20 {
		t.Fatalf("heap = %d bytes, want at most 80MB", mem.HeapAlloc)
	}
}
