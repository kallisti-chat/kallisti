package mumbled

import (
	"fmt"
	"regexp"
	"testing"
	"time"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/mumble/pb"
	"kallisti.chat/server/internal/stafflog/stafflogtest"
)

// staffTest is a server with a database and an admin whose lines are
// watched. Each test's admin has its own name, to tell their lines apart.
type staffTest struct {
	*Server
	t     *testing.T
	addr  string
	admin *testClient
	id    uint32
	lines *stafflogtest.Lines
}

// secret: an address, a certificate's hash, or what a test calls a secret.
var secret = regexp.MustCompile(`127\.0\.0\.1|[0-9a-fA-F]{40}|SECRET`)

func newStaffTest(t *testing.T, name string) *staffTest {
	t.Helper()
	s, addr := rolesServer(t)
	admin, id := registered(t, addr, name)
	if err := s.SetAdmin(superUser(t, addr).session, id, true); err != nil {
		t.Fatal(err)
	}
	l := &staffTest{Server: s, t: t, addr: addr, admin: admin, id: id, lines: stafflogtest.Watch(t, name)}
	t.Cleanup(func() {
		if text := l.lines.Text(); secret.MatchString(text) {
			t.Errorf("a secret in %q", text)
		}
	})
	return l
}

// logged: the admin's change worked and wrote this line, and only it.
func (l *staffTest) logged(err error, action, target string, extra ...string) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
	l.lines.Want(append(extra, "action", action, "by_id", fmt.Sprint(l.id), "target", target)...)
}

// unchanged: the request worked, but there was nothing to change.
func (l *staffTest) unchanged(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
	l.lines.None()
}

func (l *staffTest) refused(err error) {
	l.t.Helper()
	if err == nil {
		l.t.Fatal("not refused")
	}
	l.lines.None()
}

// failSaves makes the database refuse changes to this table.
func (l *staffTest) failSaves(table string) {
	l.t.Helper()
	for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
		if _, err := l.cfg.DB.db.Exec(`CREATE TRIGGER refuse_` + table + op + ` BEFORE ` + op + ` ON ` + table + ` BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
			l.t.Fatal(err)
		}
	}
}

// done waits until the server has handled all that the client sent: it
// reads the next message only after the change's line. Always nil.
func (c *testClient) done() error {
	c.t.Helper()
	c.send(mumble.TypePing, &pb.Ping{})
	c.expect(mumble.TypePing)
	return nil
}

// pause lets the limit on a client's messages (messageLimit) recover.
func pause() { time.Sleep(1100 * time.Millisecond) }
