package task

// Admit puts one dirty page into the window of its volume and reserves its
// bytes from the shared flush budget. A repeated write of the same page in the
// open window coalesces into the live ticket.
func (w *WriteBackWindow) Admit(volumeID, pageKey string, bytes, deadline int) (PageTicket, error) {
	return PageTicket{}, errNotImplemented
}

// Settle writes one dirty page back on its own, charges its bytes to the flush
// budget and closes the window when nothing is left pending.
func (w *WriteBackWindow) Settle(ticketID string) (FlushReceipt, error) {
	return FlushReceipt{}, errNotImplemented
}

// FlushWindow writes every pending page of one volume back in a single pass
// and closes its window.
func (w *WriteBackWindow) FlushWindow(volumeID string, now int) (FlushReport, error) {
	return FlushReport{}, errNotImplemented
}

// Expire drops every pending page whose deadline is at or before the given
// frame and releases volumes that never flushed.
func (w *WriteBackWindow) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, drops every volume and dirty page of the old
// generation and clears the shared flush budget.
func (w *WriteBackWindow) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// Coalesce reports how many repeated writes the open window of one volume has
// folded into live tickets.
func (w *WriteBackWindow) Coalesce(volumeID string) (int, bool) {
	return 0, false
}

// PendingPages returns the unwritten pages of one volume in ticket order.
func (w *WriteBackWindow) PendingPages(volumeID string) ([]PageTicket, error) {
	return nil, errNotImplemented
}
