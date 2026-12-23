package files

import (
	"errors"
	"log/slog"
	"math"
	"time"
)

// Uploads leave some of the disk free: the database, its write-ahead log
// and the backups are usually on the same volume. A tenth of it, but no
// more than this.
const maxSpare = 1 << 30

// An upload that would leave less than the spare room.
var errDiskFull = errors.New("not enough disk space")

func spareRoom(total int64) int64 { return min(total/10, maxSpare) }

// takeRoom holds size bytes of the disk for an upload, or fails with
// errDiskFull. An unknown free space refuses nothing. Call release once
// the upload is stored, or its file removed.
//
// All of it stays held until then: some file systems count written bytes
// only later. What an upload in progress has written may count twice, so
// near the limit others can be refused a little early.
func (h *Handler) takeRoom(size int64) (release func(), err error) {
	h.roomMu.Lock()
	defer h.roomMu.Unlock()
	if h.FreeSpace != nil {
		free, total, err := h.FreeSpace(h.Dir)
		if err == nil && total <= 0 { // some network volumes
			err = errors.New("the volume reports no size")
		}
		switch {
		case err != nil:
			if !h.unknownLogged {
				h.unknownLogged = true
				slog.Warn("free disk space unknown: uploads go on without the check", "dir", h.Dir, "err", err)
			}
		case free-h.held-size < spareRoom(total):
			if now := h.Now(); now.Sub(h.fullLogged) >= time.Hour {
				h.fullLogged = now
				slog.Warn("disk nearly full: upload refused (logged once an hour)", "dir", h.Dir,
					"freeMB", free>>20, "inProgressMB", h.held>>20, "keptFreeMB", spareRoom(total)>>20, "uploadMB", size>>20)
			}
			return nil, errDiskFull
		}
	}
	h.held += size
	return func() {
		h.roomMu.Lock()
		defer h.roomMu.Unlock()
		h.held -= size
	}, nil
}

// blockBytes is the size of some blocks; volumes without a real limit
// report numbers that do not fit.
func blockBytes(blocks, size uint64) int64 {
	if size != 0 && blocks > math.MaxInt64/size {
		return math.MaxInt64
	}
	return int64(blocks * size)
}
