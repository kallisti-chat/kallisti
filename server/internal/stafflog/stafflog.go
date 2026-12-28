// Package stafflog writes one line to the server's log per change by an
// admin or moderator: who changed what, always in the same form.
package stafflog

import (
	"fmt"
	"log/slog"
	"time"

	"kallisti.chat/server/internal/mumble"
)

// Message is every line's: a constant, since slog quotes values but not the
// message.
const Message = "staff change"

// Change logs a change that was made. target is "<kind>:<id>", or "server".
// extra: key, value pairs that say what changed. Never a token or its hash,
// an address, or what people wrote.
func Change(by mumble.Identity, action, target string, extra ...any) {
	args := []any{"action", action, "by", by.Name}
	switch {
	case by.Registered: // SuperUser is 0
		args = append(args, "by_id", by.UserID)
	case by.Session != 0:
		args = append(args, "by_session", by.Session)
	}
	slog.Info(Message, append(append(args, "target", target), extra...)...)
}

// Line is a change's line, written once the locks are free: defer Write
// before taking them, and Set it when the change is saved (once for each
// change, if there are several).
type Line struct{ writes []func() }

func (l *Line) Set(by mumble.Identity, action, target string, extra ...any) {
	l.writes = append(l.writes, func() { Change(by, action, target, extra...) })
}

// Write writes the line; nothing if it was not Set.
func (l *Line) Write() {
	for _, write := range l.writes {
		write()
	}
}

// User is a user as target. Without a registration only its connection's
// number tells it from others.
func User(u mumble.Identity) string {
	if u.Registered {
		return fmt.Sprintf("user:%d", u.UserID)
	}
	return fmt.Sprintf("guest-session:%d", u.Session)
}

// Duration is how long something lasts (0: for ever).
func Duration(d time.Duration) string {
	if d == 0 {
		return "forever"
	}
	return d.String()
}
