package sidecar

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kallisti.chat/server/internal/mumble"
)

// diskVoice's one admin is a session that the test can change.
type diskVoice struct {
	*fakeVoice
	admin atomic.Uint32
}

func (v *diskVoice) IsAdmin(session uint32) bool { return session == v.admin.Load() }

func diskHub(t *testing.T) (*Hub, *diskVoice) {
	h, v := newHub(t, "general"), &diskVoice{fakeVoice: &fakeVoice{}}
	v.admin.Store(1)
	h.SetVoice(v, "")
	return h, v
}

// queued reads the outbox and names the frames that matter here, in order.
func queued(t *testing.T, c *Conn) (s string) {
	t.Helper()
	for len(c.Outbox()) > 0 {
		switch m := next(t, c); {
		case m["type"] == "ready" || m["type"] == "resync":
			s += fmt.Sprint(m["type"], " ")
		case m["type"] == "disk" && m["on"] == true:
			s += fmt.Sprintf("on:%v/%v ", m["free"], m["reserve"])
		case m["type"] == "disk" && m["on"] == false && len(m) == 2: // off has no numbers
			s += "off "
		case m["type"] == "disk":
			t.Fatal(m)
		}
	}
	return s
}

func wantQueued(t *testing.T, c *Conn, want string) {
	t.Helper()
	if got := queued(t, c); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDiskWarning(t *testing.T) {
	h, _ := diskHub(t)
	admin, bob := readyAs(t, h, 1, "admin"), readyAs(t, h, 2, "bob")
	// Off again only above three times the reserve, on only below twice.
	for _, step := range []struct {
		free int64
		want string
	}{{200, ""}, {199, "on:199/100 "}, {300, "on:300/100 "}, {301, "off "}, {250, ""}} {
		h.DiskSpace(step.free, 100)
		wantQueued(t, admin, step.want)
	}
	empty(t, bob)
}

func TestDiskWarningAfterReady(t *testing.T) {
	h, _ := diskHub(t)
	h.DiskSpace(199, 100)
	admin, bob := readyAs(t, h, 1, "admin"), readyAs(t, h, 2, "bob")
	wantQueued(t, admin, "on:199/100 ")
	empty(t, bob)
	admin.Handle([]byte(`{"type":"resync"}`))
	wantQueued(t, admin, "ready on:199/100 ")
	// A full outbox loses the new numbers; the resync brings them.
	for range outboxSize + 1 {
		admin.send(map[string]any{"type": "filler"})
	}
	h.DiskSpace(150, 100)
	wantQueued(t, admin, "resync ")
	admin.Handle([]byte(`{"type":"resync"}`))
	wantQueued(t, admin, "ready on:150/100 ")
}

func TestDiskWarningFollowsTheRole(t *testing.T) {
	h, v := diskHub(t)
	before, after := readyAs(t, h, 1, "before"), readyAs(t, h, 2, "after")
	h.DiskSpace(199, 100)
	wantQueued(t, before, "on:199/100 ")
	v.admin.Store(2)
	h.RolesChanged()
	wantQueued(t, before, "off ")
	wantQueued(t, after, "on:199/100 ")
	h.RolesChanged()
	wantQueued(t, before, "")
}

// A login while the state changes: whichever comes first, the client must
// end up with the hub's state.
func TestDiskWarningLoginDuringChange(t *testing.T) {
	h, _ := diskHub(t)
	for round, start := 0, time.Now(); time.Since(start) < time.Second; round++ {
		c := h.Connect()
		var wg sync.WaitGroup
		wg.Go(func() { c.SetIdentity(mumble.Identity{Session: 1, Name: "admin"}) })
		wg.Go(func() { c.Handle([]byte(`{"type":"resync"}`)) })
		wg.Go(func() {
			for i := range 1 + round%4 {
				h.DiskSpace([]int64{199, 400}[(round/4+i)%2], 100)
			}
		})
		wg.Wait()
		frames := queued(t, c)
		on := false // as the client keeps it: a ready clears it
		for _, f := range strings.Fields(frames) {
			on = strings.HasPrefix(f, "on:")
		}
		if on != (h.disk != nil) || strings.Contains(frames, "resync") {
			t.Fatalf("round %d: hub %v, client got %q", round, h.disk != nil, frames)
		}
		c.Close()
	}
}

// A Murmur server: no admins are known.
func TestDiskWarningWithoutVoice(t *testing.T) {
	h := newHub(t, "general")
	c := ready(t, h, "alice")
	h.DiskSpace(1, 100)
	empty(t, c)
}
