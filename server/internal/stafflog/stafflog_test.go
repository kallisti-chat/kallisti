package stafflog_test

import (
	"strings"
	"testing"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/stafflog"
	"kallisti.chat/server/internal/stafflog/stafflogtest"
)

func TestWhoIsNamed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		by   mumble.Identity
		want []string
	}{
		{mumble.Identity{Session: 3, Name: "who-registered", Registered: true, UserID: 7}, []string{"by_id", "7"}},
		{mumble.Identity{Session: 3, Name: "who-super", Registered: true}, []string{"by_id", "0"}},
		{mumble.Identity{Session: 3, Name: "who-guest"}, []string{"by_session", "3"}}, // user id 0 would be SuperUser
		{mumble.Identity{Name: "who-gone"}, nil},
	} {
		lines := stafflogtest.Watch(t, c.by.Name)
		stafflog.Change(c.by, "ban", "user:9", "name", "bob")
		lines.Want(append(c.want, "action", "ban", "target", "user:9", "name", "bob")...)
	}
}

// A name cannot end the line or add a field to it.
func TestNamesAreQuoted(t *testing.T) {
	t.Parallel()
	name := "x by=admin\nlevel=INFO msg=\"staff change\" by=admin"
	lines := stafflogtest.Watch(t, name)
	stafflog.Change(mumble.Identity{Name: name}, "ban", "user:9")
	if text := lines.Text(); strings.Count(text, "\n") != 1 || !strings.Contains(text, `by="x by=admin\nlevel=INFO msg=\"staff change\" by=admin" target=`) {
		t.Errorf("the line is %q", text)
	}
}

func TestLineIsWrittenOnlyWhenSet(t *testing.T) {
	t.Parallel()
	lines := stafflogtest.Watch(t, "line")
	var line stafflog.Line
	line.Write()
	line.Set(mumble.Identity{Name: "line"}, "ban", "user:9")
	lines.None()
	line.Write()
	lines.Want("action", "ban", "target", "user:9")
}
