package task

// Snapshot exports nonces, tickets, generation, frozen state, watermark and
// budget as an opaque byte string. The encoding is not part of the API
// contract.
func (w *NonceWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the window untouched.
func (w *NonceWindow) Restore(data []byte) error {
	return errNotImplemented
}
