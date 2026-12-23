package sidecar

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/stafflog"
	"kallisti.chat/server/internal/store"
)

// Registration invitations admit an account to the server. Only admins
// manage them; channel moderators and channel invites grant no admission.
func (c *Conn) registrationRequest(id mumble.Identity, req request) {
	h := c.hub
	if h.voice == nil || !h.voice.IsAdmin(id.Session) {
		c.manageError("only admins manage account invitations")
		return
	}
	fail := func(err error) bool {
		if err == nil {
			return false
		}
		slog.Error("registration settings", "err", err)
		c.manageError("cannot save registration settings")
		return true
	}
	switch req.Type {
	case "set-invite-only":
		var line stafflog.Line
		defer line.Write()
		h.manageMu.Lock()
		defer h.manageMu.Unlock()
		was, err := h.store.InviteOnly()
		if !fail(h.store.SetInviteOnly(req.On)) {
			if err != nil || was != req.On { // unchanged: no line
				line.Set(id, "set-invite-only", "server", "on", req.On)
			}
			h.broadcast(map[string]any{"type": "invite-only", "on": req.On})
		}
		return
	case "create-registration-invite":
		if req.Seconds < 0 || req.Seconds > int64(maxInviteValid/time.Second) || req.Uses < 0 || req.Uses > maxInviteUses {
			c.manageError("invalid account invitation")
			return
		}
		var random [24]byte
		rand.Read(random[:])
		token := base64.RawURLEncoding.EncodeToString(random[:])
		now := h.now()
		i := store.RegistrationInvite{Creator: id.Name, Created: now.UnixMilli(), MaxUses: req.Uses}
		if req.Seconds != 0 {
			i.Expires = now.Add(time.Duration(req.Seconds) * time.Second).UnixMilli()
		}
		invite, err := h.store.AddRegistrationInvite(token, i)
		if fail(err) {
			return
		}
		stafflog.Change(id, "create-registration-invite", fmt.Sprintf("registration-invite:%d", invite),
			"max_uses", req.Uses, "duration", stafflog.Duration(time.Duration(req.Seconds)*time.Second))
		c.send(map[string]any{"type": "registration-invite-created", "token": token})
	case "delete-registration-invite":
		// Gone already is not a failure: the list says so.
		if err := h.store.DeleteRegistrationInvite(req.Invite); !errors.Is(err, store.ErrNotFound) {
			if fail(err) {
				return
			}
			stafflog.Change(id, "delete-registration-invite", fmt.Sprintf("registration-invite:%d", req.Invite))
		}
	}
	list, err := h.store.RegistrationInvites()
	if !fail(err) {
		c.send(map[string]any{"type": "registration-invites", "invites": list})
	}
}
