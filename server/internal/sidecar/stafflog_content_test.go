package sidecar

import (
	"fmt"
	"testing"
	"time"

	"kallisti.chat/server/internal/stafflog/stafflogtest"
	"kallisti.chat/server/internal/store"
)

func TestLogoEmojiAndStickerChangesAreLogged(t *testing.T) {
	h := newHub(t, "general")
	h.SetVoice(&fakeVoice{}, "")
	mod, bob := threadUser(t, h, 1, "mod", 10), threadUser(t, h, 2, "bob", 20)
	lines, bobs := stafflogtest.Watch(t, "mod"), stafflogtest.Watch(t, "bob")
	addEmoji(t, h, "party")
	addSticker(t, h, "wave", "hello")
	image := addUserEmoji(t, h, 20, "bad", "b").ImageID
	if _, err := h.store.SetLogo(map[int][]byte{32: []byte("png")}); err != nil {
		t.Fatal(err)
	}
	h.StickersChanged()

	for _, c := range []struct {
		req  string
		want []string
	}{
		{`{"type":"set-thread-archive","seconds":3600}`, []string{"set-thread-archive", "server", "duration", "1h0m0s"}},
		{`{"type":"rename-sticker","sticker":1,"name":"wave","description":"new","emoji":"👋","pack":"hello"}`, []string{"rename-sticker", "sticker:1"}},
		{`{"type":"delete-sticker","sticker":1}`, []string{"delete-sticker", "sticker:1"}},
		{`{"type":"delete-emoji","name":"party"}`, []string{"delete-emoji", "emoji:party"}},
		{fmt.Sprintf(`{"type":"remove-emoji-image","emoji":"<:bad:%d>"}`, image), []string{"remove-emoji-image", fmt.Sprintf("emoji-image:%d", image), "owners", "1"}},
		{`{"type":"remove-logo"}`, []string{"remove-logo", "server"}},
	} {
		do(bob, "%s", c.req) // may not
		bobs.None()
		logged(t, mod, lines, c.req, c.want...)
		logged(t, mod, lines, c.req) // again: nothing changes
	}
}

func TestStickerAndArchiveChangedMeanwhileAreLogged(t *testing.T) {
	h := newHub(t, "general")
	h.SetVoice(&fakeVoice{}, "")
	mod, lines := threadUser(t, h, 1, "mod", 10), stafflogtest.Watch(t, "mod")
	h.store.SetThreadArchiveAfter(time.Hour)
	changedMeanwhile(t, h, mod, `{"type":"set-thread-archive","seconds":3600}`, func() error { return h.store.SetThreadArchiveAfter(24 * time.Hour) })
	lines.Want("by_id", "10", "action", "set-thread-archive", "target", "server", "duration", "1h0m0s")
	addSticker(t, h, "wave", "")
	h.StickersChanged()
	changedMeanwhile(t, h, mod, `{"type":"rename-sticker","sticker":1,"name":"wave","description":"a wave","emoji":"👋"}`, func() error { return h.store.UpdateSticker(store.Sticker{ID: 1, Name: "other"}) })
	lines.Want("by_id", "10", "action", "rename-sticker", "target", "sticker:1")
}
