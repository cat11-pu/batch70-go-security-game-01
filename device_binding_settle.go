package task

// Admit issues one binding ticket for a device fingerprint on the current
// generation. The device must stay within the per-device ceiling and the
// ticket window is reserved from the shared budget before it becomes visible.
func (w *DeviceBindingWindow) Admit(deviceID string, trust, cost, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitWindow issues several binding tickets for one device fingerprint as a
// single admission. The whole group is accepted or rejected without a partial
// reservation.
func (w *DeviceBindingWindow) AdmitWindow(deviceID string, count, trust, cost, deadline int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// Settle consumes window from one live ticket and charges the same amount to
// the shared binding budget. A partially settled ticket keeps its remaining
// window.
func (w *DeviceBindingWindow) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire invalidates every ticket whose deadline is at or before the given
// point and returns its unused window to the shared budget.
func (w *DeviceBindingWindow) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared binding budget.
func (w *DeviceBindingWindow) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// RenewTicket moves the deadline of a live ticket forward inside the policy
// window.
func (w *DeviceBindingWindow) RenewTicket(ticketID string, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// ReleaseTicket returns the unsettled window of one live ticket to the shared
// budget.
func (w *DeviceBindingWindow) ReleaseTicket(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// TicketInfo returns the public view of one binding ticket.
func (w *DeviceBindingWindow) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// DeviceInfo returns the public view of one device fingerprint.
func (w *DeviceBindingWindow) DeviceInfo(deviceID string) (DeviceView, bool) {
	return DeviceView{}, false
}

// ListDevices returns every live device fingerprint in identifier order.
func (w *DeviceBindingWindow) ListDevices() []DeviceView {
	return nil
}

// ListTickets returns every live ticket of one device in identifier order.
func (w *DeviceBindingWindow) ListTickets(deviceID string) []TicketView {
	return nil
}

// Usage reports the budget consumption of one device fingerprint.
func (w *DeviceBindingWindow) Usage(deviceID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live tickets are not yet fully settled.
func (w *DeviceBindingWindow) Pending() int {
	return 0
}

// WindowInfo reports the aggregate state of the current window.
func (w *DeviceBindingWindow) WindowInfo() WindowView {
	return WindowView{}
}
