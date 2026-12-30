package sidecar

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/names"
	"kallisti.chat/server/internal/store"
)

func addAccount(t *testing.T, h *Hub, name string, temporary bool) {
	t.Helper()
	if _, err := h.store.CreateAccount(store.Account{Name: name, Temporary: temporary, CertPEM: []byte("c"), KeyPEM: []byte("k")}, clock, ""); err != nil {
		t.Fatal(err)
	}
}

// nameHub has the accounts lain (10), bob (20), a guest account (30), an
// account from another server (40), a Mumble registration without an
// account (50, carol) and an account that never connected (dave).
func nameHub(t *testing.T) (*Hub, *fakeVoice) {
	t.Helper()
	h := newHub(t, "general")
	for _, n := range []string{"lain", "bob", "alice@chat.example.org", "dave"} {
		addAccount(t, h, n, false)
	}
	addAccount(t, h, "guest-1", true)
	v := &fakeVoice{names: map[uint32]string{10: "lain", 20: "bob", 30: "guest-1", 40: "alice@chat.example.org", 50: "carol"}}
	h.PushUser = func(name string) (uint32, bool) {
		if names.Key(name) == "carol" {
			return 0, false
		}
		for id, n := range v.Users() {
			if names.Key(n) == names.Key(name) {
				return id, true
			}
		}
		return 0, false
	}
	h.SetVoice(v, "")
	return h, v
}

func joinUser(t *testing.T, h *Hub, session, id uint32, name string) *Conn {
	t.Helper()
	c := joinAs(t, h, mumble.Identity{Session: session, Name: name, Registered: true, UserID: id})
	c.limit = rate.NewLimiter(rate.Inf, 1) // only the limit on names counts here
	return c
}

func setName(c *Conn, name string) {
	raw, _ := json.Marshal(map[string]any{"type": "set-display-name", "name": name})
	c.Handle(raw)
}

func expectName(t *testing.T, c *Conn, id float64, name string, showHandle bool) {
	t.Helper()
	want := map[string]any{"type": "display-name", "id": id, "name": name, "showHandle": showHandle}
	if m := next(t, c); !reflect.DeepEqual(m, want) {
		t.Fatalf("got %v, want %v", m, want)
	}
}

func expectRefused(t *testing.T, c *Conn, what string) {
	t.Helper()
	if m := next(t, c); m["type"] != "error" || m["about"] != "display-name" {
		t.Fatalf("%s: %v", what, m)
	}
}

// readyNames is displayNames in a new connection's ready.
func readyNames(t *testing.T, h *Hub) []any {
	t.Helper()
	c := h.Connect()
	defer c.Close()
	c.SetIdentity(mumble.Identity{Session: 99, Name: "visitor"})
	list, ok := next(t, c)["displayNames"].([]any)
	if !ok {
		t.Fatal("no displayNames in ready")
	}
	return list
}

func TestDisplayNameReachesEveryone(t *testing.T) {
	h, v := nameHub(t)
	if list := readyNames(t, h); len(list) != 0 {
		t.Fatalf("before any: %v", list)
	}
	lain, guest := joinUser(t, h, 1, 10, "lain"), ready(t, h, "someone")
	setName(lain, " Lain  Iwakura ")
	expectName(t, lain, 10, "Lain Iwakura", false)
	expectName(t, guest, 10, "Lain Iwakura", false)
	setName(lain, "Lain Iwakura") // no change: only an answer
	expectName(t, lain, 10, "Lain Iwakura", false)
	empty(t, guest)
	// Later clients get it with ready, also while lain is offline, and
	// after a restart.
	want := []any{map[string]any{"id": 10.0, "name": "Lain Iwakura", "showHandle": false}}
	lain.Close()
	if list := readyNames(t, h); !reflect.DeepEqual(list, want) {
		t.Fatalf("offline: %v", list)
	}
	guest.Handle([]byte(`{"type":"resync"}`))
	if m := next(t, guest); !reflect.DeepEqual(m["displayNames"], want) {
		t.Fatalf("resync: %v", m["displayNames"])
	}
	again, err := NewHub(h.store, h.now)
	if err != nil {
		t.Fatal(err)
	}
	again.PushUser = h.PushUser
	again.SetVoice(v, "")
	if list := readyNames(t, again); !reflect.DeepEqual(list, want) {
		t.Fatalf("restart: %v", list)
	}
	// Cleared.
	lain = joinUser(t, h, 2, 10, "lain")
	setName(lain, "")
	expectName(t, lain, 10, "", false)
	expectName(t, guest, 10, "", false)
	if list := readyNames(t, h); len(list) != 0 {
		t.Fatalf("cleared: %v", list)
	}
	setName(lain, " ")
	expectName(t, lain, 10, "", false)
	empty(t, guest)
}

func TestWhoMayHaveADisplayName(t *testing.T) {
	h, v := nameHub(t)
	for what, id := range map[string]mumble.Identity{
		"a guest":                              {Session: 2, Name: "someone"},
		"a guest with an account's name":       {Session: 3, Name: "lain"},
		"a guest account":                      {Session: 4, Name: "guest-1", Registered: true, UserID: 30},
		"a registration without an account":    {Session: 5, Name: "carol", Registered: true, UserID: 50},
		"another registration with the name":   {Session: 6, Name: "lain", Registered: true, UserID: 60},
		"a registration that is gone (delete)": {Session: 7, Name: "dave", Registered: true, UserID: 70},
	} {
		c := joinAs(t, h, id)
		setName(c, "Someone Else")
		expectRefused(t, c, what)
		c.Close()
	}
	// Deleted between the check and the change.
	bob := joinUser(t, h, 8, 20, "bob")
	h.PushUser = func(string) (uint32, bool) { return 20, true }
	delete(v.names, 20)
	setName(bob, "Bobby")
	expectRefused(t, bob, "deleted meanwhile")
	if list, _ := h.store.DisplayNames(); len(list) != 0 {
		t.Fatalf("stored %v", list)
	}
	// Without the built-in server there are none.
	plain := newHub(t, "general")
	c := joinUser(t, plain, 1, 10, "lain")
	setName(c, "Lain Iwakura")
	expectRefused(t, c, "no built-in server")
}

func TestRefusedDisplayNames(t *testing.T) {
	h, _ := nameHub(t)
	bob := joinUser(t, h, 1, 20, "bob")
	for _, name := range []string{
		"lain", "LAIN", "l\u0430in", "L\u0410IN", "Iain", "I\u0430in", "@lain", "l\u0430in ", "carol", "dave", "guest-1", // others' handles
		"alice@chat.example.org", "\u0430lice@chat.example.org",
		"admin", "ADMIN", "aDmIn", "ADMlN", "ADM\u0406N", "SuperUser", "m\u043ed", "Kallisti", "here", // reserved
		"la\u200bin", "la\nin", "x\u202ey", strings.Repeat("a", 33), "\u3164", // not a name
		"Mira Quartz @mira", "Mira Quartz (@mira)", "Mira Quartz \uff20mira", "Mira Quartz \ufe6bmira", "@bob", "zoe@social.example", "e\u0301\u0301\u0301\u0301\u0301",
	} {
		setName(bob, name)
		expectRefused(t, bob, name)
	}
	bob.Handle([]byte(`{"type":"set-display-name","name":7}`))
	if m := next(t, bob); m["type"] != "error" {
		t.Fatalf("a number: %v", m)
	}
	if list, _ := h.store.DisplayNames(); len(list) != 0 {
		t.Fatalf("stored %v", list)
	}
	// The own handle in other letters is fine; as it is, it is none.
	setName(bob, "Bob")
	expectName(t, bob, 20, "Bob", false)
	setName(bob, "bob")
	expectName(t, bob, 20, "", false)
	// Refused names do not count, so there are four changes left.
	for i := range displayNameChanges - 1 {
		name := fmt.Sprint("Bob number ", i)
		setName(bob, name)
		expectName(t, bob, 20, name, false)
	}
	setName(bob, "Bobby")
	expectRefused(t, bob, "too many changes")
	setName(bob, "")
	expectName(t, bob, 20, "", false)
	h.now = func() time.Time { return clock.Add(displayNameWindow) }
	setName(bob, "Bobby")
	expectName(t, bob, 20, "Bobby", false)
}

// i and l are different letters, but a capital I looks like an l. With each
// handle as the other's: the handle and the name set in both directions.
func TestCapitalIInHandles(t *testing.T) {
	h, v := nameHub(t)
	bob := joinUser(t, h, 1, 20, "bob")
	for _, c := range []struct {
		handle, name string
		free         bool
	}{
		{"ali", "All", true}, {"All", "ali", true}, {"ali", "ALI", false}, {"ALI", "ali", false},
		{"lain", "Iain", false}, {"Iain", "lain", false}, {"lain", "LAIN", false}, {"LAIN", "lain", false}, {"LAIN", "Iain", false}, {"Iain", "LAIN", false},
		{"lain", "I\u0430in", false}, {"I\u0430in", "lain", false}, {"lain", "L\u0410IN", false}, {"L\u0410IN", "lain", false},
	} {
		v.names = map[uint32]string{20: "bob", 60: c.handle} // a Mumble registration
		if err := h.store.DeleteAccount(1); err != nil {     // lain
			t.Fatal(err)
		}
		if err := h.store.ForgetDisplayName(20); err != nil { // and its limit
			t.Fatal(err)
		}
		h.UserChanged(60, c.handle)
		for len(bob.Outbox()) > 0 {
			next(t, bob)
		}
		setName(bob, c.name)
		if m := next(t, bob); (m["type"] == "display-name") != c.free {
			t.Errorf("handle %q, name %q: %v", c.handle, c.name, m)
		}
		// The name first, then the handle: allowed, and shown with it.
		delete(v.names, 60)
		h.UserChanged(60, "")
		if err := h.store.SetDisplayName(20, c.name, clock, 9, displayNameWindow); err != nil {
			t.Fatal(err)
		}
		v.names[60] = c.handle
		h.UserChanged(60, c.handle)
		if got := h.displayNames[20]; got.Name != c.name || got.ShowHandle == c.free {
			t.Errorf("name %q, then handle %q: %+v", c.name, c.handle, got)
		}
		if _, both := h.displayNames[60]; both == c.free {
			t.Errorf("name %q, then handle %q: the handle's user is told %v", c.name, c.handle, both)
		}
	}
}

func TestNoNewDisplayNameInATimeOut(t *testing.T) {
	h, v := nameHub(t)
	bob := joinUser(t, h, 2, 20, "bob")
	setName(bob, "Bobby")
	expectName(t, bob, 20, "Bobby", false)
	// A channel's time-out is only for the channel.
	v.mu.Lock()
	v.chanTimeouts = map[[2]uint32]time.Time{{2, 1}: clock.Add(time.Hour)}
	v.mu.Unlock()
	setName(bob, "Bobby 2")
	expectName(t, bob, 20, "Bobby 2", false)
	if err := v.SetTimeout(1, 2, time.Hour); err != nil {
		t.Fatal(err)
	}
	setName(bob, "Rude")
	expectRefused(t, bob, "timed out")
	if list, _ := h.store.DisplayNames(); list[20] != "Bobby 2" {
		t.Fatalf("stored %v", list)
	}
	setName(bob, "")
	expectName(t, bob, 20, "", false)
	setName(bob, "Rude")
	expectRefused(t, bob, "timed out, after clearing")
	if err := v.SetTimeout(1, 2, 0); err != nil {
		t.Fatal(err)
	}
	setName(bob, "Bob again")
	expectName(t, bob, 20, "Bob again", false)
}

// An account from another server keeps its name@host as the handle.
func TestDisplayNameOfARemoteAccount(t *testing.T) {
	h, _ := nameHub(t)
	alice := joinUser(t, h, 1, 40, "alice@chat.example.org")
	setName(alice, "lain")
	expectRefused(t, alice, "a local handle")
	setName(alice, "Alice@chat.example.org")
	expectRefused(t, alice, "an @ sign")
	setName(alice, "alice@chat.example.org") // the own handle: none
	expectName(t, alice, 40, "", false)
	setName(alice, "alice") // no account here has it
	expectName(t, alice, 40, "alice", false)
	setName(alice, "Alice (@alice)")
	expectRefused(t, alice, "an @ sign")
	setName(alice, " alice@chat.example.org ") // clears it
	expectName(t, alice, 40, "", false)
	setName(alice, "alice")
	expectName(t, alice, 40, "alice", false)
	setName(alice, "")
	expectName(t, alice, 40, "", false)
	setName(alice, "alice")
	expectName(t, alice, 40, "alice", false)
	say(t, h, alice, "hi")
	hist, _ := h.store.History(h.channels[0].ID, 0, 1)
	if hist[0].Author != "alice@chat.example.org" {
		t.Fatalf("author %q", hist[0].Author)
	}
	// A local alice comes later: allowed, and both show their handle.
	addAccount(t, h, "alice", false)
	h.voice.(*fakeVoice).names[60] = "alice"
	h.UserChanged(60, "alice")
	if m := next(t, alice); m["type"] != "member" {
		t.Fatalf("got %v", m)
	}
	got := map[float64]map[string]any{}
	for range 2 {
		m := next(t, alice)
		got[m["id"].(float64)] = m
	}
	if got[40]["name"] != "alice" || got[40]["showHandle"] != true || got[60]["name"] != "" || got[60]["showHandle"] != true {
		t.Fatalf("got %v", got)
	}
}

func TestShowHandle(t *testing.T) {
	handles := map[uint32]string{1: "lain", 2: "bob", 3: "carol", 4: "1ain", 5: "eve", 6: "Ian"}
	for _, c := range []struct {
		what    string
		display map[uint32]string
		want    map[uint32]bool // shown some other way than by the handle alone; showHandle
	}{
		{"none", nil, map[uint32]bool{}}, // also lain and 1ain stay as they are
		{"one", map[uint32]string{2: "Bobby"}, map[uint32]bool{2: false}},
		{"the own handle", map[uint32]string{2: "BOB"}, map[uint32]bool{2: false}},
		{"the same twice", map[uint32]string{2: "Sam", 3: "Sam", 5: "Eve"}, map[uint32]bool{2: true, 3: true, 5: false}},
		{"lookalikes", map[uint32]string{2: "Sam", 3: "S\u0430m"}, map[uint32]bool{2: true, 3: true}},
		{"a newer handle", map[uint32]string{2: "Eve"}, map[uint32]bool{2: true, 5: true}},
		{"a newer handle, shown as another name", map[uint32]string{2: "Eve", 5: "Eva"}, map[uint32]bool{2: true, 5: false}},
		{"a user who is gone", map[uint32]string{2: "Sam", 9: "Sam"}, map[uint32]bool{2: false}},
		{"i is not l", map[uint32]string{2: "Sall", 3: "Sali"}, map[uint32]bool{2: false, 3: false}},
		{"a capital I is both", map[uint32]string{2: "SaIl", 3: "Sall", 5: "sail"}, map[uint32]bool{2: true, 3: true, 5: true}},
		{"capitals", map[uint32]string{2: "SALI", 3: "sali"}, map[uint32]bool{2: true, 3: true}},
		{"the own handle in capitals", map[uint32]string{5: "EVE", 3: "CAROL"}, map[uint32]bool{3: false, 5: false}},
		{"a handle with a capital I", map[uint32]string{2: "Lan"}, map[uint32]bool{2: true, 6: true}},
		{"the own handle with a capital I", map[uint32]string{6: "IAN"}, map[uint32]bool{6: false}},
		{"a handle seen as l", map[uint32]string{2: "Iain"}, map[uint32]bool{1: true, 2: true, 4: true}},
	} {
		got := map[uint32]bool{}
		for id, v := range displayNames(handles, c.display) {
			got[id] = v.ShowHandle
			if v.ID != id || v.Name != c.display[id] {
				t.Errorf("%s: %d is %+v", c.what, id, v)
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.what, got, c.want)
		}
	}
}

func TestSameDisplayNamesTellBoth(t *testing.T) {
	h, v := nameHub(t)
	lain, bob := joinUser(t, h, 1, 10, "lain"), joinUser(t, h, 2, 20, "bob")
	setName(lain, "Sam")
	expectName(t, lain, 10, "Sam", false)
	expectName(t, bob, 10, "Sam", false)
	setName(bob, "sam")
	got := map[float64]any{}
	for range 2 {
		m := next(t, lain)
		got[m["id"].(float64)] = m["showHandle"]
	}
	if got[10] != true || got[20] != true {
		t.Fatalf("got %v", got)
	}
	// Lain's account goes, and its name with it.
	delete(v.names, 10)
	h.UserChanged(10, "")
	for range 2 {
		next(t, bob)
	}
	if m := next(t, bob); m["type"] != "member" || m["gone"] != true {
		t.Fatalf("got %v", m)
	}
	got = map[float64]any{}
	for range 2 {
		m := next(t, bob)
		got[m["id"].(float64)] = []any{m["name"], m["showHandle"]}
	}
	if !reflect.DeepEqual(got, map[float64]any{10: []any{"", false}, 20: []any{"sam", false}}) {
		t.Fatalf("got %v", got)
	}
	if list, _ := h.store.DisplayNames(); len(list) != 1 {
		t.Fatalf("kept %v", list)
	}
}

// Two devices of one account at the same time: everyone ends with the
// name that is stored, and the limit counts both.
func TestDisplayNameSetTwiceAtTheSameTime(t *testing.T) {
	h, _ := nameHub(t)
	watcher := ready(t, h, "someone")
	devices := []*Conn{joinUser(t, h, 1, 10, "lain"), joinUser(t, h, 2, 10, "lain")}
	var wg sync.WaitGroup
	for d, c := range devices {
		wg.Go(func() {
			for i := range displayNameChanges {
				setName(c, fmt.Sprint("Lain ", d, i))
			}
		})
	}
	wg.Wait()
	var last string
	events := 0
	for len(watcher.Outbox()) > 0 {
		last = next(t, watcher)["name"].(string)
		events++
	}
	stored, _ := h.store.DisplayNames()
	if events != displayNameChanges || stored[10] != last {
		t.Fatalf("%d events, last %q, stored %q", events, last, stored[10])
	}
}

// A display name is only shown: whoever has it is not the user with that
// handle, and nothing names its owner by it.
func TestADisplayNameIsNoIdentity(t *testing.T) {
	h, v := nameHub(t)
	bob := joinUser(t, h, 1, 20, "bob")
	setName(bob, "Eve")
	expectName(t, bob, 20, "Eve", false)
	bobs := say(t, h, bob, "from bob")
	m, err := h.store.MessageByID(bobs)
	if err != nil || m.Author != "bob" || !m.Verified || *m.AuthorID != 20 {
		t.Fatalf("message %+v %v", m, err)
	}
	if w := h.toWire(m); w.Author != "bob" || *w.AuthorID != 20 {
		t.Fatalf("wire %+v", w)
	}
	// Mentions and replies ping the handle.
	mention := m
	mention.Verified, mention.AuthorID, mention.Author, mention.Text = false, nil, "someone", "hi @Eve"
	if pings(mention, false, "bob", 20) || !pings(mention, false, "eve", 60) {
		t.Fatal("a mention of the display name")
	}
	mention.Text = "hi @bob"
	if !pings(mention, false, "bob", 20) {
		t.Fatal("a mention of the handle")
	}
	// The search by author.
	for author, want := range map[string]int{"bob": 1, "Eve": 0} {
		raw, _ := json.Marshal(map[string]any{"type": "search", "author": author, "text": "from"})
		bob.Handle(raw)
		if r := next(t, bob); r["type"] == "error" || len(r["messages"].([]any)) != want {
			t.Fatalf("search from %s: %v", author, r)
		}
	}
	// The real eve comes later (a new handle may be a display name). She
	// owns nothing of bob's, and he nothing of hers.
	addAccount(t, h, "eve", false)
	v.names[60] = "eve"
	h.UserChanged(60, "eve")
	eve := joinUser(t, h, 2, 60, "eve")
	eves := say(t, h, eve, "from eve")
	for len(bob.Outbox()) > 0 {
		next(t, bob)
	}
	for c, message := range map[*Conn]int64{eve: bobs, bob: eves} {
		for len(c.Outbox()) > 0 {
			next(t, c)
		}
		c.Handle(fmt.Appendf(nil, `{"type":"edit-message","message":%d,"text":"changed"}`, message))
		if r := next(t, c); r["type"] != "error" {
			t.Fatalf("edited the other's message: %v", r)
		}
	}
	// Eve's own name in other letters stays free for her, and a guest
	// with a display name's text is only a guest.
	setName(eve, "Eve")
	guest := joinAs(t, h, mumble.Identity{Session: 9, Name: "Eve"})
	guest.Handle(fmt.Appendf(nil, `{"type":"edit-message","message":%d,"text":"changed"}`, bobs))
	if r := next(t, guest); r["type"] != "error" {
		t.Fatalf("a guest edited: %v", r)
	}
	if m, _ := h.store.MessageByID(bobs); m.Text != "from bob" {
		t.Fatalf("text %q", m.Text)
	}
}

// What a client from before display names reads is as it was.
func TestOldClientsSeeTheHandle(t *testing.T) {
	h, _ := nameHub(t)
	readyOf := func() map[string]any {
		c := h.Connect()
		defer c.Close()
		c.SetIdentity(mumble.Identity{Session: 99, Name: "visitor"})
		m := next(t, c)
		delete(m, "displayNames")
		return m
	}
	before := readyOf()
	bob := joinUser(t, h, 1, 20, "bob")
	setName(bob, "Bobby")
	expectName(t, bob, 20, "Bobby", false)
	bob.Close()
	if after := readyOf(); !reflect.DeepEqual(after, before) {
		t.Fatalf("ready changed:\n%v\n%v", before, after)
	}
}
