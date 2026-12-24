package sidecar

import "kallisti.chat/server/internal/mumble"

// diskSpace: the free bytes of the uploads' volume, and those that uploads
// leave free.
type diskSpace struct{ free, reserve int64 }

// DiskSpace takes the latest numbers (see files.WatchSpace) and tells the
// admins while the disk is nearly full: from below twice the reserve until
// above three times, so that a disk at the edge does not flicker.
func (h *Hub) DiskSpace(free, reserve int64) {
	if h.voice == nil { // a Murmur server: no admins known here
		return
	}
	h.diskMu.Lock()
	if free < 2*reserve || h.disk != nil && free <= 3*reserve {
		h.disk = &diskSpace{free, reserve}
		h.diskChecks++
	} else {
		h.disk, h.diskChecks = nil, 0
	}
	checks := h.diskChecks
	h.diskMu.Unlock()
	h.eachReady(func(c *Conn, id mumble.Identity) { c.syncDisk(id) })
	// Once, at the second check in a row with the warning on: after a restart
	// the admins connect again first, and a server that keeps restarting must
	// not push each time.
	if checks == 2 {
		h.pushDiskLow()
	}
}

// syncDisk tells an admin that the disk is nearly full, and a client that
// was told when that ends (also when its user is no admin any more). Nobody
// else hears of it. After every ready too: a ready clears it in the client.
func (c *Conn) syncDisk(id mumble.Identity) {
	h := c.hub
	h.diskMu.Lock() // also while sending: the last one sent is the latest
	defer h.diskMu.Unlock()
	on := h.disk != nil && h.voice.IsAdmin(id.Session)
	if on {
		c.send(map[string]any{"type": "disk", "on": true, "free": h.disk.free, "reserve": h.disk.reserve})
	} else if c.toldDisk {
		c.send(map[string]any{"type": "disk", "on": false})
	}
	c.toldDisk = on
}
