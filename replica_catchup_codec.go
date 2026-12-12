package task

// Snapshot serializes windows, tickets, position, generation and the shared
// catchup budget into an opaque payload. The encoding is not part of the API
// contract.
func (w *ReplicaCatchupWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole catchup window with an opaque payload after
// validating it completely. A malformed payload leaves the window untouched.
func (w *ReplicaCatchupWindow) Restore(payload []byte) error {
	return errNotImplemented
}
