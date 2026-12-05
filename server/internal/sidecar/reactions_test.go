package sidecar

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/store"
)

func react(c *Conn, id int64, emoji string, on bool) {
	c.Handle([]byte(`{"type":"react","message":` + strconv.FormatInt(id, 10) + `,"emoji":"` + emoji + `","on":` + strconv.FormatBool(on) + `}`))
}

func TestReactionsGoToEveryone(t *testing.T) {
	h := newHub(t, "general")
	alice := joinAs(t, h, mumble.Identity{Session: 1, Name: "alice", Registered: true, UserID: 4})
	bob := joinAs(t, h, mumble.Identity{Session: 2, Name: "bob", Registered: true, UserID: 5})
	id := say(t, h, alice, "hi")
	next(t, bob)
	react(bob, id, "👍", true)
	for _, c := range []*Conn{alice, bob} {
		m := next(t, c)
		rs := m["reactions"].([]any)
		if m["type"] != "reactions" || m["message"] != float64(id) || m["channel"] != float64(h.channels[0].ID) || len(rs) != 1 {
			t.Fatalf("got %v", m)
		}
		if r := rs[0].(map[string]any); r["emoji"] != "👍" || r["users"].([]any)[0] != "bob" || r["ids"].([]any)[0] != 5.0 {
			t.Fatalf("reaction %v", r)
		}
	}
	react(bob, id, "👍", false)
	if m := next(t, alice); len(m["reactions"].([]any)) != 0 {
		t.Fatalf("after removing: %v", m)
	}
	next(t, bob)
	// History has them.
	react(alice, id, "🎉", true)
	next(t, alice)
	next(t, bob)
	alice.Handle([]byte(`{"type":"history","channel":` + strconv.FormatInt(h.channels[0].ID, 10) + `}`))
	msgs := next(t, alice)["messages"].([]any)
	if rs := msgs[len(msgs)-1].(map[string]any)["reactions"].([]any); len(rs) != 1 {
		t.Fatalf("history %v", msgs)
	}
}

func TestClassicGuestsCannotReact(t *testing.T) {
	h := newHub(t, "general")
	alice := joinAs(t, h, mumble.Identity{Session: 1, Name: "alice", Registered: true, UserID: 4})
	guest := joinAs(t, h, mumble.Identity{Session: 2, Name: "guest"})
	id := say(t, h, alice, "hi")
	next(t, guest)
	react(guest, id, "👍", true)
	if m := next(t, guest); m["type"] != "error" {
		t.Fatalf("guest reacted: %v", m)
	}
	empty(t, alice)
}

func TestOnlyEmojiAreReactions(t *testing.T) {
	h := newHub(t, "general")
	alice := joinAs(t, h, mumble.Identity{Session: 1, Name: "alice", Registered: true, UserID: 4})
	alice.limit = rate.NewLimiter(rate.Inf, 0) // many requests in a row
	id := say(t, h, alice, "hi")
	for _, bad := range []string{"", "lol", "<b>", " 👍", "\u200b", "★ПРИВЕТ", "ＦＵＣＫ★", "👍\u0489\u0489", "👍\u200d", "\u200d★", "👍\u200d\u200d👍", strings.Repeat("👍", 17), "#", "7", "a\u20e3", "7\u20e3👍", "+", "ℹ"[:1], "\ufffd"} {
		react(alice, id, bad, true)
		if m := next(t, alice); m["type"] != "error" {
			t.Fatalf("%q: %v", bad, m)
		}
	}
	for _, good := range []string{"❤️", "👍🏽", "👨‍👩‍👧", "🇩🇪", "🧑🏻‍❤️‍💋‍🧑🏼", "🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F",
		// Emoji 16 and 17 (newer than Go's Unicode tables), bases that are
		// not So, keycaps, older symbols with skin tones.
		"🫩", "🫈", "ℹ️", "‼️", "↔️", "〰️", "◼️", "🙂‍↔️", "#️⃣", "7️⃣", "✋🏻", "⛹🏽‍♂️"} {
		react(alice, id, good, true)
		if m := next(t, alice); m["type"] != "reactions" {
			t.Fatalf("%q: %v", good, m)
		}
	}
	react(alice, 9999, "👍", true)
	if m := next(t, alice); m["type"] != "error" {
		t.Fatalf("unknown message: %v", m)
	}
}

func TestReactingInAVoiceChatNeedsWrite(t *testing.T) {
	h := newHub(t, "general")
	h.SetVoice(&fakeVoice{}, "")
	chat, _ := h.store.VoiceChat(9) // session 2 may not use 9
	m, _ := h.store.AddMessage(store.NewMessage{ChannelID: chat, Author: "mod", Text: "x", At: clock})
	other := readyAs(t, h, 2, "other")
	react(other, m.ID, "👍", true)
	if got := next(t, other); got["type"] != "error" {
		t.Fatalf("reacted without write: %v", got)
	}
}

func TestNoEventWithoutAChange(t *testing.T) {
	h := newHub(t, "general")
	alice := joinAs(t, h, mumble.Identity{Session: 1, Name: "alice", Registered: true, UserID: 4})
	bob := joinAs(t, h, mumble.Identity{Session: 2, Name: "bob", Registered: true, UserID: 5})
	id := say(t, h, alice, "hi")
	next(t, bob)
	react(alice, id, "👍", true)
	next(t, alice)
	next(t, bob)
	react(alice, id, "👍", true)  // already there
	react(alice, id, "🎉", false) // never there
	empty(t, alice)
	empty(t, bob)
}

// makeReadOnly makes general (mirror 100) read-only: staff (session 1)
// posts there, bob and carol only read.
func (f *fakeVoice) makeReadOnly() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readOnly = []ListenOnlyChannel{{Channel: 100}}
	f.noWrite = map[[2]uint32]bool{{2, 100}: true, {3, 100}: true}
}

// readOnlyHub: threadHub with general read-only.
func readOnlyHub(t *testing.T) (h *Hub, v *fakeVoice, staff, bob, carol *Conn) {
	t.Helper()
	h, v, staff, bob, carol = threadHub(t)
	v.makeReadOnly()
	return h, v, staff, bob, carol
}

func TestReadersReactInAReadOnlyTextChannel(t *testing.T) {
	h, v, staff, bob, carol := threadHub(t)
	general := h.channels[0].ID
	mine := postTo(t, h, carol, general, "from before")
	v.makeReadOnly()
	id := postTo(t, h, staff, general, "the rules")
	do(carol, `{"type":"react","message":%d,"emoji":"👍","on":true}`, id)
	for _, c := range []*Conn{staff, bob, carol} {
		m := next(t, c)
		if m["type"] != "reactions" || m["message"] != float64(id) || len(m["reactions"].([]any)) != 1 {
			t.Fatalf("got %v", m)
		}
	}
	do(carol, `{"type":"react","message":%d,"emoji":"👍","on":false}`, id)
	for _, c := range []*Conn{staff, bob, carol} {
		if m := next(t, c); m["type"] != "reactions" || len(m["reactions"].([]any)) != 0 {
			t.Fatalf("after removing: %v", m)
		}
	}
	// Posting, editing and threads stay refused.
	if m := refused(t, carol, `{"type":"send","channel":%d,"text":"hi"}`, general); m["message"] != "you may not use this channel's chat" {
		t.Fatalf("carol posted: %v", m)
	}
	// Also her own message from before: a reaction, no edit.
	if m := refused(t, carol, `{"type":"edit-message","message":%d,"text":"changed"}`, mine); m["message"] != "unknown message" {
		t.Fatalf("carol edited: %v", m)
	}
	if m, err := h.store.MessageByID(mine); err != nil || m.Text != "from before" {
		t.Fatalf("after the edit: %v %v", m, err)
	}
	do(carol, `{"type":"react","message":%d,"emoji":"👍","on":true}`, mine)
	if m := next(t, carol); m["type"] != "reactions" || m["message"] != float64(mine) {
		t.Fatalf("her own message: %v", m)
	}
	drain(h.all()...)
	refused(t, carol, `{"type":"create-thread","message":%d,"name":"Questions"}`, id)
	// A thread there is its channel's.
	thread := startThread(t, h, staff, id, "Questions")
	reply := postTo(t, h, staff, thread, "ask here")
	do(bob, `{"type":"react","message":%d,"emoji":"🎉","on":true}`, reply)
	if m := next(t, staff); m["type"] != "reactions" || m["channel"] != float64(thread) || len(m["reactions"].([]any)) != 1 {
		t.Fatalf("in the thread: %v", m)
	}
}

func TestAReactionRefusedForWritingSaysWhy(t *testing.T) {
	h, v, staff, _, carol := threadHub(t)
	// Not on the read-only list: an entry of carol's own in the mirror, and
	// a voice channel's chat.
	v.mu.Lock()
	v.noWrite = map[[2]uint32]bool{{3, 100}: true, {3, 5}: true}
	v.noRead = map[[2]uint32]bool{{3, 6}: true}
	v.mu.Unlock()
	id := postTo(t, h, staff, h.channels[0].ID, "x")
	if m := refused(t, carol, `{"type":"react","message":%d,"emoji":"👍","on":true}`, id); m["message"] != noReactWithoutWrite {
		t.Fatalf("in a text channel: %v", m)
	}
	for voice, want := range map[uint32]string{5: noReactWithoutWrite, 6: "unknown message"} { // 6: may write, not read
		chat, _ := h.store.VoiceChat(voice)
		m, _ := h.store.AddMessage(store.NewMessage{ChannelID: chat, Author: "mod", Text: "x", At: clock})
		if got := refused(t, carol, `{"type":"react","message":%d,"emoji":"👍","on":true}`, m.ID); got["message"] != want {
			t.Fatalf("voice chat %d: %v", voice, got)
		}
	}
	empty(t, staff)
}

// A message one may not read is as one that is not there, read-only
// channel or not.
func TestHiddenMessagesStayUnknownInAReadOnlyChannel(t *testing.T) {
	h, v, staff, _, carol := threadHub(t)
	v.mu.Lock()
	v.readOnly = []ListenOnlyChannel{{Channel: 101}}
	v.noWrite = map[[2]uint32]bool{{2, 101}: true, {3, 101}: true}
	v.mu.Unlock()
	hidden := postTo(t, h, staff, h.channels[1].ID, "the plan")
	for _, id := range []int64{hidden, 9999} {
		for _, on := range []bool{true, false} {
			if m := refused(t, carol, `{"type":"react","message":%d,"emoji":"👍","on":%v}`, id, on); m["message"] != "unknown message" {
				t.Fatalf("message %d: %v", id, m)
			}
		}
	}
	empty(t, staff)
}

func TestReadOnlyChannelsKeepTheOtherGatesOfReactions(t *testing.T) {
	h, v, staff, bob, carol := readOnlyHub(t)
	id := postTo(t, h, staff, h.channels[0].ID, "the rules")
	v.mu.Lock()
	v.timeouts = map[uint32]time.Time{3: clock.Add(time.Hour)}
	v.chanTimeouts = map[[2]uint32]time.Time{{2, 100}: clock.Add(time.Hour)}
	v.guests, v.guestsReadOnly = map[uint32]bool{4: true}, true
	v.mu.Unlock()
	guest := threadUser(t, h, 4, "guest", 40)
	for c, want := range map[*Conn]string{carol: "you are timed out until", bob: "you are timed out in this channel", guest: "guests may only read here"} {
		if m := refused(t, c, `{"type":"react","message":%d,"emoji":"👍","on":true}`, id); !strings.HasPrefix(m["message"].(string), want) {
			t.Fatalf("want %q, got %v", want, m)
		}
	}
	// Without an account: as anywhere.
	classic := joinAs(t, h, mumble.Identity{Session: 5, Name: "classic"})
	if m := refused(t, classic, `{"type":"react","message":%d,"emoji":"👍","on":true}`, id); !strings.HasPrefix(m["message"].(string), "join with an account") {
		t.Fatalf("classic guest: %v", m)
	}
	empty(t, staff)
}
