package sidecar

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"kallisti.chat/server/internal/push"
	"kallisti.chat/server/internal/store"
)

func (f *fakeVoice) UserIsAdmin(user uint32) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.admins, user) && !f.banned[user]
}

// diskPushHub is pushHub (mod 10 in the web app; bob 20 and alice 40 not)
// and who got the disk warning since the last call of the returned check.
func diskPushHub(t *testing.T) (*Hub, *fakeVoice, func(what string, want ...string)) {
	h, v, _, _, _ := pushHub(t)
	var got []string
	h.Push = func(name string, n push.Note) {
		if n.Body != "The server's disk is nearly full" || n.URL != "/" || n.Channel != 0 || n.Parent != 0 {
			t.Errorf("note %+v", n)
		}
		got = append(got, name)
	}
	return h, v, func(what string, want ...string) {
		t.Helper()
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", what, got, want)
		}
		got = nil
		drain(h.all()...)
	}
}

func TestDiskPushOnce(t *testing.T) {
	h, v, check := diskPushHub(t)
	v.admins = []uint32{20}
	at := func(free int64, want ...string) {
		t.Helper()
		h.DiskSpace(free, 100)
		check("free "+strconv.FormatInt(free, 10), want...)
	}
	at(199) // a restart loop must not push each time
	at(199, "bob")
	at(199)
	at(250) // still on up to three times the reserve
	at(199)
	at(199)
	at(301)
	at(199)
	at(199, "bob")
}

func TestDiskPushTo(t *testing.T) {
	h, v, check := diskPushHub(t)
	full := func(what string, want ...string) {
		t.Helper()
		for _, free := range []int64{301, 199, 199} {
			h.DiskSpace(free, 100)
		}
		check(what, want...)
	}
	// bob is online in a Mumble client only, mod in the web app too.
	v.setOnline(map[uint32]OnlineUser{10: {"mod", 1}, 20: {"bob", 2}})
	v.admins = []uint32{10, 20, 40}
	full("admins not in the web app", "alice", "bob")
	h.store.SetUserStatus(40, store.UserStatus{Status: "dnd"})
	full("do not disturb", "bob")
	h.store.SetUserStatus(40, store.UserStatus{})
	v.banned = map[uint32]bool{40: true}
	full("banned", "bob")
	v.banned, v.admins, v.mods = nil, nil, []uint32{40}
	full("a moderator and a member")
	h.Push = nil // push is off
	full("no push")
}

// A queued push asks again before it goes, like those for messages.
func TestDiskPushChecksAgain(t *testing.T) {
	h, v, _ := diskPushHub(t)
	v.admins = []uint32{40}
	var got []push.Note
	h.Push = func(_ string, n push.Note) { got = append(got, n) }
	h.DiskSpace(199, 100)
	h.DiskSpace(199, 100)
	if len(got) != 1 || got[0].Allowed == nil || !got[0].Allowed() {
		t.Fatalf("got %+v", got)
	}
	v.admins = nil
	if got[0].Allowed() {
		t.Error("no admin since")
	}
	v.admins = []uint32{40, 50}
	h.PushUser = func(string) (uint32, bool) { return 50, true } // a new account with the name
	if got[0].Allowed() {
		t.Error("the account is another user's")
	}
}

type diskPushSender chan string

func (s diskPushSender) Send(_ context.Context, _ store.PushSubscription, payload []byte, topic string) (int, error) {
	s <- topic + " " + string(payload)
	return 201, nil
}

// The note has no chat and no author: the push service takes it anyway.
func TestDiskPushSent(t *testing.T) {
	h, v, _, _, _ := pushHub(t)
	v.admins = []uint32{20}
	sent := make(diskPushSender, 9)
	svc := &push.Service{Store: h.store, Sender: sent, Now: h.now}
	svc.Start(1, 9)
	defer svc.Stop()
	h.Push = svc.Notify
	h.DiskSpace(199, 100)
	h.DiskSpace(199, 100)
	select {
	case got := <-sent:
		if got != `chat-0 {"body":"The server's disk is nearly full","url":"/","tag":"chat-0"}` {
			t.Error(got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing sent")
	}
}

// With a Murmur server no admins are known.
func TestDiskPushNoVoice(t *testing.T) {
	h := newHub(t, "general")
	h.Push = func(name string, _ push.Note) { t.Error("pushed to", name) }
	h.DiskSpace(199, 100)
	h.DiskSpace(199, 100)
}
