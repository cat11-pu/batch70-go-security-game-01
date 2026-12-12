package task

// CaptureState serializes frames, tickets, budgets and counters into an opaque
// payload. The encoding is not part of the API contract.
func (w *TickBudgetWindow) CaptureState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the whole window with an opaque payload after
// validating it completely. A malformed payload leaves the window untouched.
func (w *TickBudgetWindow) RestoreState(payload []byte) error {
	return errNotImplemented
}
