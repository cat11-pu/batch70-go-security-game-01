package task

// Capture serializes instances, tickets, expiries and counters into an opaque
// payload. The encoding is not part of the API contract.
func (w *InstanceEntryLease) Capture() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease with an opaque payload after validating it
// completely. A malformed payload leaves the lease untouched.
func (w *InstanceEntryLease) Restore(payload []byte) error {
	return errNotImplemented
}
