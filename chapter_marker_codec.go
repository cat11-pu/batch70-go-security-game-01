package task

// Snapshot exports windows, markers, published chapters, generation, frozen
// state and settled spans as an opaque byte string. The encoding is not part of
// the API contract.
func (m *ChapterMarkerWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole marker window with an opaque snapshot after
// validating the complete payload. A malformed payload leaves the marker window
// untouched.
func (m *ChapterMarkerWindow) Restore(payload []byte) error {
	return errNotImplemented
}
