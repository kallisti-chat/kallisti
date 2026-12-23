package sidecar

import (
	"testing"

	"golang.org/x/time/rate"

	"kallisti.chat/server/internal/mumble"
)

// The most open tokens of one kind a user keeps.
const openTokens = 100

// tokenConn: a connection that may ask as often as the test likes.
func tokenConn(t *testing.T, h *Hub, id mumble.Identity) *Conn {
	t.Helper()
	c := joinAs(t, h, id)
	c.limit = rate.NewLimiter(rate.Inf, 0)
	return c
}

// fileTokens asks for n (a multiple of ten) file tokens, oldest first.
func fileTokens(t *testing.T, c *Conn, n int) (tokens []string) {
	t.Helper()
	for range n / 10 {
		c.Handle([]byte(`{"type":"upload-token","count":10}`))
		for _, token := range next(t, c)["tokens"].([]any) {
			tokens = append(tokens, token.(string))
		}
	}
	return tokens
}

func redeems(t *testing.T, h *Hub, want bool, tokens ...string) {
	t.Helper()
	for i, token := range tokens {
		if _, ok := h.RedeemUploadToken(token); ok != want {
			t.Fatalf("token %d of %d: redeemed %v, want %v", i, len(tokens), ok, want)
		}
	}
}

// Asking for more drops the user's own oldest tokens, nobody else's.
func TestOpenTokensAreLimitedPerUser(t *testing.T) {
	h := newHub(t, "general")
	alice := tokenConn(t, h, mumble.Identity{Session: 1, Name: "alice"})
	bob := tokenConn(t, h, mumble.Identity{Session: 2, Name: "bob"})
	bobs := fileTokens(t, bob, 10)
	alices := fileTokens(t, alice, 3*openTokens)
	redeems(t, h, false, alices[0])
	redeems(t, h, true, alices[len(alices)-openTokens:]...)
	redeems(t, h, true, bobs...)
}

// A registered user's sessions share the limit. Guests and other accounts
// count apart, also when an account's id is the number of a guest's
// connection (the first here).
func TestWhoSharesTheTokenLimit(t *testing.T) {
	h := newHub(t, "general")
	guest := tokenConn(t, h, mumble.Identity{Session: 7, Name: "guest"})
	bob := tokenConn(t, h, registered(3, 8, "bob"))
	laptop := tokenConn(t, h, registered(1, 1, "alice"))
	phone := tokenConn(t, h, registered(2, 1, "alice"))
	others := append(fileTokens(t, guest, 10), fileTokens(t, bob, openTokens)...)
	alices := append(fileTokens(t, laptop, 60), fileTokens(t, phone, 60)...)
	redeems(t, h, false, alices[:20]...)
	redeems(t, h, true, alices[20:]...)
	redeems(t, h, true, others...)
}

// Murmur gives a session number to the next guest, while the last one's
// upload may still run.
func TestAReusedGuestSessionHasItsOwnTokenLimit(t *testing.T) {
	h := newHub(t, "general")
	first := tokenConn(t, h, mumble.Identity{Session: 5, Name: "first"})
	firsts := fileTokens(t, first, 10)
	first.Close()
	second := tokenConn(t, h, mumble.Identity{Session: 5, Name: "second"})
	fileTokens(t, second, openTokens)
	redeems(t, h, true, firsts...)
}

// Many files do not push out a token of another kind.
func TestTokenKindsAreLimitedApart(t *testing.T) {
	h := newHub(t, "general")
	h.SetVoice(&fakeVoice{}, "")
	admin := readyAs(t, h, 1, "admin")
	admin.limit = rate.NewLimiter(rate.Inf, 0)
	admin.Handle([]byte(`{"type":"logo-token"}`))
	logo := next(t, admin)["token"].(string)
	files := fileTokens(t, admin, openTokens+10)
	redeems(t, h, false, files[0])
	if _, ok := h.RedeemLogoToken(logo); !ok {
		t.Fatal("file tokens pushed out the logo token")
	}
}
