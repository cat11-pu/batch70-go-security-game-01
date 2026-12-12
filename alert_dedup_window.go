package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the alert dedup window.
var (
	ErrInvalidPolicy   = errors.New("invalid alert policy")
	ErrInvalidArgument = errors.New("invalid alert argument")
	ErrGroupCap        = errors.New("label group capacity exhausted")
	ErrGroupMissing    = errors.New("label group not found")
	ErrAlertCap        = errors.New("alert capacity exhausted")
	ErrAlertExists     = errors.New("alert identifier already admitted")
	ErrDuplicateAlert  = errors.New("alert source already silent in this window")
	ErrAlertMissing    = errors.New("alert not found")
	ErrAlertSettled    = errors.New("alert already settled")
	ErrAlertAcked      = errors.New("alert already acknowledged")
	ErrSeverityRange   = errors.New("alert severity outside the policy range")
	ErrCostRange       = errors.New("alert cost outside the policy range")
	ErrSilenceRange    = errors.New("silence deadline outside the policy range")
	ErrBudgetExhausted = errors.New("shared notification budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the alert cost")
	ErrStaleGeneration = errors.New("alert belongs to an older generation")
	ErrFrozen          = errors.New("alert dedup window is frozen")
	ErrNotFrozen       = errors.New("alert dedup window is not frozen")
	ErrBadSnapshot     = errors.New("malformed alert dedup snapshot")
)

// AlertPolicy bounds one alert dedup window. MaxSilence is the furthest
// silence deadline one group may carry, and MaxCompares is the number of group
// records one settlement may inspect.
type AlertPolicy struct {
	MaxGroups    int
	MaxAlerts    int
	MaxPerGroup  int
	NotifyBudget int
	MaxSeverity  int
	MaxCost      int
	MaxSilence   int
	MaxCompares  int
}

// GroupView is the externally visible state of one label group.
type GroupView struct {
	GroupID      string
	Alerts       int
	Silenced     int
	Reserved     int
	Settled      int
	Notified     int
	Acknowledged int
	Generation   uint64
}

// AlertView is the externally visible state of one alert.
type AlertView struct {
	AlertID      string
	GroupID      string
	Severity     int
	Cost         int
	Consumed     int
	SilenceUntil int
	Generation   uint64
	Notified     bool
	Acknowledged bool
}

// SettleView reports one settlement of an alert notification.
type SettleView struct {
	Alert     AlertView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the alerts and groups released by one expiry pass.
type ExpireView struct {
	Now        int
	Groups     int
	Alerts     int
	Recovered  int
	Released   int
	Generation uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	Now        int
	Generation uint64
	Released   int
	Budget     int
}

// FreezeView reports the frozen state of the window.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Alerts     int
}

// BudgetView reports the shared notification budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Groups     int
	Alerts     int
}

// AlertStats counts the activity of one alert dedup window.
type AlertStats struct {
	Groups       int
	Alerts       int
	Admitted     int64
	Settled      int64
	Expired      int64
	Rotated      int64
	Frozen       int64
	Thawed       int64
	Silenced     int64
	Acknowledged int64
	Recovered    int64
	Rejected     int64
	Compared     int64
}

// groupEntry keeps one label group and the alerts aggregated under it.
type groupEntry struct {
	view   GroupView
	alerts map[string]bool
}

// alertEntry keeps one alert and its running settled cost.
type alertEntry struct {
	view AlertView
}

// AlertDedupWindow aggregates alerts by label group inside a silence window
// and settles their notification cost against one shared budget.
type AlertDedupWindow struct {
	policy AlertPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	groups     map[string]*groupEntry
	alerts     map[string]*alertEntry
	retired    map[string]AlertView
	used       int
	stats      AlertStats
}

// NewAlertDedupWindow builds an empty window with the given policy.
func NewAlertDedupWindow(policy AlertPolicy) *AlertDedupWindow {
	return &AlertDedupWindow{
		policy:  policy,
		groups:  make(map[string]*groupEntry),
		alerts:  make(map[string]*alertEntry),
		retired: make(map[string]AlertView),
	}
}

// ApplyPolicy replaces the bounds of the window. A rejected replacement leaves
// the previous bounds in force.
func (w *AlertDedupWindow) ApplyPolicy(policy AlertPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the window was built with.
func (w *AlertDedupWindow) Policy() AlertPolicy {
	return AlertPolicy{}
}

// FreezeState stops admission, silence extension, acknowledgement, settlement,
// expiry and rotation. A frozen window keeps every alert, its cost and the used
// budget untouched.
func (w *AlertDedupWindow) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen window from the state captured at freeze time.
func (w *AlertDedupWindow) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the window.
func (w *AlertDedupWindow) Generation() uint64 {
	return 0
}

// Frozen reports whether the window currently accepts changes.
func (w *AlertDedupWindow) Frozen() bool {
	return false
}

// Stats reports the counters of the window.
func (w *AlertDedupWindow) Stats() AlertStats {
	return AlertStats{}
}

// Budget reports the shared notification budget of the current generation.
func (w *AlertDedupWindow) Budget() BudgetView {
	return BudgetView{}
}

// Admit aggregates one alert under a label group. A source that is still
// inside its silence window keeps only the first alert, and the notification
// cost is reserved from the shared budget before the alert becomes visible.
func (w *AlertDedupWindow) Admit(alertID, groupID string, severity, cost, silence, now int) (AlertView, error) {
	return AlertView{}, errNotImplemented
}

// Expire closes every alert whose silence deadline is at or before the given
// point, emits a recovery notification for the notified ones and drops the
// groups that become empty.
func (w *AlertDedupWindow) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, retires every alert and group of the old
// window and clears the shared notification budget.
func (w *AlertDedupWindow) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}
