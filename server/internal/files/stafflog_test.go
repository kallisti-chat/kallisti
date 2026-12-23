package files

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/stafflog/stafflogtest"
	"kallisti.chat/server/internal/store"
)

func TestStaffUploadsAreLogged(t *testing.T) {
	_, _, h := setupHandler(t, 1<<20)
	const token = "secret-token"
	by := mumble.Identity{Session: 4, Name: "uploader", Registered: true, UserID: 7}
	h.RedeemLogo = func(s string) (mumble.Identity, bool) { return by, s == token }
	h.RedeemEmoji = func(s string) (mumble.Identity, string, bool) { return by, "party", s == token }
	h.RedeemSticker = func(s string) (store.Sticker, mumble.Identity, bool) {
		return store.Sticker{Name: "wave", Author: by.Name}, by, s == token
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	lines := stafflogtest.Watch(t, by.Name)
	for _, c := range []struct{ path, action, target string }{
		{"/api/logo", "set-logo", "server"},
		{"/api/emoji", "add-emoji", "emoji:party"},
		{"/api/stickers", "add-sticker", "sticker:1"},
	} {
		postEmoji(t, srv, c.path, "bad", pngBytes(t))
		postEmoji(t, srv, c.path, token, []byte("<svg/>"))
		lines.None()
		postEmoji(t, srv, c.path, token, pngBytes(t))
		lines.Want("action", c.action, "by_id", "7", "target", c.target)
	}
	if resp, _ := postEmoji(t, srv, "/api/emoji", token, pngBytes(t)); resp.StatusCode != http.StatusConflict {
		t.Errorf("a taken name: %d", resp.StatusCode)
	}
	lines.None()
	if strings.Contains(lines.Text(), token) {
		t.Errorf("the token is in %s", lines.Text())
	}
}
