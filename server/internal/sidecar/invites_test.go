package sidecar

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"kallisti.chat/server/internal/mumble"
)

// Test users: session = user id / 10.
func (f *fakeVoice) AddMember(channel, user uint32) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.hidden[channel] {
		return false, errors.New("not a private channel")
	}
	if f.members[user/10] {
		return false, nil
	}
	f.members[user/10] = true
	if f.added == nil {
		f.added = map[uint32]bool{}
	}
	f.added[user/10] = true
	return true, nil
}

func inviteHub(t *testing.T) (h *Hub, v *fakeVoice, secret int64, staff, carol *Conn) {
	h, v, secret = privateHub(t)
	staff = joinAs(t, h, mumble.Identity{Session: 1, Name: "mod", Registered: true, UserID: 10})
	carol = joinAs(t, h, mumble.Identity{Session: 3, Name: "carol", Registered: true, UserID: 30})
	staff.limit = rate.NewLimiter(rate.Inf, 0)
	carol.limit = rate.NewLimiter(rate.Inf, 0)
	return h, v, secret, staff, carol
}

// createInvite makes a link to the secret channel's mirror and returns its
// token and the channel's links.
func createInvite(t *testing.T, staff *Conn, seconds, uses int) (string, []any) {
	t.Helper()
	staff.Handle([]byte(`{"type":"create-invite","voice":101,"seconds":` + strconv.Itoa(seconds) + `,"uses":` + strconv.Itoa(uses) + `}`))
	m := next(t, staff)
	token, _ := m["token"].(string)
	if m["type"] != "invite-created" || m["voice"] != 101.0 || len(token) < 22 {
		t.Fatalf("staff got %v", m)
	}
	return token, invitesOf(t, staff)
}

func invitesOf(t *testing.T, c *Conn) []any {
	t.Helper()
	m := next(t, c)
	if m["type"] != "invites" || m["voice"] != 101.0 {
		t.Fatalf("got %v", m)
	}
	return m["invites"].([]any)
}

func redeem(c *Conn, token string) {
	c.Handle([]byte(`{"type":"redeem-invite","token":"` + token + `"}`))
}

// notValid: the one answer to a bad link, which tells nothing.
func notValid(t *testing.T, c *Conn) {
	t.Helper()
	if m := next(t, c); m["type"] != "error" || m["message"] != "This invite is not valid any more" || len(m) != 3 {
		t.Fatalf("got %v", m)
	}
}

func joined(t *testing.T, c *Conn, secret int64) {
	t.Helper()
	if m := next(t, c); m["type"] != "invite-joined" || m["voice"] != 101.0 || m["channel"] != float64(secret) {
		t.Fatalf("got %v", m)
	}
}

func TestOnlyStaffMakeAndSeeInvites(t *testing.T) {
	_, _, _, staff, carol := inviteHub(t)
	for _, req := range []string{
		`{"type":"create-invite","voice":101,"seconds":0,"uses":0}`,
		`{"type":"invites","voice":101}`,
	} {
		carol.Handle([]byte(req))
		if m := next(t, carol); m["type"] != "error" || m["about"] != "manage" {
			t.Fatalf("%s: carol got %v", req, m)
		}
	}
	// Only for private channels, with sane limits.
	for _, req := range []string{
		`{"type":"create-invite","voice":100,"seconds":0,"uses":0}`,
		`{"type":"create-invite","voice":101,"seconds":-1,"uses":0}`,
		`{"type":"create-invite","voice":101,"seconds":0,"uses":-1}`,
	} {
		staff.Handle([]byte(req))
		if m := next(t, staff); m["type"] != "error" {
			t.Fatalf("%s: staff got %v", req, m)
		}
	}
	_, list := createInvite(t, staff, 86400, 5)
	i := list[0].(map[string]any)
	if len(list) != 1 || i["creator"] != "mod" || i["uses"] != 0.0 || i["maxUses"] != 5.0 ||
		i["expires"] != float64(clock.Add(24*time.Hour).UnixMilli()) || i["token"] != nil {
		t.Fatalf("invites %v", list)
	}
	empty(t, carol) // nothing about the channel before redeeming
}

func TestRedeemAnInvite(t *testing.T) {
	h, v, secret, staff, carol := inviteHub(t)
	token, _ := createInvite(t, staff, 0, 1)
	for _, bad := range []string{"", "nope", strings.Repeat("A", 32)} {
		redeem(carol, bad)
		notValid(t, carol)
	}
	redeem(carol, token)
	joined(t, carol, secret)
	if !v.Sees(3, 101) {
		t.Fatal("carol is not a member")
	}
	// Used up.
	bob := joinAs(t, h, mumble.Identity{Session: 2, Name: "bob", Registered: true, UserID: 20})
	redeem(bob, token)
	notValid(t, bob)
	if v.Sees(2, 101) {
		t.Fatal("bob is a member")
	}
}

// Members (and staff) just open the channel: no use counted.
func TestRedeemAsAMember(t *testing.T) {
	_, _, secret, staff, carol := inviteHub(t)
	token, _ := createInvite(t, staff, 0, 2)
	redeem(staff, token)
	joined(t, staff, secret)
	redeem(carol, token)
	joined(t, carol, secret)
	redeem(carol, token)
	joined(t, carol, secret)
	staff.Handle([]byte(`{"type":"invites","voice":101}`))
	if list := invitesOf(t, staff); len(list) != 1 || list[0].(map[string]any)["uses"] != 1.0 {
		t.Fatalf("invites %v", list)
	}
}

func TestExpiredDeletedAndPublicInvitesStopWorking(t *testing.T) {
	h, v, _, staff, carol := inviteHub(t)
	now := clock
	h.now = func() time.Time { return now }
	day, _ := createInvite(t, staff, 86400, 0)
	gone, list := createInvite(t, staff, 0, 0)
	now = now.Add(24 * time.Hour)
	redeem(carol, day)
	notValid(t, carol)

	id := strconv.Itoa(int(list[1].(map[string]any)["id"].(float64)))
	carol.Handle([]byte(`{"type":"delete-invite","invite":` + id + `}`))
	if m := next(t, carol); m["type"] != "error" {
		t.Fatalf("carol got %v", m)
	}
	staff.Handle([]byte(`{"type":"delete-invite","invite":` + id + `}`))
	if list := invitesOf(t, staff); len(list) != 0 {
		t.Fatalf("invites %v", list)
	}
	redeem(carol, gone)
	notValid(t, carol)

	// The channel is public now: its links do not work, and go.
	public, _ := createInvite(t, staff, 0, 0)
	v.SetPrivate(1, 101, false, nil)
	redeem(carol, public)
	notValid(t, carol)
	h.PrivateChanged()
	if left, _ := h.store.Invites(101, now); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

// Members: bob (in every private channel's list, see Private) and who
// an invite added; others who see one see it by an ACL.
func (f *fakeVoice) InPrivate(session, channel uint32) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hidden[channel] && (session == 2 || f.added[session])
}

// An invite to a private category: a member of it, its first channel opens.
func TestRedeemACategoryInvite(t *testing.T) {
	h, v, secret, staff, carol := inviteHub(t)
	manageOK(t, staff, `{"type":"create-category","name":"Games"}`)
	h.mu.Lock()
	cat := h.categories[0]
	h.mu.Unlock()
	manageOK(t, staff, `{"type":"set-category","channel":`+strconv.FormatInt(secret, 10)+`,"category":`+strconv.FormatInt(cat.ID, 10)+`}`)
	v.mu.Lock()
	v.hidden[cat.Mumble] = true
	v.mu.Unlock()
	staff.Handle([]byte(`{"type":"create-invite","voice":` + strconv.Itoa(int(cat.Mumble)) + `,"seconds":0,"uses":1}`))
	m := next(t, staff)
	token, _ := m["token"].(string)
	if m["type"] != "invite-created" || token == "" {
		t.Fatalf("staff got %v", m)
	}
	redeem(carol, token)
	for {
		m = next(t, carol)
		if m["type"] == "invite-joined" || m["type"] == "error" {
			break
		}
	}
	if m["type"] != "invite-joined" || m["voice"] != float64(cat.Mumble) || m["channel"] != float64(secret) || m["category"] != true {
		t.Fatalf("carol got %v", m)
	}
	if !v.InPrivate(3, cat.Mumble) {
		t.Fatal("carol is not a member")
	}
}

// A public channel does not leave a private category (its history would
// be everyone's), nor does a private category go while it holds channels.
func TestPrivateCategoriesKeepTheirChannels(t *testing.T) {
	h, v, secret, staff, _ := inviteHub(t)
	general := h.channels[0].ID
	manageOK(t, staff, `{"type":"create-category","name":"Games"}`)
	h.mu.Lock()
	cat := h.categories[0]
	h.mu.Unlock()
	set := func(ch, to int64) string {
		return `{"type":"set-category","channel":` + strconv.FormatInt(ch, 10) + `,"category":` + strconv.FormatInt(to, 10) + `}`
	}
	manageOK(t, staff, set(general, cat.ID))
	manageOK(t, staff, set(secret, cat.ID))
	v.mu.Lock()
	v.hidden[cat.Mumble] = true
	v.mu.Unlock()
	manageRefused(t, staff, set(general, 0))
	manageRefused(t, staff, `{"type":"delete-category","category":`+strconv.FormatInt(cat.ID, 10)+`}`)
	manageOK(t, staff, set(secret, 0)) // private itself: it may go
	// A public category: all may go.
	v.mu.Lock()
	delete(v.hidden, cat.Mumble)
	v.mu.Unlock()
	manageOK(t, staff, set(general, 0))
}

// A category can be private from the start.
func TestCreateAPrivateCategory(t *testing.T) {
	h, v, _, staff, _ := inviteHub(t)
	staff.limit = rate.NewLimiter(rate.Inf, 0)
	staff.Handle([]byte(`{"type":"create-category","name":"Staff","private":true}`))
	drain(staff)
	h.mu.Lock()
	cats := append([]wireCategory{}, h.categories...)
	h.mu.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(cats) != 1 || cats[0].Mumble == 0 || !v.hidden[cats[0].Mumble] {
		t.Fatalf("categories %+v, hidden %v", cats, v.hidden)
	}
}

// An invite link tells a page before the login whether it is a call (a
// valid link to a voice channel), and nothing else: a text channel's link
// and a bad one get the same answer.
func TestInviteSaysIfItIsACall(t *testing.T) {
	h, v, _, staff, _ := inviteHub(t)
	v.mu.Lock()
	v.hidden[102] = true // a private voice channel without a text channel
	v.mu.Unlock()
	text, _ := createInvite(t, staff, 0, 1)
	staff.Handle([]byte(`{"type":"create-invite","voice":102,"seconds":0,"uses":1}`))
	call, _ := next(t, staff)["token"].(string)
	for token, want := range map[string]string{call: `{"call":true}`, text: `{"call":false}`, "nope": `{"call":false}`} {
		w := httptest.NewRecorder()
		h.ServeInvite(w, httptest.NewRequest("GET", "/api/invite/"+token, nil))
		if got := strings.TrimSpace(w.Body.String()); w.Code != http.StatusOK || got != want {
			t.Errorf("%s: %d %s, want %s", token, w.Code, got, want)
		}
	}
}
