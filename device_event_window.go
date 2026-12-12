package task

// WindowInfo returns the public view of one device window.
func (b *InputBufferWindow) WindowInfo(windowID string) (WindowView, bool) {
	return WindowView{}, false
}

// ListWindows returns every device window ordered by window identifier.
func (b *InputBufferWindow) ListWindows() []WindowView {
	return nil
}

// Pending returns the pending tickets of one window ordered by device sequence.
func (b *InputBufferWindow) Pending(windowID string) ([]InputTicket, error) {
	return nil, errNotImplemented
}

// OldestSeq returns the smallest pending sequence of one device.
func (b *InputBufferWindow) OldestSeq(deviceID string) (uint64, bool) {
	return 0, false
}

// DropWindow removes one device window together with the tickets it still
// holds.
func (b *InputBufferWindow) DropWindow(windowID string) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// Compact folds settled tickets out of the window table and reports how many
// records it dropped.
func (b *InputBufferWindow) Compact(now uint64) (CompactReport, error) {
	return CompactReport{}, errNotImplemented
}
