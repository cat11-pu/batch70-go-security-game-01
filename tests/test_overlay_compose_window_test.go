package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-game-overlay-compose-window"
)

func composePolicy() impl.ComposePolicy {
	return impl.ComposePolicy{
		MaxScenes:   8,
		MaxTickets:  16,
		MaxLayers:   8,
		MaxOrder:    100,
		MaxFrame:    600,
		FrameBudget: 4000,
		MaxCompares: 64,
	}
}

func admitLayer(t *testing.T, w *impl.OverlayComposeWindow, sceneID, layerID string, order, bytes int, deadline uint64) impl.LayerTicket {
	t.Helper()
	ticket, err := w.Admit(sceneID, layerID, order, bytes, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", sceneID, layerID, order, bytes, deadline, err)
	}
	return ticket
}

// Admission scenarios: a layer reserves bytes on its scene, duplicate orders
// and out-of-range requests are rejected, and a stack keeps ascending order.
func TestApplyPolicyReplacesComposeBounds(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	next := impl.ComposePolicy{
		MaxScenes:   12,
		MaxTickets:  24,
		MaxLayers:   10,
		MaxOrder:    150,
		MaxFrame:    900,
		FrameBudget: 6000,
		MaxCompares: 96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	cases := []impl.ComposePolicy{
		{MaxScenes: 0, MaxTickets: 16, MaxLayers: 8, MaxOrder: 100, MaxFrame: 600, FrameBudget: 4000, MaxCompares: 64},
		{MaxScenes: 8, MaxTickets: 0, MaxLayers: 8, MaxOrder: 100, MaxFrame: 600, FrameBudget: 4000, MaxCompares: 64},
		{MaxScenes: 8, MaxTickets: 16, MaxLayers: 0, MaxOrder: 100, MaxFrame: 600, FrameBudget: 4000, MaxCompares: 64},
		{MaxScenes: 8, MaxTickets: 16, MaxLayers: 8, MaxOrder: 0, MaxFrame: 600, FrameBudget: 4000, MaxCompares: 64},
		{MaxScenes: 8, MaxTickets: 16, MaxLayers: 8, MaxOrder: 100, MaxFrame: 0, FrameBudget: 4000, MaxCompares: 64},
		{MaxScenes: 8, MaxTickets: 16, MaxLayers: 8, MaxOrder: 100, MaxFrame: 600, FrameBudget: 0, MaxCompares: 64},
		{MaxScenes: 8, MaxTickets: 16, MaxLayers: 8, MaxOrder: 100, MaxFrame: 600, FrameBudget: 4000, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != composePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitReservesLayerInSceneWindow(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	ticket := admitLayer(t, w, "hud", "crosshair", 10, 100, 60)
	if ticket.TicketID == "" || ticket.SceneID != "hud" || ticket.LayerID != "crosshair" || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live layer ticket at generation one", ticket)
	}
	if ticket.Order != 10 || ticket.Bytes != 100 || ticket.Deadline != 60 {
		t.Fatalf("Admit = %+v, want the requested order, bytes and deadline", ticket)
	}
	scene, ok := w.SceneInfo("hud")
	if !ok || scene.Layers != 0 || scene.Bytes != 100 || scene.Frame != 0 || scene.Frozen {
		t.Fatalf("SceneInfo = %+v/%v, want reserved bytes and no composited layer yet", scene, ok)
	}
	budget := w.Budget()
	if budget.Limit != 4000 || budget.Used != 100 || budget.Remaining != 3900 || budget.Layers != 0 {
		t.Fatalf("Budget = %+v, want one hundred bytes reserved", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Scenes != 1 {
		t.Fatalf("Stats = %+v, want one admitted layer", stats)
	}
}

func TestAdmitRejectsDuplicateLayerAndBadOrder(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	admitLayer(t, w, "hud", "crosshair", 10, 100, 60)
	if _, err := w.Admit("hud", "crosshair", 20, 50, 60); !errors.Is(err, impl.ErrLayerExists) {
		t.Fatalf("duplicate layer = %v, want ErrLayerExists", err)
	}
	if _, err := w.Admit("hud", "border", -1, 50, 60); !errors.Is(err, impl.ErrOrderRange) {
		t.Fatalf("negative order = %v, want ErrOrderRange", err)
	}
	if _, err := w.Admit("hud", "border", 101, 50, 60); !errors.Is(err, impl.ErrOrderRange) {
		t.Fatalf("order over the policy range = %v, want ErrOrderRange", err)
	}
	if _, err := w.Admit("hud", "border", 20, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero layer bytes = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("hud", "border", 20, 50, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.Admit("hud", "border", 20, 50, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline over the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.Admit("", "border", 20, 50, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty scene identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("hud", "", 20, 50, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty layer identifier = %v, want ErrInvalidArgument", err)
	}
	if scene, ok := w.SceneInfo("hud"); !ok || scene.Bytes != 100 {
		t.Fatalf("SceneInfo after rejected layers = %+v/%v, want the single live layer", scene, ok)
	}
	if stats := w.Stats(); stats.Rejected != 8 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want eight rejections and one admission", stats)
	}
}

func TestAdmitStackRespectsSceneCeiling(t *testing.T) {
	policy := composePolicy()
	policy.MaxLayers = 3
	w := impl.NewOverlayComposeWindow(policy)
	stack, err := w.AdmitStack("menu", 3, 5, 40, 90)
	if err != nil {
		t.Fatalf("AdmitStack: %v", err)
	}
	if len(stack) != 3 {
		t.Fatalf("AdmitStack returned %d tickets, want 3", len(stack))
	}
	for i, ticket := range stack {
		if ticket.Order != 5+i || ticket.SceneID != "menu" || ticket.Bytes != 40 {
			t.Fatalf("stack ticket %d = %+v, want ascending orders", i, ticket)
		}
	}
	if _, err := w.AdmitStack("menu", 1, 8, 40, 90); !errors.Is(err, impl.ErrLayerCap) {
		t.Fatalf("stack over the scene ceiling = %v, want ErrLayerCap", err)
	}
	if _, err := w.AdmitStack("menu", 0, 9, 40, 90); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty stack = %v, want ErrInvalidArgument", err)
	}
	if scene, ok := w.SceneInfo("menu"); !ok || scene.Bytes != 120 {
		t.Fatalf("SceneInfo = %+v/%v, want three reserved layers", scene, ok)
	}
}

// Composition scenarios: layers land in ascending order, a ticket settles
// once, and old-generation tickets stay rejected.
func TestSettleComposesLayersInOrder(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	top := admitLayer(t, w, "hud", "top", 30, 50, 90)
	bg := admitLayer(t, w, "hud", "bg", 10, 70, 90)
	first, err := w.Settle(top.TicketID)
	if err != nil {
		t.Fatalf("Settle top: %v", err)
	}
	if first.Frame != 1 || first.Layers != 1 || first.LayerID != "top" || first.Bytes != 50 {
		t.Fatalf("Settle top = %+v, want the first composited frame with one layer", first)
	}
	second, err := w.Settle(bg.TicketID)
	if err != nil {
		t.Fatalf("Settle bg: %v", err)
	}
	if second.Frame != 2 || second.Layers != 2 || second.Bytes != 120 || second.Digest == 0 {
		t.Fatalf("Settle bg = %+v, want two layers and a frame digest", second)
	}
	if second.Compared <= 0 || second.Compared > 64 {
		t.Fatalf("Settle compared %d layers, want 1..64", second.Compared)
	}
	frame, ok := w.Frame("hud")
	if !ok || len(frame.Layers) != 2 {
		t.Fatalf("Frame = %+v/%v, want two composited layers", frame, ok)
	}
	if frame.Layers[0].LayerID != "bg" || frame.Layers[1].LayerID != "top" {
		t.Fatalf("Frame layers = %+v, want ascending order bg then top", frame.Layers)
	}
	if budget := w.Budget(); budget.Used != 120 {
		t.Fatalf("Budget = %+v, want the reserved bytes unchanged by composition", budget)
	}
	if stats := w.Stats(); stats.Settled != 2 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want two settlements and non-zero comparisons", stats)
	}
}

func TestSettleRejectsReplayAndStaleTicket(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	ticket := admitLayer(t, w, "hud", "crosshair", 10, 40, 90)
	if _, err := w.Settle("ghost#1"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID); err != nil {
		t.Fatalf("first settlement: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Rotate(120); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
}

// Expiry and rotation scenarios: pending layers leave the window with their
// bytes, and a rotation flushes the previous generation.
func TestExpireReleasesPendingLayers(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	short := admitLayer(t, w, "short", "flash", 10, 30, 40)
	admitLayer(t, w, "long", "banner", 20, 70, 90)
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Released != 30 || view.Layers != 1 {
		t.Fatalf("Expire = %+v, want one pending layer and thirty bytes released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo still reports the expired ticket")
	}
	if scene, ok := w.SceneInfo("short"); ok || scene.Closed {
		t.Fatalf("SceneInfo(short) = %+v/%v, want the empty scene folded away", scene, ok)
	}
	if budget := w.Budget(); budget.Used != 70 || budget.Remaining != 3930 {
		t.Fatalf("Budget = %+v, want the expired bytes back", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired layer", stats)
	}
}

func TestRotateDropsScenesAndTickets(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	ticket := admitLayer(t, w, "hud", "crosshair", 10, 90, 60)
	if _, err := w.Settle(ticket.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 90 || view.Scenes != 1 {
		t.Fatalf("Rotate = %+v, want generation two and one scene released", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, ok := w.SceneInfo("hud"); ok {
		t.Fatalf("SceneInfo still reports the previous generation scene")
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 4000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := admitLayer(t, w, "hud", "crosshair", 10, 50, 60)
	if fresh.Generation != 2 || fresh.Settled {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawKeepsLastFrame(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	first := admitLayer(t, w, "hud", "crosshair", 10, 40, 90)
	if _, err := w.Settle(first.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	pending := admitLayer(t, w, "hud", "border", 20, 30, 90)
	frozen, err := w.FreezeState("hud", "pause-menu")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "pause-menu" || frozen.Frame != 1 || frozen.Layers != 1 {
		t.Fatalf("FreezeState = %+v, want the last frame kept at freeze time", frozen)
	}
	if !w.Frozen("hud") {
		t.Fatalf("Frozen(%q) = false, want true", "hud")
	}
	if _, err := w.Settle(pending.TicketID); !errors.Is(err, impl.ErrSceneFrozen) {
		t.Fatalf("settlement on a frozen scene = %v, want ErrSceneFrozen", err)
	}
	if _, err := w.Admit("hud", "vignette", 30, 20, 90); !errors.Is(err, impl.ErrSceneFrozen) {
		t.Fatalf("layer on a frozen scene = %v, want ErrSceneFrozen", err)
	}
	if _, err := w.FreezeState("hud", "again"); !errors.Is(err, impl.ErrSceneFrozen) {
		t.Fatalf("second freeze = %v, want ErrSceneFrozen", err)
	}
	if frame, ok := w.Frame("hud"); !ok || frame.Frame != 1 || len(frame.Layers) != 1 {
		t.Fatalf("Frame = %+v/%v, want the last frame during the freeze", frame, ok)
	}
	thawed, err := w.ThawState("hud", "resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running scene", thawed)
	}
	if _, err := w.Settle(pending.TicketID); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := w.ThawState("hud", "resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsComposeState(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	first := admitLayer(t, w, "hud", "bg", 10, 60, 90)
	second := admitLayer(t, w, "hud", "crosshair", 20, 40, 90)
	if _, err := w.Settle(first.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	target := impl.NewOverlayComposeWindow(impl.ComposePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen("hud") {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen("hud"))
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 3900 || budget.Limit != 4000 {
		t.Fatalf("Budget after restore = %+v, want one hundred bytes reserved", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || !ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the settled ticket", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	frame, ok := target.Frame("hud")
	if !ok || len(frame.Layers) != 2 || frame.Frame != 2 {
		t.Fatalf("Frame after restore = %+v/%v, want the composited stack continued", frame, ok)
	}
}

func TestSnapshotRestoreRejectsBadPayload(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	ticket := admitLayer(t, w, "hud", "crosshair", 10, 60, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewOverlayComposeWindow(composePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-compose-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 60 || budget.Scenes != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Query scenarios: pending tickets, composited layers and the frame digest
// follow the last settlement.
func TestLayersAndPendingQueries(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	first := admitLayer(t, w, "hud", "bg", 10, 20, 90)
	second := admitLayer(t, w, "hud", "border", 20, 30, 90)
	pending, err := w.Pending("hud")
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("Pending returned %d tickets, want 2", len(pending))
	}
	if _, ok := w.LayerInfo("hud", "bg"); ok {
		t.Fatalf("LayerInfo reports a layer before composition")
	}
	if _, err := w.Settle(first.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if layer, ok := w.LayerInfo("hud", "bg"); !ok || layer.Order != 10 || !layer.Composite {
		t.Fatalf("LayerInfo = %+v/%v, want the composited bg layer", layer, ok)
	}
	layers, err := w.Layers("hud")
	if err != nil {
		t.Fatalf("Layers: %v", err)
	}
	if len(layers) != 1 || layers[0].LayerID != "bg" {
		t.Fatalf("Layers = %+v, want one composited layer", layers)
	}
	if digest, ok := w.FrameDigest("hud"); !ok || digest == 0 {
		t.Fatalf("FrameDigest = %d/%v, want a non-zero digest", digest, ok)
	}
	if _, err := w.Settle(second.TicketID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	compared, ceiling := w.CompareBudget()
	if compared <= 0 || compared > 64 || ceiling != 64 {
		t.Fatalf("CompareBudget = %d/%d, want 1..64 over a ceiling of 64", compared, ceiling)
	}
}

// Concurrency scenarios use different scene keys and different tickets; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctScenesComposeIndependently(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("scene-%02d", n), "bg", 0, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if scenes := w.ListScenes(); len(scenes) != writers {
		t.Fatalf("ListScenes = %+v, want %d scenes", scenes, writers)
	}
	if budget := w.Budget(); budget.Used != writers*10 || budget.Scenes != writers {
		t.Fatalf("Budget = %+v, want %d bytes over %d scenes", budget, writers*10, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	w := impl.NewOverlayComposeWindow(composePolicy())
	stack, err := w.AdmitStack("hud", 8, 1, 10, 90)
	if err != nil {
		t.Fatalf("AdmitStack: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(stack))
	for i, ticket := range stack {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = w.Settle(ticketID)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("compositor %d: Settle: %v", i, err)
		}
	}
	if stats := w.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled layers", stats)
	}
	frame, ok := w.Frame("hud")
	if !ok || len(frame.Layers) != 8 {
		t.Fatalf("Frame = %+v/%v, want eight composited layers", frame, ok)
	}
	for i, layer := range frame.Layers {
		if layer.Order != i+1 {
			t.Fatalf("frame layer %d = %+v, want ascending order", i, layer)
		}
	}
}
