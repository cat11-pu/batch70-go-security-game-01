package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-spawn-wave-window"
)

func wavePolicy() impl.WavePolicy {
	return impl.WavePolicy{
		SliceTicks:    12,
		MaxWaves:      8,
		MaxTickets:    64,
		TargetCount:   20,
		CompareBudget: 128,
	}
}

func admitSpawn(t *testing.T, w *impl.SpawnWaveWindow, waveID, monsterKey string, count int) impl.SpawnTicket {
	t.Helper()
	ticket, err := w.Admit(waveID, monsterKey, count)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d): %v", waveID, monsterKey, count, err)
	}
	return ticket
}

func settleSpawn(t *testing.T, w *impl.SpawnWaveWindow, ticketID string) impl.SpawnReceipt {
	t.Helper()
	receipt, err := w.Settle(ticketID)
	if err != nil {
		t.Fatalf("Settle(%q): %v", ticketID, err)
	}
	return receipt
}

func TestApplyPolicyAdoptsWaveBounds(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	want := impl.WavePolicy{
		SliceTicks:    20,
		MaxWaves:      12,
		MaxTickets:    128,
		TargetCount:   40,
		CompareBudget: 48,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	noSlice := want
	noSlice.SliceTicks = 0
	if err := w.ApplyPolicy(noSlice); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero slice ticks = %v, want ErrInvalidArgument", err)
	}
	noTarget := want
	noTarget.TargetCount = 0
	if err := w.ApplyPolicy(noTarget); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero target = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := w.ListWaves(); len(list) != 0 {
		t.Fatalf("ListWaves() = %+v, want none", list)
	}
}

func TestAdmitIssuesSpawnTicket(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	ticket := admitSpawn(t, w, "crypt-north", "skeleton", 4)
	want := impl.SpawnTicket{
		TicketID:   "crypt-north/skeleton",
		WaveID:     "crypt-north",
		MonsterKey: "skeleton",
		Count:      4,
		Slice:      0,
		Deadline:   12,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := w.TicketInfo("crypt-north/skeleton")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	view, ok := w.WaveInfo("crypt-north")
	if !ok || view.Target != 20 || view.Spawned != 0 || view.Pending != 1 || view.Slice != 0 || view.Generation != 1 || view.Closed || view.Frozen {
		t.Fatalf("WaveInfo = %+v/%v, want one pending batch at slice zero", view, ok)
	}
	if list := w.ListWaves(); len(list) != 1 || list[0].WaveID != "crypt-north" {
		t.Fatalf("ListWaves() = %+v, want the crypt-north wave", list)
	}
}

func TestAdmitRejectsDuplicateMonsterAndBadCount(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	admitSpawn(t, w, "crypt-north", "skeleton", 2)
	if _, err := w.Admit("crypt-north", "skeleton", 1); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("repeated monster key = %v, want ErrTicketExists", err)
	}
	if _, err := w.Admit("crypt-north", "ghoul", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero count = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("crypt-north", "ghoul", -2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative count = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("", "ghoul", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty wave identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("crypt-north", "", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty monster key = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("crypt-north", "ghoul", 25); !errors.Is(err, impl.ErrTargetExceeded) {
		t.Fatalf("count above the target = %v, want ErrTargetExceeded", err)
	}
	if _, err := w.Admit("crypt-south", "skeleton", 2); err != nil {
		t.Fatalf("the same monster key on another wave = %v, want no error", err)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 6 || stats.Waves != 2 || stats.Tickets != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and six rejected", stats)
	}
}

func TestSettleAdvancesSpawnedCount(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	admitSpawn(t, w, "crypt-north", "skeleton", 6)
	admitSpawn(t, w, "crypt-north", "archer", 4)
	receipt := settleSpawn(t, w, "crypt-north/skeleton")
	want := impl.SpawnReceipt{
		TicketID:   "crypt-north/skeleton",
		WaveID:     "crypt-north",
		MonsterKey: "skeleton",
		Count:      6,
		Spawned:    6,
		Remaining:  14,
		Generation: 1,
		Settled:    1,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	view, ok := w.WaveInfo("crypt-north")
	if !ok || view.Spawned != 6 || view.Pending != 1 || view.Closed {
		t.Fatalf("WaveInfo = %+v/%v, want six spawned and one pending", view, ok)
	}
	second := settleSpawn(t, w, "crypt-north/archer")
	if second.Spawned != 10 || second.Remaining != 10 {
		t.Fatalf("second Settle = %+v, want ten spawned and ten remaining", second)
	}
	if stats := w.Stats(); stats.Settled != 2 || stats.Spawned != 10 || stats.Tickets != 2 {
		t.Fatalf("Stats() = %+v, want two settlements and ten spawned", stats)
	}
}

func TestSettleRejectsOverTargetAndReplay(t *testing.T) {
	policy := wavePolicy()
	policy.TargetCount = 10
	w := impl.NewSpawnWaveWindow(policy)
	admitSpawn(t, w, "crypt-north", "a", 6)
	admitSpawn(t, w, "crypt-north", "b", 4)
	settleSpawn(t, w, "crypt-north/a")
	settleSpawn(t, w, "crypt-north/b")
	if _, err := w.Settle("crypt-north/b"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle("crypt-north/missing"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Admit("crypt-north", "c", 1); !errors.Is(err, impl.ErrWaveClosed) {
		t.Fatalf("admission after the target was met = %v, want ErrWaveClosed", err)
	}
	view, ok := w.WaveInfo("crypt-north")
	if !ok || view.Spawned != 10 || !view.Closed || view.Pending != 0 {
		t.Fatalf("WaveInfo = %+v/%v, want a closed wave with ten spawned", view, ok)
	}
	if stats := w.Stats(); stats.Settled != 2 || stats.Closed != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two settled and a closed wave", stats)
	}
}

func TestSettleWaveClosesAndSettlesRemainder(t *testing.T) {
	policy := wavePolicy()
	policy.TargetCount = 10
	policy.SliceTicks = 8
	w := impl.NewSpawnWaveWindow(policy)
	admitSpawn(t, w, "wave-1", "a", 3)
	admitSpawn(t, w, "wave-1", "b", 2)
	report, err := w.SettleWave("wave-1")
	if err != nil {
		t.Fatalf("SettleWave: %v", err)
	}
	if report.Settled != 2 || report.Closed != 1 || report.Remainder != 5 || report.Generation != 1 {
		t.Fatalf("SettleWave = %+v, want two settled and a remainder of five", report)
	}
	view, ok := w.WaveInfo("wave-1")
	if !ok || view.Spawned != 5 || !view.Closed || view.Pending != 0 {
		t.Fatalf("WaveInfo = %+v/%v, want the closed wave with five spawned", view, ok)
	}
	if _, err := w.Settle("wave-1/a"); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("settlement after a wave settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := w.SettleWave("wave-1"); !errors.Is(err, impl.ErrWaveClosed) {
		t.Fatalf("second SettleWave = %v, want ErrWaveClosed", err)
	}
	if _, err := w.SettleWave("ghost"); !errors.Is(err, impl.ErrWaveMissing) {
		t.Fatalf("SettleWave on an unknown wave = %v, want ErrWaveMissing", err)
	}
	if stats := w.Stats(); stats.Settled != 2 || stats.Closed != 1 || stats.Remainder != 5 {
		t.Fatalf("Stats() = %+v, want two settlements and a remainder of five", stats)
	}
}

func TestAdvanceMovesSliceAndExpires(t *testing.T) {
	policy := wavePolicy()
	policy.SliceTicks = 10
	w := impl.NewSpawnWaveWindow(policy)
	ticket := admitSpawn(t, w, "wave-1", "a", 2)
	view, err := w.Advance("wave-1", 4)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if view.Slice != 4 || view.Pending != 1 || view.Closed {
		t.Fatalf("Advance = %+v, want slice four with one pending ticket", view)
	}
	view, err = w.Advance("wave-1", 6)
	if err != nil {
		t.Fatalf("second Advance: %v", err)
	}
	if view.Slice != 10 || view.Pending != 0 || !view.Closed {
		t.Fatalf("second Advance = %+v, want slice ten closed and empty", view)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("settlement of an expired ticket = %v, want ErrTicketExpired", err)
	}
	if _, err := w.Advance("wave-1", 1); !errors.Is(err, impl.ErrWaveClosed) {
		t.Fatalf("Advance on a closed wave = %v, want ErrWaveClosed", err)
	}
	if _, err := w.Advance("ghost", 1); !errors.Is(err, impl.ErrWaveMissing) {
		t.Fatalf("Advance on an unknown wave = %v, want ErrWaveMissing", err)
	}
	if stats := w.Stats(); stats.Expired != 1 || stats.Closed != 1 || stats.Remainder != 20 {
		t.Fatalf("Stats() = %+v, want one expiry and a remainder of twenty", stats)
	}
}

func TestCloseWaveStopsAdmission(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	ticket := admitSpawn(t, w, "wave-1", "a", 2)
	report, err := w.CloseWave("wave-1")
	if err != nil {
		t.Fatalf("CloseWave: %v", err)
	}
	if report.Closed != 1 || report.Expired != 1 || report.Remainder != 18 {
		t.Fatalf("CloseWave = %+v, want one expiry and a remainder of eighteen", report)
	}
	if _, err := w.Admit("wave-1", "b", 1); !errors.Is(err, impl.ErrWaveClosed) {
		t.Fatalf("admission on a closed wave = %v, want ErrWaveClosed", err)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketExpired) {
		t.Fatalf("settlement of the closed wave ticket = %v, want ErrTicketExpired", err)
	}
	if _, err := w.CloseWave("wave-1"); !errors.Is(err, impl.ErrWaveClosed) {
		t.Fatalf("second CloseWave = %v, want ErrWaveClosed", err)
	}
	if _, err := w.CloseWave("ghost"); !errors.Is(err, impl.ErrWaveMissing) {
		t.Fatalf("CloseWave on an unknown wave = %v, want ErrWaveMissing", err)
	}
	admitSpawn(t, w, "wave-2", "c", 1)
	if _, err := w.FreezeState("wave-2"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := w.CloseWave("wave-2"); !errors.Is(err, impl.ErrWaveFrozen) {
		t.Fatalf("CloseWave on a frozen wave = %v, want ErrWaveFrozen", err)
	}
	if stats := w.Stats(); stats.Closed != 1 || stats.Expired != 1 || stats.Remainder != 18 {
		t.Fatalf("Stats() = %+v, want one closed wave and one expired ticket", stats)
	}
}

func TestExpireClosesIdleWaves(t *testing.T) {
	policy := wavePolicy()
	policy.SliceTicks = 5
	policy.TargetCount = 10
	w := impl.NewSpawnWaveWindow(policy)
	admitSpawn(t, w, "idle", "a", 2)
	settleSpawn(t, w, "idle/a")
	admitSpawn(t, w, "busy", "b", 2)
	report, err := w.Expire(10)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Closed != 2 || report.Expired != 1 || report.Waves != 0 || report.Remainder != 18 {
		t.Fatalf("Expire = %+v, want two closed waves and a remainder of eighteen", report)
	}
	again, err := w.Expire(10)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Closed != 0 || again.Expired != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to drop", again)
	}
	admitSpawn(t, w, "held", "c", 1)
	if _, err := w.FreezeState("held"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	held, err := w.Expire(100)
	if err != nil {
		t.Fatalf("Expire over a frozen wave: %v", err)
	}
	if held.Closed != 0 || held.Expired != 0 {
		t.Fatalf("Expire over a frozen wave = %+v, want the frozen wave kept", held)
	}
	view, ok := w.WaveInfo("held")
	if !ok || !view.Frozen || view.Closed || view.Pending != 1 {
		t.Fatalf("WaveInfo = %+v/%v, want the frozen wave untouched", view, ok)
	}
	if stats := w.Stats(); stats.Expired != 1 || stats.Closed != 2 || stats.Remainder != 18 {
		t.Fatalf("Stats() = %+v, want one expiry and two closed waves", stats)
	}
}

func TestRotateDropsOldGeneration(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	ticket := admitSpawn(t, w, "wave-a", "a", 3)
	admitSpawn(t, w, "wave-b", "b", 2)
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Closed != 2 || report.Expired != 2 {
		t.Fatalf("Rotate = %+v, want generation two with two dropped waves", report)
	}
	if list := w.ListWaves(); len(list) != 0 {
		t.Fatalf("ListWaves() after rotate = %+v, want none", list)
	}
	if _, ok := w.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports an old-generation ticket", ticket.TicketID)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := w.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	fresh := admitSpawn(t, w, "wave-a", "a", 3)
	if fresh.Generation != 2 || fresh.Slice != 0 {
		t.Fatalf("Admit after rotate = %+v, want slice zero of generation two", fresh)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Waves != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats() = %+v, want one rotation and one live ticket", stats)
	}
}

func TestFreezeStatePausesWave(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	ticket := admitSpawn(t, w, "wave-1", "a", 2)
	view, err := w.FreezeState("wave-1")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Pending != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen wave with one pending batch", view)
	}
	if _, err := w.Admit("wave-1", "b", 1); !errors.Is(err, impl.ErrWaveFrozen) {
		t.Fatalf("Admit on a frozen wave = %v, want ErrWaveFrozen", err)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrWaveFrozen) {
		t.Fatalf("Settle on a frozen wave = %v, want ErrWaveFrozen", err)
	}
	if _, err := w.Advance("wave-1", 1); !errors.Is(err, impl.ErrWaveFrozen) {
		t.Fatalf("Advance on a frozen wave = %v, want ErrWaveFrozen", err)
	}
	if _, err := w.CloseWave("wave-1"); !errors.Is(err, impl.ErrWaveFrozen) {
		t.Fatalf("CloseWave on a frozen wave = %v, want ErrWaveFrozen", err)
	}
	if _, err := w.FreezeState("wave-1"); !errors.Is(err, impl.ErrWaveFrozen) {
		t.Fatalf("second FreezeState = %v, want ErrWaveFrozen", err)
	}
	if _, err := w.FreezeState("ghost"); !errors.Is(err, impl.ErrWaveMissing) {
		t.Fatalf("FreezeState on an unknown wave = %v, want ErrWaveMissing", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want one freeze and one admission", stats)
	}
}

func TestThawStateResumesSlice(t *testing.T) {
	w := impl.NewSpawnWaveWindow(wavePolicy())
	admitSpawn(t, w, "wave-1", "a", 1)
	if _, err := w.FreezeState("wave-1"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := w.Advance("wave-1", 1); !errors.Is(err, impl.ErrWaveFrozen) {
		t.Fatalf("Advance while frozen = %v, want ErrWaveFrozen", err)
	}
	view, err := w.ThawState("wave-1")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || view.Slice != 0 || view.Pending != 1 {
		t.Fatalf("ThawState = %+v, want the wave resumed at slice zero", view)
	}
	if _, err := w.ThawState("wave-1"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen wave = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.ThawState("ghost"); !errors.Is(err, impl.ErrWaveMissing) {
		t.Fatalf("ThawState on an unknown wave = %v, want ErrWaveMissing", err)
	}
	ticket := admitSpawn(t, w, "wave-1", "b", 1)
	if ticket.Slice != 0 || ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want slice zero of generation one", ticket)
	}
	if stats := w.Stats(); stats.Thawed != 1 || stats.Frozen != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and two admissions", stats)
	}
}
