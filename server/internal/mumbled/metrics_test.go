package mumbled

import (
	"net/netip"
	"testing"

	"google.golang.org/protobuf/proto"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/mumble/pb"
)

func checkCounts(t *testing.T, s *Server, online, voice int) {
	t.Helper()
	if o, v := s.Counts(); o != online || v != voice {
		t.Errorf("online %d, in voice %d; want %d, %d", o, v, online, voice)
	}
}

func TestCounts(t *testing.T) {
	s, addr, general := lobbyServer(t)
	mirrors, err := s.SyncTextChannels([]TextMirror{{Name: "general"}})
	if err != nil {
		t.Fatal(err)
	}
	checkCounts(t, s, 0, 0)
	a := aliceTab(t, s, "203.0.113.1")
	checkCounts(t, s, 1, 0) // in the lobby
	a.move(a.session, general)
	a.waitForMove(a.session, general)
	checkCounts(t, s, 1, 1)
	aliceTab(t, s, "203.0.113.1").sync()
	checkCounts(t, s, 1, 1) // a second tab, text-only
	guest := dial(t, addr, "carol")
	checkCounts(t, s, 2, 1)
	guest.move(guest.session, mirrors[0])
	guest.waitForMove(guest.session, mirrors[0])
	checkCounts(t, s, 2, 1)
}

func TestCountsRootWithoutALobby(t *testing.T) {
	s, addr := startServerAndListen(t, "127.0.0.1", Config{}, nil)
	dial(t, addr, "carol")
	checkCounts(t, s, 1, 1)
}

func TestLoginsAreCounted(t *testing.T) {
	login := func(name, pw string) (*WebAccount, bool) { return nil, name != "alice" }
	s, addr := startServerAndListen(t, "127.0.0.1", Config{DB: testDB(t), Password: "letmein", AccountLogin: login}, nil)
	check := func(failed, limited int64) {
		t.Helper()
		if f, l := s.FailedLogins.Load(), s.LoginsLimited.Load(); f != failed || l != limited {
			t.Fatalf("failed %d, limited %d; want %d, %d", f, l, failed, limited)
		}
	}
	refused := func(name string, want pb.Reject_RejectType) {
		t.Helper()
		c, err := tryDialWith(t, addr, dialOpts{name: name, password: "wrong"})
		if err != nil {
			t.Fatal(err)
		}
		var r pb.Reject
		proto.Unmarshal(c.expect(mumble.TypeReject), &r)
		if r.GetType() != want {
			t.Fatalf("reject %v", &r)
		}
	}
	// The web side counts its own.
	if _, ok := s.CheckPassword(netip.MustParseAddr("203.0.113.1"), "alice", "wrong"); ok {
		t.Fatal("wrong password accepted")
	}
	check(0, 0)
	refused("guest", pb.Reject_WrongServerPW)
	check(1, 0)
	refused("alice", pb.Reject_WrongUserPW)
	check(2, 0)
	for range maxLoginFailures - 2 {
		refused("guest", pb.Reject_WrongServerPW)
	}
	refused("guest", pb.Reject_None) // locked out
	check(maxLoginFailures, 1)
}
