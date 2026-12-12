package task

// TicketInfo returns the public view of one dirty page ticket.
func (w *WriteBackWindow) TicketInfo(ticketID string) (PageTicket, bool) {
	return PageTicket{}, false
}

// TicketsFor returns every ticket of one volume, pending and written back, in
// ticket order.
func (w *WriteBackWindow) TicketsFor(volumeID string) ([]PageTicket, error) {
	return nil, errNotImplemented
}

// SettledTickets returns the written-back tickets of one volume in ticket
// order.
func (w *WriteBackWindow) SettledTickets(volumeID string) ([]PageTicket, error) {
	return nil, errNotImplemented
}

// Watermark returns the fill level of one volume window in percent of the high
// watermark.
func (w *WriteBackWindow) Watermark(volumeID string) (int, bool) {
	return 0, false
}

// CompareBudget reports the page records compared by the latest flush and the
// configured ceiling.
func (w *WriteBackWindow) CompareBudget() (int, int) {
	return 0, 0
}

// VolumeIDs returns every volume identifier in order.
func (w *WriteBackWindow) VolumeIDs() []string {
	return nil
}
