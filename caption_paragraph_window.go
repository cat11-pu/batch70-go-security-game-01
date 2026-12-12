package task

// Admit issues one replay ticket for a caption paragraph on the current
// generation. The paragraph must stay within the per-paragraph ceiling and the
// cue span is reserved from the shared replay budget before it becomes visible.
func (g *CaptionReplayGate) Admit(paragraphID string, first, last, deadline int) (ReplayTicket, error) {
	return ReplayTicket{}, errNotImplemented
}

// AdmitRange issues several replay tickets for one paragraph as a single
// admission. The whole range is accepted or rejected without a partial
// reservation.
func (g *CaptionReplayGate) AdmitRange(paragraphID string, count, first, last, deadline int) ([]ReplayTicket, error) {
	return nil, errNotImplemented
}

// Expire drops every replay ticket whose deadline is at or before the given
// frame and releases the cues it has not read yet.
func (g *CaptionReplayGate) Expire(now int) ReplayReport {
	return ReplayReport{}
}

// Rotate starts a new generation, drops every paragraph and ticket of the old
// generation and clears the shared replay budget.
func (g *CaptionReplayGate) Rotate(now int) ReplayReport {
	return ReplayReport{}
}

// ParagraphInfo returns the public view of one caption paragraph.
func (g *CaptionReplayGate) ParagraphInfo(paragraphID string) (ParagraphView, bool) {
	return ParagraphView{}, false
}

// ListParagraphs returns every known caption paragraph in identifier order.
func (g *CaptionReplayGate) ListParagraphs() []ParagraphView {
	return nil
}
