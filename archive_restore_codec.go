package task

// Snapshot serializes tasks, tickets, parts, generation and the shared restore
// budget into an opaque payload. The encoding is not part of the API contract.
func (g *ArchiveRestoreGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole restore gate with an opaque payload after
// validating it completely. A malformed payload leaves the gate untouched.
func (g *ArchiveRestoreGate) Restore(payload []byte) error {
	return errNotImplemented
}
