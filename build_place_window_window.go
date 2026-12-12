package task

// CellInfo returns the public view of one grid cell window.
func (w *BuildPlaceWindow) CellInfo(cellID string) (CellView, bool) {
	return CellView{}, false
}

// ListCells returns every live cell window in identifier order.
func (w *BuildPlaceWindow) ListCells() []CellView {
	return nil
}

// Occupancy reports the footprint currently reserved across the whole grid.
func (w *BuildPlaceWindow) Occupancy() int {
	return 0
}

// Budget reports the shared footprint budget of the current generation.
func (w *BuildPlaceWindow) Budget() BudgetView {
	return BudgetView{}
}

// Generation returns the current generation of the window.
func (w *BuildPlaceWindow) Generation() uint64 {
	return 0
}

// Frozen reports whether the window currently accepts changes.
func (w *BuildPlaceWindow) Frozen() bool {
	return false
}

// Stats reports the counters of the window.
func (w *BuildPlaceWindow) Stats() WindowStats {
	return WindowStats{}
}

// Sample returns the occupancy of one cell window at the given frame.
func (w *BuildPlaceWindow) Sample(cellID string, now int) (SampleView, error) {
	return SampleView{}, errNotImplemented
}
