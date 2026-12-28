package stream

import (
	"testing"

	"kallisti.chat/server/internal/mumble"
)

func guest(session uint32) mumble.Identity { return mumble.Identity{Session: session} }

// Asking for more drops the user's own oldest tokens, nobody else's. The
// sessions of an account share the limit, and each token is its own
// session's, once.
func TestOpenTokensAreLimitedPerUser(t *testing.T) {
	const open = 100 // the most a user keeps
	account := func(session, user uint32) mumble.Identity {
		return mumble.Identity{Session: session, Registered: true, UserID: user}
	}
	tokens := NewTokens()
	redeems := func(token string, session uint32) {
		t.Helper()
		if got, ok := tokens.Redeem(token); !ok || got != session {
			t.Fatalf("session %d, %v, want %d", got, ok, session)
		}
	}
	// The same number as a guest's session, and as another account's id.
	others := []string{tokens.Issue(guest(7)), tokens.Issue(account(3, 8))}
	first := tokens.Issue(account(1, 7))
	var mine []string
	for range open / 2 {
		mine = append(mine, tokens.Issue(account(1, 7)), tokens.Issue(account(2, 7)))
	}
	if _, ok := tokens.Redeem(first); ok {
		t.Fatal("the oldest token still works")
	}
	for i, token := range mine {
		redeems(token, uint32(1+i%2))
	}
	redeems(others[0], 7)
	redeems(others[1], 3)
	if _, ok := tokens.Redeem(others[0]); ok {
		t.Fatal("redeemed twice")
	}
}
