// Package onetime has short-lived tokens that work once, with a limit of
// open ones per user.
package onetime

import (
	"container/list"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"sync"
	"time"
)

const (
	// Open tokens per user: 10 sessions of a user, 10 files each. Past it
	// the user's oldest goes.
	perUser = 100
	// Expired tokens removed per issue: more than the one it adds, so a
	// backlog shrinks, and few, so no call pays for all of them.
	cleanup = 4
)

// Tokens are open tokens, each with a user (who counts for the limit) and
// a value.
type Tokens[K comparable, V any] struct {
	lifetime time.Duration
	now      func() time.Time

	mu    sync.Mutex
	open  map[string]*list.Element
	order *list.List            // of *entry; oldest first, so the first to expire
	users map[K][]*list.Element // each user's, oldest first
}

type entry[K comparable, V any] struct {
	token   string
	user    K
	value   V
	expires time.Time
}

func New[K comparable, V any](lifetime time.Duration, now func() time.Time) *Tokens[K, V] {
	return &Tokens[K, V]{lifetime: lifetime, now: now,
		open: map[string]*list.Element{}, order: list.New(), users: map[K][]*list.Element{}}
}

// Issue returns a new token.
func (t *Tokens[K, V]) Issue(user K, value V) string {
	b := make([]byte, 24)
	rand.Read(b)
	token := hex.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for range cleanup {
		first := t.order.Front()
		if first == nil || !now.After(first.Value.(*entry[K, V]).expires) {
			break
		}
		t.remove(first)
	}
	if mine := t.users[user]; len(mine) >= perUser {
		t.remove(mine[0])
	}
	el := t.order.PushBack(&entry[K, V]{token: token, user: user, value: value, expires: now.Add(t.lifetime)})
	t.open[token] = el
	t.users[user] = append(t.users[user], el)
	return token
}

// Redeem uses a token up and returns its value. A token whose value ok
// refuses is kept (nil: any will do). ok runs under the lock.
func (t *Tokens[K, V]) Redeem(token string, ok func(V) bool) (V, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var none V
	el := t.open[token]
	if el == nil {
		return none, false
	}
	e := el.Value.(*entry[K, V])
	if t.now().After(e.expires) {
		t.remove(el)
		return none, false
	}
	if ok != nil && !ok(e.value) {
		return none, false
	}
	t.remove(el)
	return e.value, true
}

// remove takes a token out of all three.
func (t *Tokens[K, V]) remove(el *list.Element) {
	e := t.order.Remove(el).(*entry[K, V])
	delete(t.open, e.token)
	mine := t.users[e.user]
	if len(mine) == 1 {
		delete(t.users, e.user)
		return
	}
	i := slices.Index(mine, el)
	t.users[e.user] = slices.Delete(mine, i, i+1)
}
