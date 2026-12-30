package sidecar

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/names"
	"kallisti.chat/server/internal/store"
)

// Display names: what registered users want to be called, next to their
// fixed name (the handle). Clients look them up by user id; everything
// that identifies someone keeps using the handle or the id, and messages
// keep the handle as their author.

// A display name changes at most this often (see store.SetDisplayName).
const (
	displayNameChanges = 5
	displayNameWindow  = time.Hour
)

// wireDisplayName is how a registered user is shown when that is not just
// its handle. An event of its own ("display-name") carries all of it.
type wireDisplayName struct {
	Type string `json:"type,omitempty"`
	ID   uint32 `json:"id"`
	Name string `json:"name"` // "": none
	// Others are shown with a name that looks the same, or have it as
	// their handle: show the handle too.
	ShowHandle bool `json:"showHandle"`
}

// displayNames tells how users are shown, from the handles and the display
// names: those with a display name, and those whose handle someone else's
// display name looks like.
func displayNames(handles, display map[uint32]string) map[uint32]wireDisplayName {
	out := map[uint32]wireDisplayName{}
	// How many users have a look; a user counts once for each of its own.
	byHandle, byDisplay := map[string]int{}, map[string]int{}
	for id := range handles {
		if name := display[id]; name != "" {
			out[id] = wireDisplayName{ID: id, Name: name}
			for _, look := range names.Looks(name) {
				byDisplay[look]++
			}
		}
	}
	if len(out) == 0 {
		return out // as before display names, without a look at every handle
	}
	for id, handle := range handles {
		_, named := out[id]
		for _, look := range names.Looks(handle) {
			byHandle[look]++
			if !named && byDisplay[look] > 0 {
				out[id] = wireDisplayName{ID: id, ShowHandle: true}
			}
		}
	}
	for id, v := range out {
		if v.Name == "" {
			continue
		}
		own := names.Looks(handles[id])
		for _, look := range names.Looks(v.Name) {
			others := byDisplay[look] - 1 + byHandle[look]
			if slices.Contains(own, look) {
				others--
			}
			v.ShowHandle = v.ShowHandle || others > 0
		}
		out[id] = v
	}
	return out
}

// displayNameList is h.displayNames for ready, by id. Under statusMu.
func (h *Hub) displayNameList() []wireDisplayName {
	out := make([]wireDisplayName, 0, len(h.displayNames))
	for _, v := range h.displayNames {
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b wireDisplayName) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// syncDisplayNames tells everyone what changed in how users are shown
// since last told. Under statusMu, so ready and these events keep their
// order.
func (h *Hub) syncDisplayNames() {
	display, err := h.store.DisplayNames()
	if err != nil {
		slog.Error("display names", "err", err)
		return
	}
	var now map[uint32]wireDisplayName
	if len(display) > 0 {
		now = displayNames(h.voice.Users(), display)
	}
	old := h.displayNames
	h.displayNames = now
	for id, v := range now {
		if old[id] != v {
			h.sendDisplayName(v)
		}
	}
	for id := range old {
		if _, ok := now[id]; !ok {
			h.sendDisplayName(wireDisplayName{ID: id})
		}
	}
}

func (h *Hub) sendDisplayName(v wireDisplayName) {
	v.Type = "display-name"
	h.broadcast(v)
}

// displayNamesChanged follows registrations made, renamed and removed
// (gone).
func (h *Hub) displayNamesChanged(id uint32, gone bool) {
	h.statusMu.Lock()
	defer h.statusMu.Unlock()
	if gone {
		if err := h.store.ForgetDisplayName(id); err != nil {
			slog.Error("forget a display name", "user", id, "err", err)
		}
	}
	h.syncDisplayNames()
}

// ownAccount is the web account of a registered user (not a guest's, and
// not one that only has the name of a Mumble registration).
func (h *Hub) ownAccount(id mumble.Identity) (store.Account, bool) {
	if !id.Registered || h.PushUser == nil {
		return store.Account{}, false
	}
	acc, err := h.store.AccountByName(id.Name)
	if err != nil || acc.Temporary {
		return store.Account{}, false
	}
	user, ok := h.PushUser(acc.Name)
	return acc, ok && user == id.UserID
}

// checkDisplayName is a requested display name as it is kept, or why the
// account cannot have it. "" and the own handle: none.
func (h *Hub) checkDisplayName(acc store.Account, raw string) (name, why string) {
	// Before the rules: a name@host has an @, which they refuse.
	if raw = norm.NFC.String(strings.TrimSpace(raw)); raw == "" || raw == acc.Name {
		return "", ""
	}
	if name, why = names.Display(raw); why != "" || name == acc.Name {
		return "", why
	}
	looks := names.Looks(name)
	if names.Reserved(looks) {
		return "", "this name is reserved"
	}
	// Accounts that never connected have no registration, Mumble users no
	// account: both are handles.
	handles, err := h.store.AccountNames()
	if err != nil {
		slog.Error("account names", "err", err)
		return "", "cannot check the display name"
	}
	for _, n := range h.voice.Users() {
		handles = append(handles, n)
	}
	own := names.Key(acc.Name)
	for _, n := range handles {
		if names.Key(n) != own && names.Alike(names.Looks(n), looks) {
			return "", "this is another user's name, or looks like it"
		}
	}
	return name, ""
}

// setDisplayName sets or clears ("") the user's display name; in a
// time-out it only clears. Everyone
// hears about a change; the user gets an answer also without one.
func (c *Conn) setDisplayName(id mumble.Identity, raw string) {
	h := c.hub
	refuse := func(why string) {
		c.send(map[string]any{"type": "error", "message": why, "about": "display-name"})
	}
	if h.voice == nil {
		refuse("display names need the built-in Mumble server")
		return
	}
	acc, ok := h.ownAccount(id)
	if !ok {
		refuse("only accounts can have a display name, not guests")
		return
	}
	name, why := h.checkDisplayName(acc, raw)
	if why != "" {
		refuse(why)
		return
	}
	h.statusMu.Lock()
	defer h.statusMu.Unlock()
	if _, ok := h.voice.Users()[id.UserID]; !ok { // deleted meanwhile
		refuse("only accounts can have a display name, not guests")
		return
	}
	// Not in a channel's time-out: that is only for the channel.
	if until, ok := h.voice.TimedOut(id.Session); ok && name != "" {
		refuse(timedOutText(until))
		return
	}
	switch err := h.store.SetDisplayName(id.UserID, name, h.now(), displayNameChanges, displayNameWindow); {
	case errors.Is(err, store.ErrTooManyChanges):
		refuse(fmt.Sprintf("a display name can change %d times per hour, try again later", displayNameChanges))
		return
	case err != nil:
		slog.Error("store a display name", "err", err)
		refuse("cannot store the display name")
		return
	}
	before := h.displayNames[id.UserID]
	h.syncDisplayNames()
	if v := h.displayNames[id.UserID]; v == before {
		v.Type, v.ID = "display-name", id.UserID
		c.send(v)
	}
}
