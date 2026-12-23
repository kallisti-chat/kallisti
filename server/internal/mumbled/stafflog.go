package mumbled

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"kallisti.chat/server/internal/mumble"
)

// What the lines of package stafflog say about changes made here, by web
// and Mumble clients alike.

// identity is the user as its changes are logged. Under mu, and before the
// change: a kicked or renamed user is another one after it. nil: nobody.
func (u *User) identity() mumble.Identity {
	if u == nil {
		return mumble.Identity{}
	}
	return mumble.Identity{Session: u.Session, Name: u.Name, Registered: u.Registered, UserID: u.UserID}
}

// registration is a registered user, online or not, as a line's target.
func registration(id uint32) mumble.Identity { return mumble.Identity{Registered: true, UserID: id} }

func voiceTarget(channel uint32) string { return fmt.Sprintf("voice:%d", channel) }

// markSaved adds to a line's values that the change could not be saved: it
// holds until the server restarts (see notSaved).
func markSaved(saved bool, extra ...any) []any {
	if !saved {
		extra = append(extra, "saved", false)
	}
	return extra
}

// memberChanges is who was added and who removed: "+7", "-9" (with a
// prefix: "+admin:7").
func memberChanges(prefix string, was, is map[uint32]bool) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(is)) {
		if !was[id] {
			out = append(out, fmt.Sprintf("+%s%d", prefix, id))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(was)) {
		if !is[id] {
			out = append(out, fmt.Sprintf("-%s%d", prefix, id))
		}
	}
	return out
}

// joinChanges names 20: one ACL edit can change over a thousand, some 20 KB.
func joinChanges(changes []string) string {
	if n := len(changes) - 20; n > 0 {
		changes = append(changes[:20:20], fmt.Sprintf("and %d more", n))
	}
	return strings.Join(changes, " ")
}

// ownMembers are the users that a channel's own group makes members, in a
// new map: one who is also in its Remove list is none (see groupMember).
func (ch *Channel) ownMembers(group string) map[uint32]bool {
	out := map[uint32]bool{}
	if g := ch.Groups[group]; g != nil {
		for id := range g.Add {
			if !g.Remove[id] {
				out[id] = true
			}
		}
	}
	return out
}

// aclChanges compares a channel before and after an edit of its ACL:
// whether anything changed, and the roles given and taken. Never the
// entries or other groups by name: "#..." is an access token.
func aclChanges(old, ch *Channel) (roles []string, changed bool) {
	own := func(c *Channel) map[string]*Group {
		groups := maps.Clone(c.Groups)
		// Mumble also sends the inherited groups, empty.
		maps.DeleteFunc(groups, func(_ string, g *Group) bool {
			return g.Inherit && g.Inheritable && len(g.Add)+len(g.Remove) == 0
		})
		return groups
	}
	same := func(a, b *Group) bool {
		return a.Inherit == b.Inherit && a.Inheritable == b.Inheritable && maps.Equal(a.Add, b.Add) && maps.Equal(a.Remove, b.Remove)
	}
	changed = old.NoInheritACL != ch.NoInheritACL || !slices.Equal(old.ACLs, ch.ACLs) || !maps.EqualFunc(own(old), own(ch), same)
	for _, group := range []string{"admin", "moderator", channelModGroup} {
		roles = append(roles, memberChanges(group+":", old.ownMembers(group), ch.ownMembers(group))...)
	}
	return roles, changed
}

// banChanges counts the entries that a new ban list adds and removes.
func banChanges(old, list []BanEntry) (added, removed int) {
	now := time.Now()
	set := func(list []BanEntry) map[BanEntry]bool {
		out := map[BanEntry]bool{}
		for _, b := range list {
			if !b.expired(now) {
				b.Duration = b.Duration.Truncate(time.Second) // as Mumble sends it
				out[b] = true
			}
		}
		return out
	}
	was, is := set(old), set(list)
	for b := range is {
		if !was[b] {
			added++
		}
	}
	for b := range was {
		if !is[b] {
			removed++
		}
	}
	return added, removed
}
