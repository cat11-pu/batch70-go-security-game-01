package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"testing"
	"time"

	impl "gsb/batch70-go-game-playlist-lease"
)

func playlistPolicy() impl.PlaylistPolicy {
	return impl.PlaylistPolicy{
		MaxTracks:   16,
		MaxLeases:   32,
		MaxPerTrack: 1,
		MaxDuration: 600,
		MaxCompare:  16,
	}
}

func queueTrack(t *testing.T, p *impl.PlaylistLease, trackID string, duration int) impl.TrackView {
	t.Helper()
	track, err := p.Queue(trackID, duration)
	if err != nil {
		t.Fatalf("Queue(%q,%d): %v", trackID, duration, err)
	}
	return track
}

func startLease(t *testing.T, p *impl.PlaylistLease, trackID string, at int64) impl.PlayLease {
	t.Helper()
	lease, err := p.Admit(trackID, at)
	if err != nil {
		t.Fatalf("Admit(%q,%d): %v", trackID, at, err)
	}
	return lease
}

func TestApplyPolicyAdoptsPlaylistBounds(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	next := impl.PlaylistPolicy{
		MaxTracks:   24,
		MaxLeases:   48,
		MaxPerTrack: 2,
		MaxDuration: 900,
		MaxCompare:  20,
	}
	if err := p.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := p.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	for i, bad := range []impl.PlaylistPolicy{
		{MaxTracks: 0, MaxLeases: 48, MaxPerTrack: 2, MaxDuration: 900, MaxCompare: 20},
		{MaxTracks: 24, MaxLeases: 48, MaxPerTrack: 2, MaxDuration: 0, MaxCompare: 20},
		{MaxTracks: 24, MaxLeases: 48, MaxPerTrack: 2, MaxDuration: 900, MaxCompare: 0},
	} {
		if err := p.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("ApplyPolicy case %d = %v, want ErrInvalidPolicy", i, err)
		}
	}
	if got := p.Policy(); got != next {
		t.Fatalf("Policy after rejected replacements = %+v, want %+v", got, next)
	}
}

func TestQueueOrdersPlaylistTracks(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	first := queueTrack(t, p, "track-a", 180)
	second := queueTrack(t, p, "track-b", 240)
	if first.Position != 1 || first.Duration != 180 || first.Played != 0 || first.Active || first.Generation != 1 {
		t.Fatalf("Queue(track-a) = %+v, want the first idle track of generation one", first)
	}
	if second.Position != 2 || second.Duration != 240 || second.Active {
		t.Fatalf("Queue(track-b) = %+v, want the second idle track", second)
	}
	list := p.ListTracks()
	if len(list) != 2 || list[0].TrackID != "track-a" || list[1].TrackID != "track-b" {
		t.Fatalf("ListTracks = %+v, want track-a before track-b", list)
	}
	if stats := p.Stats(); stats.Queued != 2 || stats.Tracks != 2 {
		t.Fatalf("Stats = %+v, want two queued tracks", stats)
	}
}

func TestQueueRejectsDuplicateAndBadDuration(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	if _, err := p.Queue("track-a", 180); !errors.Is(err, impl.ErrTrackExists) {
		t.Fatalf("duplicate track = %v, want ErrTrackExists", err)
	}
	if _, err := p.Queue("", 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty track identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.Queue("track-b", 0); !errors.Is(err, impl.ErrDurationRange) {
		t.Fatalf("zero duration = %v, want ErrDurationRange", err)
	}
	if _, err := p.Queue("track-b", 601); !errors.Is(err, impl.ErrDurationRange) {
		t.Fatalf("duration over the policy range = %v, want ErrDurationRange", err)
	}
	if list := p.ListTracks(); len(list) != 1 {
		t.Fatalf("ListTracks after rejected tracks = %+v, want one track", list)
	}
	if stats := p.Stats(); stats.Rejected != 4 || stats.Queued != 1 {
		t.Fatalf("Stats = %+v, want four rejections and one queued track", stats)
	}
}

func TestAdmitIssuesPlayLeaseForTrack(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	lease := startLease(t, p, "track-a", 100)
	if lease.LeaseID == "" || lease.TrackID != "track-a" || lease.Position != 1 {
		t.Fatalf("Admit = %+v, want a lease on the first track", lease)
	}
	if lease.Duration != 180 || lease.Consumed != 0 || lease.ExpiresAt != 280 {
		t.Fatalf("Admit = %+v, want a fresh lease expiring at 280", lease)
	}
	if lease.Generation != 1 || lease.Settled {
		t.Fatalf("Admit = %+v, want a live lease at generation one", lease)
	}
	track, ok := p.TrackInfo("track-a")
	if !ok || !track.Active || track.Leases != 1 || track.Played != 0 {
		t.Fatalf("TrackInfo = %+v/%v, want the track holding one lease", track, ok)
	}
	if stats := p.Stats(); stats.Admitted != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsSecondLeaseOnSameTrack(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	startLease(t, p, "track-a", 0)
	if _, err := p.Admit("track-a", 10); !errors.Is(err, impl.ErrLeaseHeld) {
		t.Fatalf("second lease on the same track = %v, want ErrLeaseHeld", err)
	}
	if _, err := p.Admit("ghost", 10); !errors.Is(err, impl.ErrTrackMissing) {
		t.Fatalf("lease on an unknown track = %v, want ErrTrackMissing", err)
	}
	if track, ok := p.TrackInfo("track-a"); !ok || track.Leases != 1 || !track.Active {
		t.Fatalf("TrackInfo = %+v/%v, want one live lease after retries", track, ok)
	}
	if stats := p.Stats(); stats.Rejected != 2 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want two rejections and one admission", stats)
	}
}

func TestSettleChargesPlayedDuration(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	lease := startLease(t, p, "track-a", 0)
	first, err := p.Settle(lease.LeaseID, 60)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 60 || first.Remaining != 120 || first.Lease.Settled {
		t.Fatalf("Settle = %+v, want sixty played and one hundred twenty left", first)
	}
	if first.Compared <= 0 || first.Compared > 16 {
		t.Fatalf("Settle compared %d records, want 1..16", first.Compared)
	}
	if track, ok := p.TrackInfo("track-a"); !ok || track.Played != 60 || !track.Active {
		t.Fatalf("TrackInfo = %+v/%v, want sixty played and the lease still held", track, ok)
	}
	second, err := p.Settle(lease.LeaseID, 120)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Settled || second.Lease.Consumed != 180 {
		t.Fatalf("second Settle = %+v, want the lease fully settled", second)
	}
	if track, ok := p.TrackInfo("track-a"); !ok || track.Played != 180 || track.Active || track.Leases != 0 {
		t.Fatalf("TrackInfo = %+v/%v, want the track idle after settlement", track, ok)
	}
	if stats := p.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled lease and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	lease := startLease(t, p, "track-a", 0)
	if _, err := p.Settle(lease.LeaseID, 181); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the track duration = %v, want ErrOverdraft", err)
	}
	if _, err := p.Settle("ghost#1", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := p.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := p.Settle(lease.LeaseID, 180); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := p.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if track, ok := p.TrackInfo("track-a"); !ok || track.Played != 180 {
		t.Fatalf("TrackInfo = %+v/%v, want one hundred eighty played after rejected retries", track, ok)
	}
}

func TestExpireReturnsDurationAndAdvances(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 100)
	queueTrack(t, p, "track-b", 200)
	queueTrack(t, p, "track-c", 150)
	startLease(t, p, "track-a", 0)
	report := p.Expire(100)
	if report.Now != 100 || report.Tracks != 1 || report.Leases != 1 || report.Released != 100 {
		t.Fatalf("Expire = %+v, want one expired lease returning one hundred", report)
	}
	if report.Next != "track-b" || report.Handoff == "" || report.Generation != 1 {
		t.Fatalf("Expire = %+v, want playback handed to track-b", report)
	}
	if track, ok := p.TrackInfo("track-a"); !ok || track.Active || track.Played != 0 {
		t.Fatalf("TrackInfo(track-a) = %+v/%v, want the expired track idle", track, ok)
	}
	if track, ok := p.TrackInfo("track-b"); !ok || !track.Active || track.Leases != 1 {
		t.Fatalf("TrackInfo(track-b) = %+v/%v, want the handoff lease", track, ok)
	}
	handoff, ok := p.LeaseInfo(report.Handoff)
	if !ok || handoff.TrackID != "track-b" || handoff.ExpiresAt != 300 || handoff.Consumed != 0 {
		t.Fatalf("LeaseInfo(handoff) = %+v/%v, want a fresh track-b lease expiring at 300", handoff, ok)
	}
	if idle := p.Expire(50); idle.Tracks != 0 || idle.Leases != 0 || idle.Released != 0 {
		t.Fatalf("Expire before any deadline = %+v, want an empty sweep", idle)
	}
}

func TestRotateDropsOldGenerationLeases(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 100)
	lease := startLease(t, p, "track-a", 0)
	if _, err := p.Settle(lease.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	report := p.Rotate(120)
	if report.Generation != 2 || report.Tracks != 1 || report.Leases != 1 || report.Released != 60 {
		t.Fatalf("Rotate = %+v, want generation two and sixty released", report)
	}
	if p.Generation() != 2 {
		t.Fatalf("Generation = %d, want 2", p.Generation())
	}
	if _, err := p.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if track, ok := p.TrackInfo("track-a"); !ok || track.Active || track.Played != 0 || track.Generation != 2 {
		t.Fatalf("TrackInfo = %+v/%v, want the track idle again at generation two", track, ok)
	}
	fresh := startLease(t, p, "track-a", 130)
	if fresh.Generation != 2 || fresh.ExpiresAt != 230 {
		t.Fatalf("Admit after rotation = %+v, want a generation two lease expiring at 230", fresh)
	}
}

func TestFreezeThawStopsTrackChange(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	queueTrack(t, p, "track-b", 200)
	lease := startLease(t, p, "track-a", 0)
	frozen, err := p.FreezeState("pause-menu")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "pause-menu" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen playlist at generation one", frozen)
	}
	if frozen.Leases != 1 || frozen.Tracks != 2 {
		t.Fatalf("FreezeState = %+v, want one lease and two tracks preserved", frozen)
	}
	if _, err := p.Admit("track-b", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen playlist = %v, want ErrFrozen", err)
	}
	if _, err := p.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen playlist = %v, want ErrFrozen", err)
	}
	if _, err := p.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := p.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running playlist at generation one", thawed)
	}
	if _, err := p.Settle(lease.LeaseID, 40); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if track, ok := p.TrackInfo("track-a"); !ok || track.Played != 40 || !track.Active {
		t.Fatalf("TrackInfo = %+v/%v, want forty played after thaw", track, ok)
	}
	if _, err := p.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := p.Stats(); stats.Frozen != 1 || stats.Thawed != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

func TestSnapshotRestoreKeepsPlaybackPosition(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	queueTrack(t, p, "track-b", 200)
	lease := startLease(t, p, "track-a", 10)
	if _, err := p.Settle(lease.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	startLease(t, p, "track-b", 20)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewPlaylistLease(impl.PlaylistPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	trackA, ok := target.TrackInfo("track-a")
	if !ok || trackA.Played != 40 || !trackA.Active || trackA.Duration != 180 {
		t.Fatalf("TrackInfo(track-a) after restore = %+v/%v, want forty played", trackA, ok)
	}
	stored, ok := target.LeaseInfo(lease.LeaseID)
	if !ok || stored.Consumed != 40 || stored.Settled {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want a live lease with forty consumed", stored, ok)
	}
	if trackB, ok := target.TrackInfo("track-b"); !ok || !trackB.Active {
		t.Fatalf("TrackInfo(track-b) after restore = %+v/%v, want the live lease preserved", trackB, ok)
	}
	if _, err := target.Settle(lease.LeaseID, 140); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if trackA, ok := target.TrackInfo("track-a"); !ok || trackA.Played != 180 {
		t.Fatalf("TrackInfo after restoring settlement = %+v/%v, want one hundred eighty played", trackA, ok)
	}
}

func TestSnapshotRejectsBadPayloadAtomically(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	lease := startLease(t, p, "track-a", 0)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewPlaylistLease(playlistPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-playlist"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if track, ok := target.TrackInfo("track-a"); !ok || !track.Active {
			t.Fatalf("TrackInfo after rejected payload %d = %+v/%v, want the live track", i, track, ok)
		}
		if restored, ok := target.LeaseInfo(lease.LeaseID); !ok || restored.Settled {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

func TestHandoffRenewAndReleaseLease(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	queueTrack(t, p, "track-a", 180)
	queueTrack(t, p, "track-b", 240)
	lease := startLease(t, p, "track-a", 0)
	if _, err := p.Settle(lease.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	next, err := p.Handoff(lease.LeaseID, 50)
	if err != nil {
		t.Fatalf("Handoff: %v", err)
	}
	if next.TrackID != "track-b" || next.Position != 2 || next.Duration != 240 || next.ExpiresAt != 290 {
		t.Fatalf("Handoff = %+v, want a track-b lease expiring at 290", next)
	}
	old, ok := p.LeaseInfo(lease.LeaseID)
	if !ok || !old.Settled {
		t.Fatalf("LeaseInfo(previous) = %+v/%v, want the old lease settled by the handoff", old, ok)
	}
	if track, ok := p.TrackInfo("track-a"); !ok || track.Active || track.Played != 180 {
		t.Fatalf("TrackInfo(track-a) = %+v/%v, want the fully played track idle", track, ok)
	}
	renewed, err := p.RenewLease(next.LeaseID, 60)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.ExpiresAt != 530 {
		t.Fatalf("RenewLease = %+v, want the deadline moved to 530", renewed)
	}
	if _, err := p.RenewLease(next.LeaseID, 1000); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal after the deadline = %v, want ErrDeadlineRange", err)
	}
	released, err := p.ReleaseLease(next.LeaseID)
	if err != nil {
		t.Fatalf("ReleaseLease: %v", err)
	}
	if !released.Settled || released.Consumed != 240 {
		t.Fatalf("ReleaseLease = %+v, want the lease settled with the full duration", released)
	}
	if track, ok := p.TrackInfo("track-b"); !ok || track.Active || track.Leases != 0 {
		t.Fatalf("TrackInfo(track-b) = %+v/%v, want the released track idle", track, ok)
	}
	if _, err := p.ReleaseLease(next.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("repeated release = %v, want ErrLeaseMissing", err)
	}
}

func TestConcurrentDistinctTracksAdmitIndependently(t *testing.T) {
	p := impl.NewPlaylistLease(playlistPolicy())
	const writers = 8
	for i := 0; i < writers; i++ {
		queueTrack(t, p, fmt.Sprintf("track-%02d", i), 60)
	}
	errs := make([]error, writers)
	done := make(chan struct{})
	for i := 0; i < writers; i++ {
		go func(n int) {
			defer func() { done <- struct{}{} }()
			_, errs[n] = p.Admit(fmt.Sprintf("track-%02d", n), 0)
		}(i)
	}
	for i := 0; i < writers; i++ {
		<-done
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	list := p.ListTracks()
	if len(list) != writers {
		t.Fatalf("ListTracks = %+v, want %d tracks", list, writers)
	}
	for i, track := range list {
		if !track.Active {
			t.Fatalf("track %d = %+v, want an active lease", i, track)
		}
	}
	if stats := p.Stats(); stats.Admitted != int64(writers) || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want %d admissions and no rejections", stats, writers)
	}
}

func TestWidePlaylistMeetsLatencyAndMemoryBudget(t *testing.T) {
	const (
		maxCompare = 16
		probes     = 2000
	)
	for _, total := range []int{50000, 100000} {
		policy := impl.PlaylistPolicy{
			MaxTracks:   total,
			MaxLeases:   total,
			MaxPerTrack: 1,
			MaxDuration: 1 << 20,
			MaxCompare:  maxCompare,
		}
		p := impl.NewPlaylistLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			trackID := fmt.Sprintf("track-%07d", i)
			if _, err := p.Queue(trackID, 1000); err != nil {
				t.Fatalf("%d tracks: Queue(%q): %v", total, trackID, err)
			}
			if _, err := p.Admit(trackID, 0); err != nil {
				t.Fatalf("%d tracks: Admit(%q): %v", total, trackID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 40<<20 {
			t.Fatalf("%d tracks use %d bytes, want at most 40 MiB", total, used)
		}

		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			leaseID := fmt.Sprintf("track-%07d#1", i%total)
			start := time.Now()
			view, err := p.Settle(leaseID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tracks: Settle(%q): %v", total, leaseID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tracks: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 240*time.Microsecond {
			t.Fatalf("%d tracks p99 settle = %v, want at most 240us", total, p99)
		}
		if stats := p.Stats(); stats.Leases != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tracks: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
