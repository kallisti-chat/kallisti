package files

import "time"

// WatchSpace reports the free space of the uploads' volume and the room
// they leave (see spareRoom), now and then every interval. An unknown free
// space reports nothing.
func (h *Handler) WatchSpace(every time.Duration, report func(free, reserve int64)) {
	for ; ; time.Sleep(every) {
		if free, total, err := h.FreeSpace(h.Dir); err == nil && total > 0 {
			report(free, spareRoom(total))
		}
	}
}
