package task

// Snapshot exports flows, tickets, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (g *RateAnomalyGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate with an opaque snapshot after validating the
// complete payload. A malformed payload leaves the gate untouched.
func (g *RateAnomalyGate) Restore(data []byte) error {
	return errNotImplemented
}
