package onetime

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

const life = 5 * time.Minute

// newTokens returns tokens on a clock that only the test moves.
func newTokens() (*Tokens[int, int], *time.Time) {
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	return New[int, int](life, func() time.Time { return now }), &now
}

// use redeems a token and checks whether that worked.
func use(t *testing.T, x *Tokens[int, int], token string, want bool) {
	t.Helper()
	if _, ok := x.Redeem(token, nil); ok != want {
		t.Fatalf("redeem: %v, want %v", ok, want)
	}
}

// books checks that the map, the queue and the users' lists hold as many
// tokens: what one of them alone keeps is never freed.
func books(t *testing.T, x *Tokens[int, int]) {
	t.Helper()
	n := 0
	for user, mine := range x.users {
		if len(mine) == 0 {
			t.Fatalf("user %d is left with no token", user)
		}
		n += len(mine)
	}
	if len(x.open) != n || x.order.Len() != n {
		t.Fatalf("open %d, order %d, users %d", len(x.open), x.order.Len(), n)
	}
}

func TestOnceAndLifetime(t *testing.T) {
	x, now := newTokens()
	token := x.Issue(1, 7)
	if v, ok := x.Redeem(token, nil); !ok || v != 7 {
		t.Fatal("redeem", v, ok)
	}
	use(t, x, token, false)
	use(t, x, "unknown", false)

	token = x.Issue(1, 0)
	*now = now.Add(life)
	use(t, x, token, true)

	token = x.Issue(1, 0)
	*now = now.Add(life + 1)
	use(t, x, token, false)
	books(t, x)
	if len(x.open) != 0 {
		t.Fatal("the expired token is kept")
	}
}

func TestRefusedIsKept(t *testing.T) {
	x, now := newTokens()
	token := x.Issue(1, 7)
	if _, ok := x.Redeem(token, func(v int) bool { return v != 7 }); ok {
		t.Fatal("redeemed although refused")
	}
	use(t, x, token, true)

	// An expired one is not kept: refused or not, it is of no use.
	token = x.Issue(1, 7)
	*now = now.Add(life + 1)
	if _, ok := x.Redeem(token, func(int) bool { return false }); ok || len(x.open) != 0 {
		t.Fatal("the expired token is kept", ok)
	}
}

func TestLimit(t *testing.T) {
	x, _ := newTokens()
	other := x.Issue(2, 0) // the oldest of all, but not this user's
	mine := make([]string, perUser)
	for i := range mine {
		mine[i] = x.Issue(1, 0)
	}
	if len(x.open) != perUser+1 {
		t.Fatal("dropped before the limit:", len(x.open))
	}
	extra := x.Issue(1, 0)
	use(t, x, mine[0], false)

	// A used token makes room.
	use(t, x, mine[perUser/2], true)
	last := x.Issue(1, 0)
	books(t, x)
	for _, token := range []string{mine[1], extra, last, other} {
		use(t, x, token, true)
	}
}

// Tokens of users who never come back must not stay, and no single call may
// pay for all of them.
func TestMassExpiry(t *testing.T) {
	x, now := newTokens()
	const n = 50 * cleanup
	var stale string
	for user := range n {
		stale = x.Issue(user, 0)
	}
	*now = now.Add(life + 1)
	use(t, x, stale, false) // still waiting for cleanup
	for i := range n / cleanup {
		before := len(x.open)
		x.Issue(n+i, 0)
		if removed := before + 1 - len(x.open); removed > cleanup {
			t.Fatal("one issue removed", removed)
		}
		books(t, x)
	}
	if len(x.open) != n/cleanup {
		t.Fatal("expired tokens are left:", len(x.open)-n/cleanup)
	}
}

// A random run against a plain list of each user's live tokens. An expired
// token not yet cleaned up counts towards the limit, but it is older than the
// live ones, so the model needs no trace of it.
func TestRandom(t *testing.T) {
	type token struct {
		s       string
		value   int
		expires time.Time
	}
	x, now := newTokens()
	r := rand.New(rand.NewPCG(1, 2))
	var model [3][]token
	var gone []string // used, dropped or expired
	prune := func() {
		for u := range model {
			for len(model[u]) > 0 && now.After(model[u][0].expires) {
				gone = append(gone, model[u][0].s)
				model[u] = model[u][1:]
			}
		}
	}
	for step := range 5000 {
		u := r.IntN(len(model))
		switch p := r.IntN(100); {
		case p < 60:
			if len(model[u]) == perUser {
				gone = append(gone, model[u][0].s)
				model[u] = model[u][1:]
			}
			model[u] = append(model[u], token{x.Issue(u, step), step, now.Add(life)})
		case p < 90 && len(model[u]) > 0:
			i := r.IntN(len(model[u]))
			want, refuse := model[u][i], p >= 80
			v, ok := x.Redeem(want.s, func(int) bool { return !refuse })
			if ok == refuse || ok && v != want.value {
				t.Fatal("step", step, "redeem", v, ok)
			}
			if ok {
				gone = append(gone, want.s)
				model[u] = slices.Delete(model[u], i, i+1)
			}
		case p < 98:
			if len(gone) > 0 {
				use(t, x, gone[r.IntN(len(gone))], false)
			}
		case r.IntN(10) > 0:
			*now = now.Add(time.Duration(r.IntN(10)) * time.Second)
		default:
			// Far enough, now and then, to leave a backlog.
			*now = now.Add(time.Duration(r.Int64N(int64(2 * life))))
		}
		prune()
		books(t, x)
		for _, mine := range model {
			for _, m := range mine {
				if x.open[m.s] == nil {
					t.Fatal("step", step, "a live token is gone")
				}
			}
		}
	}
	for _, mine := range model {
		for _, m := range mine {
			use(t, x, m.s, true)
		}
	}
	*now = now.Add(life + 1)
	for _, s := range gone {
		use(t, x, s, false)
	}
	books(t, x)
	if len(x.open) != 0 {
		t.Fatal("not empty:", len(x.open))
	}
}

// BenchmarkIssueAndRedeem issues and redeems a user's only token while others
// have theirs open, 50 each. The clock stands still, so none expires.
func BenchmarkIssueAndRedeem(b *testing.B) {
	for _, open := range []int{0, 15000, 150000} {
		b.Run(fmt.Sprintf("open=%d", open), func(b *testing.B) {
			x, _ := newTokens()
			for i := range open {
				x.Issue(i/50, 0)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, ok := x.Redeem(x.Issue(-1, 0), nil); !ok {
					b.Fatal("refused")
				}
			}
		})
	}
}
