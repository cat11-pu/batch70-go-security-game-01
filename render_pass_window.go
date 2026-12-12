package task

// frameWindow is the per-frame occupancy of one render pass lease window: an
// inclusive frame start, an exclusive frame end and the submitter holding each
// frame.
type frameWindow struct {
	start    int64
	end      int64
	width    int64
	occupied map[int64]string
}

// newFrameWindow builds a window that starts at frame and spans width frames.
func newFrameWindow(frame, width int64) *frameWindow {
	return &frameWindow{
		start:    frame,
		end:      frame + width,
		width:    width,
		occupied: make(map[int64]string),
	}
}

// advance moves the window start forward to one frame and discards the frames
// that fall out of the window.
func (f *frameWindow) advance(to int64) (int64, int64, error) {
	return 0, 0, errNotImplemented
}

// contains reports whether one frame is inside the window.
func (f *frameWindow) contains(frame int64) (bool, error) {
	return false, errNotImplemented
}

// slotCount reports how many frame slots one lease must hold.
func (f *frameWindow) slotCount() (int, error) {
	return 0, errNotImplemented
}

// fingerprint covers every occupied frame of the window.
func (f *frameWindow) fingerprint() uint64 {
	return 0
}
