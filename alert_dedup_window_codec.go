package task

// Snapshot exports groups, alerts, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (w *AlertDedupWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the window untouched.
func (w *AlertDedupWindow) Restore(data []byte) error {
	return errNotImplemented
}

// AlertInfo returns the public view of one alert.
func (w *AlertDedupWindow) AlertInfo(alertID string) (AlertView, bool) {
	return AlertView{}, false
}

// ListAlerts returns every live alert of one label group in identifier order.
func (w *AlertDedupWindow) ListAlerts(groupID string) []AlertView {
	return nil
}
