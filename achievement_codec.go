package task

// CaptureState serializes achievement windows, tickets, unlock tickets and
// counters into an opaque payload. The encoding is not part of the API
// contract.
func (w *AchievementUnlockWindow) CaptureState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the whole unlock table with an opaque payload after
// validating it completely. A malformed payload leaves the table untouched.
func (w *AchievementUnlockWindow) RestoreState(payload []byte) error {
	return errNotImplemented
}
