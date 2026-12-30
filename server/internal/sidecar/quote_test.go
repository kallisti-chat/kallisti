package sidecar

import (
	"fmt"
	"reflect"
	"testing"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/store"
)

// A reply's quote shows a small picture of the answered message's first
// file: its preview, else a picture browsers show; never a spoiler.
func TestQuoteImage(t *testing.T) {
	h := &Hub{}
	for _, c := range []struct {
		name string
		u    *store.Upload
		want string
	}{
		{"none", nil, ""},
		{"picture", &store.Upload{Key: "k", Name: "cat.png", Type: "image/png"}, "/files/k/cat.png"},
		{"preview", &store.Upload{Key: "k", Name: "clip.mp4", Type: "video/mp4", Preview: "image/webp"}, "/files/k/clip.mp4?preview"},
		{"GIF with a video preview", &store.Upload{Key: "k", Name: "a.gif", Type: "image/gif", Preview: "video/mp4"}, "/files/k/a.gif"},
		{"spoiler", &store.Upload{Key: "k", Name: "SPOILER_cat.png", Type: "image/png"}, ""},
		{"spoiler with preview", &store.Upload{Key: "k", Name: "SPOILER_clip.mp4", Type: "video/mp4", Preview: "image/webp"}, ""},
		{"file", &store.Upload{Key: "k", Name: "notes.pdf", Type: "application/pdf"}, ""},
		{"picture browsers cannot show", &store.Upload{Key: "k", Name: "x.jxl", Type: "image/jxl"}, ""},
	} {
		if got := h.quoteImage(c.u); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// messageIn is the message with this id in a list (of an event).
func messageIn(t *testing.T, list any, id int64) map[string]any {
	t.Helper()
	for _, m := range list.([]any) {
		if m := m.(map[string]any); m["id"] == float64(id) {
			return m
		}
	}
	t.Fatalf("no message %d in %v", id, list)
	return nil
}

// A quote has its author's user id when the quoted message has one, live
// and in the history.
func TestQuoteAuthorID(t *testing.T) {
	h, v, staff, bob, carol := threadHub(t)
	general := h.channels[0].ID
	hook, err := h.store.AddWebhook("hash", store.Webhook{Channel: general, Name: "CI", Creator: "mod", CreatedAt: clock}, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		author store.NewMessage
		change func(id int64) // after the reply
		before func(id int64) // before it
		live   any
		want   any
	}{
		{name: "registered", author: store.NewMessage{Author: "dave", Verified: true, AuthorID: 40}, live: 40.0, want: 40.0},
		{name: "SuperUser (id 0)", author: store.NewMessage{Author: "SuperUser", Verified: true}, live: 0.0, want: 0.0},
		{name: "guest", author: store.NewMessage{Author: "guest"}},
		{name: "webhook", author: store.NewMessage{Author: "dave", Webhook: hook.ID}},
		{name: "deleted", author: store.NewMessage{Author: "dave", Verified: true, AuthorID: 40}, live: 40.0,
			change: func(id int64) { do(staff, `{"type":"delete-message","message":%d}`, id) }},
		{name: "old, without an id", author: store.NewMessage{Author: "dave", Verified: true, AuthorID: 40},
			before: func(id int64) { h.store.DB().Exec(`UPDATE messages SET author_id = NULL WHERE id = ?`, id) }},
		{name: "user gone", author: store.NewMessage{Author: "dave", Verified: true, AuthorID: 40}, live: 40.0, want: 40.0,
			change: func(int64) { delete(v.names, 40); h.UserChanged(40, "") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.author.ChannelID, c.author.Text, c.author.At = general, "original", clock
			orig, err := h.store.AddMessage(c.author)
			if err != nil {
				t.Fatal(err)
			}
			if c.before != nil {
				c.before(orig.ID)
			}
			drain(h.all()...)
			do(bob, `{"type":"send","channel":%d,"reply":%d,"text":"answer"}`, general, orig.ID)
			m := nextOf(t, carol, "message")["message"].(map[string]any)
			if q := m["reply"].(map[string]any); q["authorId"] != c.live || q["author"] != c.author.Author {
				t.Errorf("live: %v, want the id %v", q, c.live)
			}
			if c.change != nil {
				c.change(orig.ID)
			}
			drain(h.all()...)
			do(carol, `{"type":"history","channel":%d}`, general)
			m = messageIn(t, nextOf(t, carol, "history")["messages"], int64(m["id"].(float64)))
			q := m["reply"].(map[string]any)
			if _, has := q["authorId"]; q["authorId"] != c.want || has != (c.want != nil) || q["id"] != float64(orig.ID) {
				t.Errorf("history: %v, want the id %v", q, c.want)
			}
		})
	}
}

// Each way a quote reaches a client has the id.
func TestQuoteAuthorIDEverywhere(t *testing.T) {
	h, _, staff, bob, carol := threadHub(t)
	general := h.channels[0].ID
	check := func(where string, quote any) {
		t.Helper()
		if q, _ := quote.(map[string]any); q["authorId"] != 30.0 || q["author"] != "carol" {
			t.Errorf("%s: %v", where, quote)
		}
	}
	replyOf := func(m any) any { return m.(map[string]any)["reply"] }
	orig := postTo(t, h, carol, general, "question")
	send := fmt.Sprintf(`{"type":"send","channel":%d,"reply":%d,"text":"answer","nonce":"n"}`, general, orig)
	do(bob, "%s", send)
	m := nextOf(t, bob, "message")["message"]
	check("own send", replyOf(m))
	reply := int64(m.(map[string]any)["id"].(float64))
	do(bob, "%s", send)
	check("retried send", replyOf(nextOf(t, bob, "message")["message"]))

	do(bob, `{"type":"edit-message","message":%d,"text":"answer 2"}`, reply)
	check("edit", replyOf(nextOf(t, carol, "message-edited")["message"]))
	do(staff, `{"type":"pin","message":%d,"on":true}`, reply)
	check("pin", replyOf(nextOf(t, carol, "message-pinned")["message"]))
	do(carol, `{"type":"pins","channel":%d}`, general)
	check("pins", replyOf(messageIn(t, nextOf(t, carol, "pins")["messages"], reply)))
	do(carol, `{"type":"search","text":"answer"}`)
	check("search", replyOf(messageIn(t, nextOf(t, carol, "search-results")["messages"], reply)))

	// A thread quotes its start message, and has replies of its own.
	thread := startThread(t, h, bob, orig, "Talk")
	do(carol, `{"type":"get-thread","channel":%d}`, thread)
	check("thread", threadOf(nextOf(t, carol, "thread"))["quote"])
	do(carol, `{"type":"resync"}`)
	check("resync", nextOf(t, carol, "ready")["threads"].([]any)[0].(map[string]any)["quote"])
	inThread := postTo(t, h, carol, thread, "inside")
	do(bob, `{"type":"send","channel":%d,"reply":%d,"text":"found"}`, thread, inThread)
	check("reply in a thread", replyOf(nextOf(t, carol, "message")["message"]))
	drain(h.all()...)
	do(carol, `{"type":"search","text":"found"}`)
	check("search, the thread", nextOf(t, carol, "search-results")["threads"].([]any)[0].(map[string]any)["quote"])
	do(bob, `{"type":"archive-thread","channel":%d,"on":true}`, thread)
	drain(h.all()...)
	do(carol, `{"type":"threads","channel":%d}`, general)
	check("archived threads", nextOf(t, carol, "archived-threads")["threads"].([]any)[0].(map[string]any)["quote"])

	do(bob, `{"type":"dm","user":30}`)
	direct := int64(nextOf(t, bob, "dm")["channel"].(float64))
	private := postTo(t, h, carol, direct, "psst")
	do(bob, `{"type":"send","channel":%d,"reply":%d,"text":"what?"}`, direct, private)
	check("direct message", replyOf(nextOf(t, carol, "message")["message"]))
	do(carol, `{"type":"history","channel":%d}`, direct)
	check("direct history", replyOf(nextOf(t, carol, "history")["messages"].([]any)[1]))
}

// The agent API's messages have the id in the quote too, and are otherwise
// as before.
func TestAgentAPIQuoteAuthorID(t *testing.T) {
	h := newHub(t, "general")
	h.SetVoice(&fakeVoice{}, "")
	srv := agentServer(t, h)
	general := h.channels[0].ID
	bob := joinAs(t, h, mumble.Identity{Session: 2, Name: "bob", Registered: true, UserID: 20})
	orig := postTo(t, h, bob, general, "question")
	next, _ := openAgentEvents(t, srv, "r")
	next() // ready
	path := fmt.Sprintf("/api/agent/channels/%d/messages", general)
	_, post := agentCall(t, srv, "POST", path, "w", map[string]any{"text": "answer", "reply": orig})
	_, event := next()
	_, history := agentCall(t, srv, "GET", path, "r", nil)
	id := post["message"].(map[string]any)["id"]
	want := map[string]any{"id": id, "channel": float64(general), "author": "alice", "text": "answer", "at": float64(clock.UnixMilli()), "verified": true, "authorId": 7.0, "bot": true,
		"reply": map[string]any{"id": float64(orig), "author": "bob", "authorId": 20.0, "text": "question"}}
	for where, m := range map[string]any{"post": post["message"], "event": event["message"], "history": history["messages"].([]any)[1]} {
		if !reflect.DeepEqual(m, want) {
			t.Errorf("%s: %v, want %v", where, m, want)
		}
	}
}
