package task

// Admit opens the ducking window of one source and issues the matching ducking
// ticket. The trigger key must not already hold a live ticket in the current
// generation, and the requested gain is reserved from the shared budget before
// it becomes audible.
func (d *AudioDuckingWindow) Admit(sourceID, key string, gain, start, end int) (DuckTicket, error) {
	return DuckTicket{}, errNotImplemented
}

// AdmitGroup opens several ducking tickets of one source as a single trigger.
// The whole group fits the policy or is rejected without a partial gain
// reservation.
func (d *AudioDuckingWindow) AdmitGroup(sourceID string, count, gain, start, end int) ([]DuckTicket, error) {
	return nil, errNotImplemented
}

// ExtendWindow moves the end of a live ducking envelope forward inside the
// policy span.
func (d *AudioDuckingWindow) ExtendWindow(ticketID string, end int) (DuckTicket, error) {
	return DuckTicket{}, errNotImplemented
}

// ReleaseTicket returns the gain still held by one live ticket to the shared
// budget and closes its window.
func (d *AudioDuckingWindow) ReleaseTicket(ticketID string) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// WindowInfo returns the public view of one ducking window.
func (d *AudioDuckingWindow) WindowInfo(windowID string) (DuckWindowView, bool) {
	return DuckWindowView{}, false
}

// ListWindows returns every ducking window ordered by window identifier.
func (d *AudioDuckingWindow) ListWindows() []DuckWindowView {
	return nil
}

// CurrentGain returns the gain reduction currently applied to the background.
func (d *AudioDuckingWindow) CurrentGain() int {
	return 0
}

// SourceInfo returns the ducking window of one source.
func (d *AudioDuckingWindow) SourceInfo(sourceID string) (DuckWindowView, bool) {
	return DuckWindowView{}, false
}

// ListSources returns every ducking source ordered by identifier.
func (d *AudioDuckingWindow) ListSources() []string {
	return nil
}
