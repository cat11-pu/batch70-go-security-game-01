package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-vpn-session-gate"
)

func vpnPolicy() impl.VPNSessionPolicy {
	return impl.VPNSessionPolicy{
		MaxSessions:         8,
		MaxRoutes:           16,
		MaxRoutesPerSession: 2,
		RouteBudget:         1000,
		MaxPriority:         10,
		MaxQuota:            200,
		MaxDeadline:         600,
		MaxAge:              120,
		MaxCompares:         20,
	}
}

func admitRoute(t *testing.T, g *impl.VPNSessionGate, sessionID, tunnelID string, priority, quota, deadline int) impl.RouteView {
	t.Helper()
	route, err := g.Admit(sessionID, tunnelID, priority, quota, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", sessionID, tunnelID, priority, quota, deadline, err)
	}
	return route
}

// Admission scenarios: a session is bound to one tunnel, group limits stay
// enforced and range checks leave no residue.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	next := impl.VPNSessionPolicy{
		MaxSessions:         12,
		MaxRoutes:           24,
		MaxRoutesPerSession: 3,
		RouteBudget:         1500,
		MaxPriority:         12,
		MaxQuota:            300,
		MaxDeadline:         900,
		MaxAge:              180,
		MaxCompares:         28,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.VPNSessionPolicy{
		{MaxSessions: 0, MaxRoutes: 24, MaxRoutesPerSession: 3, RouteBudget: 1500, MaxPriority: 12, MaxQuota: 300, MaxDeadline: 900, MaxAge: 180, MaxCompares: 28},
		{MaxSessions: 12, MaxRoutes: 0, MaxRoutesPerSession: 3, RouteBudget: 1500, MaxPriority: 12, MaxQuota: 300, MaxDeadline: 900, MaxAge: 180, MaxCompares: 28},
		{MaxSessions: 12, MaxRoutes: 24, MaxRoutesPerSession: 0, RouteBudget: 1500, MaxPriority: 12, MaxQuota: 300, MaxDeadline: 900, MaxAge: 180, MaxCompares: 28},
		{MaxSessions: 12, MaxRoutes: 24, MaxRoutesPerSession: 3, RouteBudget: 0, MaxPriority: 12, MaxQuota: 300, MaxDeadline: 900, MaxAge: 180, MaxCompares: 28},
		{MaxSessions: 12, MaxRoutes: 24, MaxRoutesPerSession: 3, RouteBudget: 1500, MaxPriority: 0, MaxQuota: 300, MaxDeadline: 900, MaxAge: 180, MaxCompares: 28},
		{MaxSessions: 12, MaxRoutes: 24, MaxRoutesPerSession: 3, RouteBudget: 1500, MaxPriority: 12, MaxQuota: 0, MaxDeadline: 900, MaxAge: 180, MaxCompares: 28},
		{MaxSessions: 12, MaxRoutes: 24, MaxRoutesPerSession: 3, RouteBudget: 1500, MaxPriority: 12, MaxQuota: 300, MaxDeadline: 0, MaxAge: 180, MaxCompares: 28},
		{MaxSessions: 12, MaxRoutes: 24, MaxRoutesPerSession: 3, RouteBudget: 1500, MaxPriority: 12, MaxQuota: 300, MaxDeadline: 900, MaxAge: 0, MaxCompares: 28},
		{MaxSessions: 12, MaxRoutes: 24, MaxRoutesPerSession: 3, RouteBudget: 1500, MaxPriority: 12, MaxQuota: 300, MaxDeadline: 900, MaxAge: 180, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitOpensRouteTicket(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	route := admitRoute(t, g, "sess-alpha", "tunnel-a", 5, 40, 90)
	if route.RouteID == "" || route.SessionID != "sess-alpha" || route.TunnelID != "tunnel-a" || route.Priority != 5 {
		t.Fatalf("Admit = %+v, want a ticket bound to sess-alpha in tunnel-a", route)
	}
	if route.Quota != 40 || route.Forwarded != 0 || route.Deadline != 90 || route.Generation != 1 || route.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one route", route)
	}
	session, ok := g.SessionInfo("sess-alpha")
	if !ok || session.TunnelID != "tunnel-a" || session.Priority != 5 || session.Routes != 1 || session.Heartbeat != 0 || session.Deadline != 90 || session.Forwarded != 0 || session.Generation != 1 {
		t.Fatalf("SessionInfo = %+v/%v, want one live session", session, ok)
	}
	if budget := g.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Sessions != 1 || budget.Routes != 1 {
		t.Fatalf("Budget = %+v, want an untouched route budget", budget)
	}
	if window := g.WindowInfo(); window.Generation != 1 || window.Sessions != 1 || window.Routes != 1 || window.Admitted != 1 || window.Settled != 0 || window.Heartbeats != 0 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live session in a clean window", window)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Sessions != 1 || stats.Routes != 1 {
		t.Fatalf("Stats = %+v, want one admitted session", stats)
	}
}

func TestAdmitRejectsRouteCeilingAndBadRanges(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	admitRoute(t, g, "sess-a", "tunnel-a", 5, 40, 60)
	if _, err := g.Admit("sess-a", "tunnel-b", 5, 40, 60); !errors.Is(err, impl.ErrTunnelMismatch) {
		t.Fatalf("session on another tunnel = %v, want ErrTunnelMismatch", err)
	}
	if _, err := g.Admit("sess-a", "tunnel-a", 6, 40, 60); !errors.Is(err, impl.ErrPriorityMismatch) {
		t.Fatalf("session on another priority = %v, want ErrPriorityMismatch", err)
	}
	admitRoute(t, g, "sess-a", "tunnel-a", 5, 30, 60)
	if _, err := g.Admit("sess-a", "tunnel-a", 5, 20, 60); !errors.Is(err, impl.ErrRouteCap) {
		t.Fatalf("third route on the same session = %v, want ErrRouteCap", err)
	}
	cases := []struct {
		sessionID string
		tunnelID  string
		priority  int
		quota     int
		deadline  int
		want      error
	}{
		{"", "tunnel-a", 5, 40, 60, impl.ErrInvalidArgument},
		{"sess-b", "", 5, 40, 60, impl.ErrInvalidArgument},
		{"sess-b", "tunnel-a", -1, 40, 60, impl.ErrPriorityRange},
		{"sess-b", "tunnel-a", 11, 40, 60, impl.ErrPriorityRange},
		{"sess-b", "tunnel-a", 5, 0, 60, impl.ErrInvalidArgument},
		{"sess-b", "tunnel-a", 5, -1, 60, impl.ErrQuotaRange},
		{"sess-b", "tunnel-a", 5, 201, 60, impl.ErrQuotaRange},
		{"sess-b", "tunnel-a", 5, 40, 0, impl.ErrDeadlineRange},
		{"sess-b", "tunnel-a", 5, 40, 601, impl.ErrDeadlineRange},
	}
	for i, c := range cases {
		if _, err := g.Admit(c.sessionID, c.tunnelID, c.priority, c.quota, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d) = %v, want %v", i, c.sessionID, c.tunnelID, c.priority, c.quota, c.deadline, err, c.want)
		}
	}
	if _, ok := g.SessionInfo("sess-b"); ok {
		t.Fatalf("SessionInfo(sess-b) reported a session after every rejection")
	}
	if stats := g.Stats(); stats.Rejected != 12 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want eleven rejections and two admissions", stats)
	}

	sessionTight := vpnPolicy()
	sessionTight.MaxSessions = 1
	sessionTight.MaxRoutes = 2
	sessionTight.MaxRoutesPerSession = 1
	one := impl.NewVPNSessionGate(sessionTight)
	admitRoute(t, one, "sess-only", "tunnel-a", 5, 10, 60)
	if _, err := one.Admit("sess-other", "tunnel-a", 5, 10, 60); !errors.Is(err, impl.ErrSessionCap) {
		t.Fatalf("admission past the session ceiling = %v, want ErrSessionCap", err)
	}
	routeTight := vpnPolicy()
	routeTight.MaxSessions = 2
	routeTight.MaxRoutes = 1
	routeTight.MaxRoutesPerSession = 1
	two := impl.NewVPNSessionGate(routeTight)
	admitRoute(t, two, "sess-a", "tunnel-a", 5, 10, 60)
	if _, err := two.Admit("sess-b", "tunnel-a", 5, 10, 60); !errors.Is(err, impl.ErrRouteCap) {
		t.Fatalf("admission past the route ceiling = %v, want ErrRouteCap", err)
	}
}

// Settlement scenarios charge forwarding quota to the shared budget and keep
// the per-route remainder.
func TestSettleChargesRouteBudget(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	route := admitRoute(t, g, "sess-impact", "tunnel-a", 5, 100, 90)
	first, err := g.Settle(route.RouteID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Forwarded != 40 || first.Remaining != 60 || first.Route.Forwarded != 40 || first.Route.Settled {
		t.Fatalf("Settle = %+v, want forty forwarded and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 20 {
		t.Fatalf("Settle compared %d records, want 1..20", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	if session, ok := g.SessionInfo("sess-impact"); !ok || session.Forwarded != 40 || session.Routes != 1 {
		t.Fatalf("SessionInfo = %+v/%v, want forty forwarded on one route", session, ok)
	}
	second, err := g.Settle(route.RouteID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Route.Settled || second.Route.Forwarded != 100 {
		t.Fatalf("second Settle = %+v, want the route settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled route and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftReplayAndOverBudget(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	route := admitRoute(t, g, "sess-recoil", "tunnel-a", 5, 50, 60)
	if _, err := g.Settle(route.RouteID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the route quota = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost#1", 10); !errors.Is(err, impl.ErrRouteMissing) {
		t.Fatalf("settlement of an unknown route = %v, want ErrRouteMissing", err)
	}
	if _, err := g.Settle(route.RouteID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(route.RouteID, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(route.RouteID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(route.RouteID, 10); !errors.Is(err, impl.ErrRouteSettled) {
		t.Fatalf("replayed settlement = %v, want ErrRouteSettled", err)
	}
	if budget := g.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	policy := vpnPolicy()
	policy.RouteBudget = 30
	tight := impl.NewVPNSessionGate(policy)
	small := admitRoute(t, tight, "sess-tight", "tunnel-a", 5, 50, 60)
	if _, err := tight.Settle(small.RouteID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := tight.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := tight.Settle(small.RouteID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := tight.Settle(small.RouteID, 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
}

// Window scenarios expire idle sessions, rotate the generation and resume from
// an opaque snapshot.
func TestExpireDropsIdleSessions(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	short := admitRoute(t, g, "sess-a", "tunnel-a", 5, 30, 40)
	long := admitRoute(t, g, "sess-a", "tunnel-a", 5, 70, 90)
	other := admitRoute(t, g, "sess-b", "tunnel-b", 4, 50, 30)
	view, err := g.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Sessions != 1 || view.Routes != 2 || view.Released != 80 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two routes and eighty quota released", view)
	}
	if _, ok := g.SessionInfo("sess-b"); ok {
		t.Fatalf("SessionInfo(sess-b) still reports the idle session")
	}
	routes := g.ListRoutes("sess-a")
	if len(routes) != 1 || routes[0].RouteID != long.RouteID {
		t.Fatalf("ListRoutes(sess-a) = %+v, want the long route only", routes)
	}
	if short.RouteID == long.RouteID || other.RouteID == long.RouteID {
		t.Fatalf("route identifiers collide: %q %q %q", short.RouteID, long.RouteID, other.RouteID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Routes != 1 || budget.Sessions != 1 {
		t.Fatalf("Budget = %+v, want the released quota back", budget)
	}
	second, err := g.Expire(200)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Routes != 1 || second.Sessions != 1 || second.Released != 70 {
		t.Fatalf("second Expire = %+v, want the last route released", second)
	}
	if sessions := g.ListSessions(); len(sessions) != 0 {
		t.Fatalf("ListSessions = %+v, want every session expired", sessions)
	}
	if stats := g.Stats(); stats.Expired != 3 {
		t.Fatalf("Stats = %+v, want three expired routes", stats)
	}
}

func TestRotateInvalidatesTunnels(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	route := admitRoute(t, g, "sess-a", "tunnel-a", 5, 80, 120)
	admitRoute(t, g, "sess-b", "tunnel-b", 4, 50, 120)
	if _, err := g.Settle(route.RouteID, 20); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := g.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two retired routes", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(route.RouteID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired route = %v, want ErrStaleGeneration", err)
	}
	if _, ok := g.SessionInfo("sess-a"); ok {
		t.Fatalf("SessionInfo(sess-a) still reports the retired session")
	}
	if sessions := g.ListSessions(); len(sessions) != 0 {
		t.Fatalf("ListSessions = %+v, want every session retired", sessions)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Routes != 0 || budget.Sessions != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	if window := g.WindowInfo(); window.Generation != 2 || window.Sessions != 0 || window.Routes != 0 || window.Admitted != 0 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want a clean generation-two window", window)
	}
	fresh := admitRoute(t, g, "sess-a", "tunnel-a", 5, 30, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := g.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := g.Rotate(300); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestFreezeThawSuspendsGate(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	route := admitRoute(t, g, "sess-a", "tunnel-a", 5, 40, 60)
	frozen, err := g.FreezeState("tunnel-maintenance")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "tunnel-maintenance" || frozen.Generation != 1 || frozen.Sessions != 1 || frozen.Routes != 1 {
		t.Fatalf("FreezeState = %+v, want the live session kept under the frozen gate", frozen)
	}
	if session, ok := g.SessionInfo("sess-a"); !ok || session.Routes != 1 || session.Deadline != 60 {
		t.Fatalf("SessionInfo while frozen = %+v/%v, want the route window held", session, ok)
	}
	if _, err := g.Admit("sess-b", "tunnel-b", 5, 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(route.RouteID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Heartbeat("sess-a", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("heartbeat on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Expire(10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Rotate(10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Release(route.RouteID); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("release on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running gate at generation one", thawed)
	}
	if _, err := g.Settle(route.RouteID, 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := admitRoute(t, g, "sess-b", "tunnel-b", 5, 20, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestHeartbeatExtendsRouteWindow(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	route := admitRoute(t, g, "sess-a", "tunnel-a", 5, 50, 60)
	view, err := g.Heartbeat("sess-a", 30)
	if err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	if view.SessionID != "sess-a" || view.Heartbeat != 30 || view.Deadline != 150 || view.Routes != 1 || view.Generation != 1 || !view.Active {
		t.Fatalf("Heartbeat = %+v, want the deadline moved to 150", view)
	}
	session, ok := g.SessionInfo("sess-a")
	if !ok || session.Heartbeat != 30 || session.Deadline != 150 {
		t.Fatalf("SessionInfo after heartbeat = %+v/%v, want heartbeat 30 and deadline 150", session, ok)
	}
	routes := g.ListRoutes("sess-a")
	if len(routes) != 1 || routes[0].RouteID != route.RouteID || routes[0].Deadline != 150 {
		t.Fatalf("ListRoutes after heartbeat = %+v, want the route deadline moved to 150", routes)
	}
	second, err := g.Heartbeat("sess-a", 80)
	if err != nil {
		t.Fatalf("second Heartbeat: %v", err)
	}
	if second.Deadline != 200 {
		t.Fatalf("second Heartbeat = %+v, want deadline 200", second)
	}
	if _, err := g.Heartbeat("sess-a", 80); !errors.Is(err, impl.ErrHeartbeatRegression) {
		t.Fatalf("repeated heartbeat at the same point = %v, want ErrHeartbeatRegression", err)
	}
	if _, err := g.Heartbeat("sess-a", 79); !errors.Is(err, impl.ErrHeartbeatRegression) {
		t.Fatalf("heartbeat older than the previous one = %v, want ErrHeartbeatRegression", err)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Routes != 1 {
		t.Fatalf("Budget after heartbeats = %+v, want the untouched route", budget)
	}
	if stats := g.Stats(); stats.Heartbeats != 2 {
		t.Fatalf("Stats = %+v, want two heartbeats", stats)
	}
}

func TestHeartbeatRejectsUnknownAndRegressedClock(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	admitRoute(t, g, "sess-a", "tunnel-a", 5, 20, 60)
	if _, err := g.Heartbeat("ghost", 10); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("heartbeat of an unknown session = %v, want ErrSessionMissing", err)
	}
	if _, err := g.Heartbeat("sess-a", 0); !errors.Is(err, impl.ErrHeartbeatRegression) {
		t.Fatalf("heartbeat at the initial point = %v, want ErrHeartbeatRegression", err)
	}
	if _, err := g.Heartbeat("sess-a", -5); !errors.Is(err, impl.ErrHeartbeatRegression) {
		t.Fatalf("heartbeat before zero = %v, want ErrHeartbeatRegression", err)
	}
	if _, err := g.Heartbeat("sess-a", 10); err != nil {
		t.Fatalf("first real heartbeat: %v", err)
	}
	if _, err := g.Heartbeat("sess-a", 10); !errors.Is(err, impl.ErrHeartbeatRegression) {
		t.Fatalf("repeated heartbeat = %v, want ErrHeartbeatRegression", err)
	}
	if stats := g.Stats(); stats.Heartbeats != 1 || stats.Rejected != 4 {
		t.Fatalf("Stats = %+v, want one heartbeat and four rejections", stats)
	}
}

func TestReleaseReturnsRouteQuota(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	first := admitRoute(t, g, "sess-a", "tunnel-a", 5, 45, 60)
	second := admitRoute(t, g, "sess-a", "tunnel-a", 5, 25, 60)
	released, err := g.Release(first.RouteID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.RouteID != first.RouteID || released.Quota != 45 {
		t.Fatalf("Release = %+v, want the released route", released)
	}
	session, ok := g.SessionInfo("sess-a")
	if !ok || session.Routes != 1 {
		t.Fatalf("SessionInfo after one release = %+v/%v, want one route left", session, ok)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Routes != 1 || budget.Sessions != 1 {
		t.Fatalf("Budget after one release = %+v, want one live route", budget)
	}
	if _, err := g.Release(second.RouteID); err != nil {
		t.Fatalf("second Release: %v", err)
	}
	if _, ok := g.SessionInfo("sess-a"); ok {
		t.Fatalf("SessionInfo after every release still reports the session")
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Routes != 0 || budget.Sessions != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget after every release = %+v, want an empty window", budget)
	}
	if _, err := g.Release(first.RouteID); !errors.Is(err, impl.ErrRouteMissing) {
		t.Fatalf("released route repeated = %v, want ErrRouteMissing", err)
	}
	if stats := g.Stats(); stats.Released != 2 {
		t.Fatalf("Stats = %+v, want two releases", stats)
	}
}

func TestSnapshotRestoreKeepsSessionState(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	first := admitRoute(t, g, "sess-a", "tunnel-a", 5, 100, 90)
	second := admitRoute(t, g, "sess-b", "tunnel-b", 4, 60, 120)
	if _, err := g.Settle(first.RouteID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := g.Heartbeat("sess-b", 20); err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewVPNSessionGate(impl.VPNSessionPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != g.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, g.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 || budget.Routes != 2 || budget.Sessions != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two routes", budget)
	}
	session, ok := target.SessionInfo("sess-b")
	if !ok || session.Heartbeat != 20 || session.Deadline != 140 || session.Routes != 1 {
		t.Fatalf("SessionInfo after restore = %+v/%v, want the renewed heartbeat", session, ok)
	}
	routes := target.ListRoutes("sess-a")
	if len(routes) != 1 || routes[0].Forwarded != 40 || routes[0].Settled || routes[0].RouteID != first.RouteID {
		t.Fatalf("ListRoutes after restore = %+v, want the partially settled route", routes)
	}
	if _, err := target.Settle(second.RouteID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewVPNSessionGate(vpnPolicy())
	route := admitRoute(t, g, "sess-a", "tunnel-a", 5, 100, 90)
	if _, err := g.Settle(route.RouteID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewVPNSessionGate(vpnPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-vpn-session-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Routes != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		routes := target.ListRoutes("sess-a")
		if len(routes) != 1 || routes[0].Forwarded != 40 {
			t.Fatalf("ListRoutes after rejected payload %d = %+v, want the live route", i, routes)
		}
	}
}

// Concurrency scenarios use distinct session keys and distinct routes; the
// same session is exercised only by the sequential admission tests.
func TestConcurrentDistinctSessionsAdmitAndSettle(t *testing.T) {
	policy := vpnPolicy()
	policy.MaxSessions = 8
	policy.MaxRoutes = 8
	policy.MaxRoutesPerSession = 1
	g := impl.NewVPNSessionGate(policy)
	const workers = 8
	routes := make([]impl.RouteView, workers)
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			routes[n], errs[n] = g.Admit(fmt.Sprintf("sess-%02d", n), fmt.Sprintf("tunnel-%02d", n), 3, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if sessions := g.ListSessions(); len(sessions) != workers {
		t.Fatalf("ListSessions = %+v, want %d sessions", sessions, workers)
	}
	if budget := g.Budget(); budget.Routes != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live routes and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i, route := range routes {
		settleWG.Add(1)
		go func(n int, routeID string) {
			defer settleWG.Done()
			_, settleErrs[n] = g.Settle(routeID, 10)
		}(i, route.RouteID)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideVPNSessionMeetsComparisonBudget(t *testing.T) {
	const maxCompare = 20
	const tunnels = 16
	for _, total := range []int{20000, 40000} {
		policy := impl.VPNSessionPolicy{
			MaxSessions:         total,
			MaxRoutes:           total,
			MaxRoutesPerSession: 1,
			RouteBudget:         total * 4,
			MaxPriority:         10,
			MaxQuota:            8,
			MaxDeadline:         1 << 30,
			MaxAge:              1 << 30,
			MaxCompares:         maxCompare,
		}
		g := impl.NewVPNSessionGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			sessionID := fmt.Sprintf("sess-%07d", i)
			tunnelID := fmt.Sprintf("tunnel-%02d", i%tunnels)
			if _, err := g.Admit(sessionID, tunnelID, i%10, 2, 1000); err != nil {
				t.Fatalf("%d sessions: Admit(%q): %v", total, sessionID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d sessions use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			routeID := fmt.Sprintf("sess-%07d#1", i%total)
			start := time.Now()
			view, err := g.Settle(routeID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d sessions: Settle(%q): %v", total, routeID, err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d sessions: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 320*time.Microsecond {
			t.Fatalf("%d sessions p99 settle = %v, want at most 320us", total, p99)
		}
		if stats := g.Stats(); stats.Routes != total || stats.Admitted != int64(total) {
			t.Fatalf("%d sessions: Stats = %+v, want every route counted", total, stats)
		}
	}
}
