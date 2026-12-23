package mumbled

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/mumble/pb"
	"kallisti.chat/server/internal/stafflog"
	"kallisti.chat/server/internal/stafflog/stafflogtest"
)

func TestStaffLogRoles(t *testing.T) {
	l := newStaffTest(t, "log-roles")
	_, bob := registered(t, l.addr, "log-bob")
	plain, _ := registered(t, l.addr, "log-roles-plain")
	plains := stafflogtest.Watch(t, "log-roles-plain")
	channel := l.admin.createChannel(0, "A", false)
	for _, c := range []struct {
		action, group string
		channel       uint32
		set           func(actor uint32, on bool) error
		extra         []string
	}{
		{"set-moderator", "moderator", 0, func(a uint32, on bool) error { return l.SetModerator(a, bob, on) }, nil},
		{"set-channel-moderator", channelModGroup, channel, func(a uint32, on bool) error { return l.SetChannelModerator(a, bob, channel, on) },
			[]string{"voice", fmt.Sprint(channel)}},
		{"set-admin", "admin", 0, func(a uint32, on bool) error { return l.SetAdmin(a, bob, on) }, nil},
	} {
		logged := func(on bool) {
			t.Helper()
			l.logged(c.set(l.admin.session, on), c.action, fmt.Sprintf("user:%d", bob),
				append(c.extra, "name", "log-bob", "on", fmt.Sprint(on))...)
		}
		l.refused(c.set(plain.session, true))
		plains.None()
		logged(true)
		l.unchanged(c.set(l.admin.session, true))
		if c.action == "set-admin" {
			l.refused(c.set(l.admin.session, false)) // SuperUser's alone
			continue
		}
		logged(false)
		// In both of a group's lists, a user is no member (see groupMember).
		l.mu.Lock()
		g := newGroup(c.group)
		g.Add[bob], g.Remove[bob] = true, true
		l.state.Channels[c.channel].Groups[c.group] = g
		l.mu.Unlock()
		logged(true)
	}
}

// By Mumble clients, which do not pass through Ban, and by the web.
func TestStaffLogBansAndKicks(t *testing.T) {
	l := newStaffTest(t, "log-bans")
	su := superUser(t, l.addr)
	// All connect before the first ban of their address.
	guests := []*testClient{dial(t, l.addr, "log-guest0"), dial(t, l.addr, "log-guest1"), dial(t, l.addr, "log-guest2")}
	plains := stafflogtest.Watch(t, "log-guest2")
	reg, regID := registered(t, l.addr, "log-reg")
	remove := func(c *testClient, m *pb.UserRemove) error {
		t.Helper()
		m.Reason = proto.String("SECRET")
		c.send(mumble.TypeUserRemove, m)
		return c.done()
	}
	target := func(i int) string { return fmt.Sprintf("guest-session:%d", guests[i].session) }

	l.unchanged(remove(l.admin, &pb.UserRemove{Session: proto.Uint32(su.session), Ban: proto.Bool(true)})) // refused
	l.unchanged(remove(guests[2], &pb.UserRemove{Session: proto.Uint32(guests[0].session)}))
	plains.None()
	l.refused(l.Ban(l.admin.session, su.session, "", time.Hour))

	l.logged(remove(l.admin, &pb.UserRemove{Session: proto.Uint32(guests[0].session)}), "kick", target(0), "name", "log-guest0")
	l.logged(remove(l.admin, &pb.UserRemove{Session: proto.Uint32(guests[1].session), Ban: proto.Bool(true), BanIp: proto.Bool(false), BanCertificate: proto.Bool(true)}),
		"ban", target(1), "name", "log-guest1", "duration", "forever", "address", "false", "certificate", "true")
	l.logged(l.Ban(l.admin.session, reg.session, "SECRET", time.Hour), "ban", fmt.Sprintf("user:%d", regID),
		"name", "log-reg", "duration", "1h0m0s", "address", "true", "certificate", "true")

	pause()
	l.admin.send(mumble.TypeBanList, &pb.BanList{Query: proto.Bool(true)})
	var list pb.BanList
	proto.Unmarshal(l.admin.expect(mumble.TypeBanList), &list)
	send := func(bans []*pb.BanList_BanEntry) error {
		t.Helper()
		l.admin.send(mumble.TypeBanList, &pb.BanList{Bans: bans})
		return l.admin.done()
	}
	l.unchanged(send(list.Bans)) // as Mumble got it
	pause()
	l.logged(send(nil), "set-ban-list", "server", "added", "0", "removed", fmt.Sprint(len(list.Bans)), "total", "0")
}

func TestStaffLogTimeouts(t *testing.T) {
	l := newStaffTest(t, "log-timeouts")
	guest := dial(t, l.addr, "log-guest")
	channel := l.admin.createChannel(0, "A", false)
	target := fmt.Sprintf("guest-session:%d", guest.session)
	l.refused(l.SetTimeout(guest.session, l.admin.session, time.Hour))
	l.logged(l.SetTimeout(l.admin.session, guest.session, time.Hour), "time-out", target, "name", "log-guest", "on", "true", "duration", "1h0m0s")
	l.logged(l.SetTimeout(l.admin.session, guest.session, 0), "time-out", target, "name", "log-guest", "on", "false")
	l.logged(l.SetChannelTimeout(l.admin.session, guest.session, channel, time.Minute), "channel-time-out", target,
		"name", "log-guest", "voice", fmt.Sprint(channel), "on", "true", "duration", "1m0s")
}

func TestStaffLogACL(t *testing.T) {
	l := newStaffTest(t, "log-acl")
	_, bob := registered(t, l.addr, "log-bob")
	plain := dial(t, l.addr, "log-acl-plain")
	plains := stafflogtest.Watch(t, "log-acl-plain")
	a, temp := l.admin.createChannel(0, "A", false), l.admin.createChannel(0, "Temp", true)
	send := func(c *testClient, m *pb.ACL) error {
		t.Helper()
		c.send(mumble.TypeACL, m)
		return c.done()
	}
	// As Mumble does it: ask, edit, and send back the channel's own entries.
	pause()
	l.admin.send(mumble.TypeACL, &pb.ACL{ChannelId: proto.Uint32(a), Query: proto.Bool(true)})
	m := &pb.ACL{}
	if err := proto.Unmarshal(l.admin.expect(mumble.TypeACL), m); err != nil {
		t.Fatal(err)
	}
	m.Query = nil
	m.Acls = slices.DeleteFunc(m.Acls, func(a *pb.ACL_ChanACL) bool { return a.GetInherited() })
	l.unchanged(send(l.admin, m))
	m.Acls = append(m.Acls, chanACL("#SECRET", true, false, Enter, 0))
	m.Groups = append(m.Groups, &pb.ACL_ChanGroup{Name: proto.String(channelModGroup), Add: []uint32{bob}})
	pause()
	l.logged(send(l.admin, m), "set-acl", voiceTarget(a), "inherit", "true", "roles", fmt.Sprintf("+channelmod:%d", bob))
	send(plain, &pb.ACL{ChannelId: proto.Uint32(a)})
	plains.None()
	l.unchanged(send(l.admin, &pb.ACL{ChannelId: proto.Uint32(temp), InheritAcls: proto.Bool(false)}))
}

func TestACLChangesNamesRoles(t *testing.T) {
	channel := func(add, remove []uint32) *Channel {
		g := newGroup("admin")
		for _, id := range add {
			g.Add[id] = true
		}
		for _, id := range remove {
			g.Remove[id] = true
		}
		return &Channel{Groups: map[string]*Group{"admin": g}}
	}
	many := make([]uint32, 22)
	for i := range many {
		many[i] = uint32(i)
	}
	for _, c := range []struct {
		old, now *Channel
		want     string
	}{
		{channel(nil, nil), channel([]uint32{7}, []uint32{7}), ""}, // no member (see groupMember)
		{channel([]uint32{7}, []uint32{7}), channel([]uint32{7}, nil), "+admin:7"},
		{channel([]uint32{7, 8}, nil), channel([]uint32{7, 9}, []uint32{7}), "+admin:9 -admin:7 -admin:8"},
	} {
		if roles, changed := aclChanges(c.old, c.now); !changed || joinChanges(roles) != c.want {
			t.Errorf("roles %q, changed %v, want %q", roles, changed, c.want)
		}
	}
	roles, _ := aclChanges(channel(nil, nil), channel(many, nil))
	if text := joinChanges(roles); !strings.HasSuffix(text, "+admin:19 and 2 more") {
		t.Errorf("roles %q", text)
	}
}

func TestStaffLogRegistrations(t *testing.T) {
	l := newStaffTest(t, "log-users")
	bob := dialAs(t, l.addr, dialOpts{name: "log-bob", cert: clientCert(t)})
	bobs := stafflogtest.Watch(t, "log-bob")
	l.admin.send(mumble.TypeUserState, &pb.UserState{Session: proto.Uint32(bob.session), UserId: proto.Uint32(0)})
	bobID := waitForUserID(t, l.admin, bob.session)
	target := stafflog.User(registration(bobID))
	l.logged(l.admin.done(), "register-user", target, "name", "log-bob")

	carols := stafflogtest.Watch(t, "log-carol")
	c, carol := registered(t, l.addr, "log-carol")
	c.done()
	carols.None() // by themselves
	edit := func(c *testClient, users ...*pb.UserList_User) error {
		t.Helper()
		c.send(mumble.TypeUserList, &pb.UserList{Users: users})
		return c.done()
	}
	rename := &pb.UserList_User{UserId: proto.Uint32(bobID), Name: proto.String("Bobby")}
	edit(bob, rename)
	bobs.None() // refused
	l.logged(edit(l.admin, rename), "rename-user", target, "name", "log-bob", "to", "Bobby")
	l.unchanged(edit(l.admin, rename))
	// One line for each user.
	before := l.lines.Text()
	edit(l.admin, &pb.UserList_User{UserId: proto.Uint32(bobID)}, &pb.UserList_User{UserId: proto.Uint32(9999)}, &pb.UserList_User{UserId: proto.Uint32(carol)})
	text := strings.TrimPrefix(l.lines.Text(), before)
	if strings.Count(text, "\n") != 2 || strings.Count(text, "action=delete-user") != 2 || !strings.Contains(text, "name=Bobby") || !strings.Contains(text, "name=log-carol") {
		t.Errorf("lines %q", text)
	}
}

func TestStaffLogChannelAccess(t *testing.T) {
	l := newStaffTest(t, "log-access")
	_, bob := registered(t, l.addr, "log-bob")
	plain := dial(t, l.addr, "log-access-plain")
	voice := l.admin.createChannel(0, "A", false)
	texts, err := l.SyncTextChannels([]TextMirror{{Name: "general"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		action  string
		channel uint32
		set     func(actor, channel uint32, on bool, users []uint32) error
		who     []string
	}{
		{"set-private", voice, l.SetPrivate, []string{"members", fmt.Sprintf("+%d", bob)}},
		{"set-listen-only", voice, l.SetListenOnly, []string{"count", "1"}},
		{"set-read-only", texts[0], l.SetReadOnlyChannel, []string{"count", "1"}},
	} {
		set := func(on bool) error { return c.set(l.admin.session, c.channel, on, []uint32{bob}) }
		l.refused(c.set(plain.session, c.channel, true, nil))
		l.unchanged(set(false))
		l.logged(set(true), c.action, voiceTarget(c.channel), append(c.who, "on", "true")...)
		l.unchanged(set(true))
		l.logged(set(false), c.action, voiceTarget(c.channel), "on", "false")
	}
}

// Entries that a Mumble client changed are put back: that gives or takes
// rights, also with the same members.
func TestStaffLogEntriesPutBack(t *testing.T) {
	l := newStaffTest(t, "log-entries")
	_, bob := registered(t, l.addr, "log-bob")
	for i, c := range []struct {
		action string
		set    func(channel uint32) error
		edit   func(acls []ACL) []ACL
		want   []string
	}{
		{"set-private", func(ch uint32) error { return l.SetPrivate(l.admin.session, ch, true, []uint32{bob}) },
			func(acls []ACL) []ACL { return acls[:1] }, nil}, // not even bob may enter
		{"set-listen-only", func(ch uint32) error { return l.SetListenOnly(l.admin.session, ch, true, []uint32{bob}) },
			func(acls []ACL) []ACL { acls[0].ApplySubs = true; return acls }, []string{"count", "1"}},
		{"set-channel-moderator", func(ch uint32) error { return l.SetChannelModerator(l.admin.session, bob, ch, true) },
			func([]ACL) []ACL { return nil }, []string{"name", "log-bob"}},
	} {
		channel := l.admin.createChannel(0, fmt.Sprint("C", i), false)
		target, want := voiceTarget(channel), append(c.want, "on", "true")
		if c.action == "set-channel-moderator" {
			target, want = fmt.Sprintf("user:%d", bob), append(want, "voice", fmt.Sprint(channel))
		}
		l.mu.Lock()
		l.state.Channels[channel].ACLs = nil // the creator's own
		l.mu.Unlock()
		first := want
		if c.action == "set-private" {
			first = append(first, "members", fmt.Sprintf("+%d", bob))
		}
		l.logged(c.set(channel), c.action, target, first...)
		l.unchanged(c.set(channel))
		l.mu.Lock()
		l.state.Channels[channel].ACLs = c.edit(l.state.Channels[channel].ACLs)
		l.mu.Unlock()
		l.logged(c.set(channel), c.action, target, want...)
		l.unchanged(c.set(channel))
	}
}

// The account is gone when its registration cannot be removed after it.
func TestStaffLogHalfDeletedAccount(t *testing.T) {
	db := testDB(t)
	setAdminPassword(db, "admin")
	s, addr := startServerAndListen(t, "127.0.0.1", Config{DB: db,
		ReservedName:  func(name string) bool { return name == "log-alice" },
		DeleteAccount: func(_, _ string) error { return nil },
	}, nil)
	alice, _ := db.RegisterUser("log-alice", "aaa")
	bob, _ := db.RegisterUser("log-bob", "bbb") // without an account
	su := superUser(t, addr)
	lines := stafflogtest.Watch(t, "SuperUser")
	(&staffTest{Server: s, t: t}).failSaves("mumble_users")
	su.send(mumble.TypeUserList, &pb.UserList{Users: []*pb.UserList_User{{UserId: proto.Uint32(bob)}, {UserId: proto.Uint32(alice)}}})
	su.done()
	lines.Want("action", "delete-account", "by_id", "0", "target", fmt.Sprintf("user:%d", alice), "name", "log-alice", "registered", "true")
}

// The change holds until a restart, and the line says so.
func TestStaffLogChangesThatAreNotSaved(t *testing.T) {
	l := newStaffTest(t, "log-unsaved")
	bob, bobID := registered(t, l.addr, "log-bob")
	channel := l.admin.createChannel(0, "A", false)
	l.admin.done()
	user, voice, a := fmt.Sprintf("user:%d", bobID), voiceTarget(channel), l.admin.session
	for _, table := range []string{"mumble_channels", "mumble_bans", "mumble_timeouts"} {
		l.failSaves(table)
	}
	l.logged(l.SetPrivate(a, channel, true, nil), "set-private", voice, "on", "true", "saved", "false")
	l.logged(l.SetListenOnly(a, channel, true, nil), "set-listen-only", voice, "on", "true", "count", "0", "saved", "false")
	l.logged(l.SetChannelModerator(a, bobID, channel, true), "set-channel-moderator", user,
		"name", "log-bob", "voice", fmt.Sprint(channel), "on", "true", "saved", "false")
	l.logged(l.SetModerator(a, bobID, true), "set-moderator", user, "name", "log-bob", "on", "true", "saved", "false")
	l.logged(l.SetTimeout(a, bob.session, time.Hour), "time-out", user, "name", "log-bob", "on", "true", "duration", "1h0m0s", "saved", "false")
	l.logged(l.Ban(a, bob.session, "", 0), "ban", user,
		"name", "log-bob", "duration", "forever", "address", "true", "certificate", "true", "saved", "false")
}
