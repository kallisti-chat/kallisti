package sidecar

import (
	"log/slog"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/push"
)

// pushDiskLow sends the disk warning (see DiskSpace) to the admins who do
// not see it in the web app, also those in a Mumble client; to none who is
// on "do not disturb".
func (h *Hub) pushDiskLow() {
	if h.Push == nil || h.PushUser == nil {
		return
	}
	subscribed, err := h.store.PushNames(h.now())
	if err != nil {
		slog.Error("push subscriptions", "err", err)
		return
	}
	inApp := map[uint32]bool{}
	h.eachReady(func(_ *Conn, id mumble.Identity) {
		if id.Registered {
			inApp[id.UserID] = true
		}
	})
	for _, name := range subscribed {
		user, ok := h.PushUser(name)
		if !ok || inApp[user] || !h.voice.UserIsAdmin(user) {
			continue
		}
		st, err := h.store.UserStatus(user)
		if err != nil {
			slog.Error("load a status", "err", err)
		}
		if view(st, h.now()).Status != "dnd" {
			// Asked again when it is sent, as in pushFor.
			allowed := func() bool {
				u, ok := h.PushUser(name)
				return ok && u == user && h.voice.UserIsAdmin(user)
			}
			h.Push(name, push.Note{Body: "The server's disk is nearly full", URL: "/", Allowed: allowed})
		}
	}
}
