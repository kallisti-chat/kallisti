package sidecar

import (
	"fmt"
	"testing"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/stafflog/stafflogtest"
	"kallisti.chat/server/internal/store"
)

func TestChannelAndCategoryChangesAreLogged(t *testing.T) {
	h, _, mod, carol := catHub(t)
	lines, carols := stafflogtest.Watch(t, "mod"), stafflogtest.Watch(t, "carol")
	games, mine := h.categoryID("Games"), h.channelID("minecraft")
	voice := fmt.Sprint(h.mirrorOf(mustInt(mine)))
	for _, c := range []struct {
		req  string
		want []string
	}{
		{`{"type":"set-category","channel":` + mine + `,"category":0}`, []string{"set-category", "channel:" + mine, "voice", voice, "category", "0"}},
		{`{"type":"delete-category","category":` + games + `}`, []string{"delete-category", "category:" + games}},
		{`{"type":"delete-channel","channel":` + mine + `}`, []string{"delete-channel", "channel:" + mine, "voice", voice}},
	} {
		if c.want[0] != "delete-channel" { // carol moderates the category
			do(carol, "%s", c.req)
			carols.None()
		}
		logged(t, mod, lines, c.req, c.want...)
		logged(t, mod, lines, c.req) // again: nothing changes
	}
}

func TestDeletingWhatOthersWroteIsLogged(t *testing.T) {
	h, v, mod, bob, _ := threadHub(t)
	v.users = map[uint32]MumbleUser{2: {Registered: true, UserID: 20}}
	guest := joinAs(t, h, mumble.Identity{Session: 4, Name: "guest"})
	lines, bobs := stafflogtest.Watch(t, "mod"), stafflogtest.Watch(t, "bob")
	general := h.channels[0].ID
	channel := fmt.Sprint(general)
	thread := startThread(t, h, bob, postTo(t, h, bob, general, "games?"), "games")
	voice, _ := h.store.VoiceChat(1)
	dm, _ := h.store.DirectChat(10, 20)
	createWebhook(t, mod, general, "ci")
	lines.Want("by_id", "10", "action", "create-webhook", "target", "webhook:1", "channel", channel)
	hook, err := h.store.AddMessage(store.NewMessage{ChannelID: general, Author: "ci", Webhook: 1, Text: "built", At: clock})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		message int64
		want    []string // nil: no line
	}{
		{postTo(t, h, bob, general, "hi"), []string{"channel", channel, "author", "user:20"}},
		{postTo(t, h, bob, voice, "hi"), []string{"voice", "1", "author", "user:20"}},
		{postTo(t, h, bob, thread, "hi"), []string{"channel", channel, "thread", fmt.Sprint(thread), "author", "user:20"}},
		{hook.ID, []string{"channel", channel, "author", "webhook:1"}},
		{postTo(t, h, mod, general, "mine"), nil},
		{postTo(t, h, bob, dm, "secret"), nil}, // that the chat exists is private too
	} {
		req := fmt.Sprintf(`{"type":"delete-message","message":%d}`, c.message)
		if c.want != nil {
			c.want = append([]string{"delete-message", fmt.Sprintf("message:%d", c.message)}, c.want...)
		}
		logged(t, mod, lines, req, c.want...)
		if _, err := h.store.MessageByID(c.message); err == nil {
			t.Fatalf("%s: not deleted", req)
		}
		logged(t, mod, lines, req)
	}

	req := fmt.Sprintf(`{"type":"delete-thread","channel":%d}`, thread)
	do(bob, "%s", req)
	do(bob, `{"type":"delete-message","message":%d}`, postTo(t, h, mod, general, "keep"))
	do(bob, `{"type":"delete-messages","user":10,"seconds":60}`)
	bobs.None()
	logged(t, mod, lines, req, "delete-thread", fmt.Sprintf("thread:%d", thread), "channel", channel)
	logged(t, mod, lines, req)

	// "games?", which started the thread, and one more.
	postTo(t, h, bob, general, "two")
	req = `{"type":"delete-messages","session":2,"seconds":3600}`
	logged(t, mod, lines, req, "delete-messages", "user:20", "count", "2", "duration", "1h0m0s")
	logged(t, mod, lines, req)
	postTo(t, h, guest, general, "hi")
	logged(t, mod, lines, `{"type":"delete-messages","session":4,"seconds":60}`, "delete-messages", "guest-session:4", "count", "1", "duration", "1m0s")
}
