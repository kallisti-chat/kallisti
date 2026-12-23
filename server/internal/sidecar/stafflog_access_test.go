package sidecar

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/stafflog/stafflogtest"
	"kallisti.chat/server/internal/store"
)

// logged sends a request of mod (user 10) and checks its one line: action,
// target and more. Without want: no line.
func logged(t *testing.T, c *Conn, lines *stafflogtest.Lines, req string, want ...string) {
	t.Helper()
	drain(c)
	do(c, "%s", req)
	if len(want) == 0 {
		lines.None()
		return
	}
	lines.Want(append([]string{"by_id", "10", "action", want[0], "target", want[1]}, want[2:]...)...)
}

// Registration, invites, webhooks and recovery links: who gets in.
func TestAccessChangesAreLogged(t *testing.T) {
	h, _, _ := privateHub(t)
	if _, err := h.store.CreateAccount(store.Account{Name: "carol", PasswordHash: "x", CertPEM: []byte("c"), KeyPEM: []byte("k")}, clock, ""); err != nil {
		t.Fatal(err)
	}
	mod, bob := threadUser(t, h, 1, "mod", 10), threadUser(t, h, 3, "bob", 30)
	lines, bobs := stafflogtest.Watch(t, "mod"), stafflogtest.Watch(t, "bob")
	general := fmt.Sprint(h.channels[0].ID)
	var secrets []string
	step := func(req string, want ...string) {
		t.Helper()
		logged(t, mod, lines, req, want...)
	}
	made := func(typ string) string { // the token in the answer
		t.Helper()
		token, _ := nextOf(t, mod, typ)["token"].(string)
		secrets = append(secrets, token, inviteHash(token), inviteHash("registration:"+token), inviteHash("recovery:"+token))
		return token
	}

	step(`{"type":"set-invite-only","on":true}`, "set-invite-only", "server", "on", "true")
	step(`{"type":"set-invite-only","on":true}`)
	step(`{"type":"create-registration-invite","seconds":86400,"uses":2}`,
		"create-registration-invite", "registration-invite:1", "max_uses", "2", "duration", "24h0m0s")
	made("registration-invite-created")
	step(`{"type":"create-invite","voice":101,"uses":5}`, "create-invite", "invite:1", "voice", "101", "max_uses", "5", "duration", "forever")
	redeem(bob, made("invite-created"))
	step(`{"type":"create-webhook","channel":`+general+`,"name":"CI"}`, "create-webhook", "webhook:1", "channel", general)
	made("webhook-created")
	step(`{"type":"rename-webhook","webhook":1,"name":" CI "}`)
	step(`{"type":"remove-webhook-picture","webhook":1}`)
	if _, err := h.store.SetWebhookPicture(1, []byte("png"), clock); err != nil {
		t.Fatal(err)
	}
	step(`{"type":"recovery-link","user":7}`, "recovery-link", "user:7", "name", "carol", "kind", "recovery")
	made("recovery-link")
	step(`{"type":"recovery-link","user":9}`, "recovery-link", "user:9", "name", "feld", "kind", "claim")
	made("recovery-link")
	step(`{"type":"recovery-link","user":8}`) // refused

	changes := []struct {
		req  string
		want []string
	}{
		{`{"type":"set-invite-only","on":false}`, []string{"set-invite-only", "server", "on", "false"}},
		{`{"type":"rename-webhook","webhook":1,"name":"new"}`, []string{"rename-webhook", "webhook:1", "channel", general}},
		{`{"type":"remove-webhook-picture","webhook":1}`, []string{"remove-webhook-picture", "webhook:1", "channel", general}},
		{`{"type":"delete-webhook","webhook":1}`, []string{"delete-webhook", "webhook:1", "channel", general}},
		{`{"type":"delete-invite","invite":1}`, []string{"delete-invite", "invite:1", "voice", "101"}},
		{`{"type":"delete-registration-invite","invite":1}`, []string{"delete-registration-invite", "registration-invite:1"}},
	}
	for _, c := range changes { // bob may not
		do(bob, "%s", c.req)
	}
	do(bob, `{"type":"create-registration-invite"}`)
	do(bob, `{"type":"create-invite","voice":101}`)
	do(bob, `{"type":"create-webhook","channel":%s,"name":"x"}`, general)
	do(bob, `{"type":"recovery-link","user":7}`)
	bobs.None()
	for _, c := range changes {
		step(c.req, c.want...)
		step(c.req) // again: nothing changes
	}
	if m := next(t, mod); m["type"] == "error" { // the last: an invite gone already
		t.Errorf("deleted twice: %v", m)
	}

	for _, s := range append(secrets, "feldcert") {
		if s == "" || strings.Contains(lines.Text(), s) {
			t.Errorf("secret %q in %s", s, lines.Text())
		}
	}

	// Nothing can be saved.
	h.store.Close()
	step(`{"type":"set-invite-only","on":true}`)
	step(`{"type":"create-registration-invite"}`)
	step(`{"type":"create-invite","voice":101}`)
	step(`{"type":"create-webhook","channel":` + general + `,"name":"x"}`)
	step(`{"type":"recovery-link","user":9}`)
}

// The token's upload is logged as by who asked for it, whoever has the name
// by then.
func TestUploadsAreByWhoGotTheToken(t *testing.T) {
	h := newHub(t, "general")
	h.SetVoice(&fakeVoice{}, "")
	mod := threadUser(t, h, 1, "mod", 10)
	createWebhook(t, mod, h.channels[0].ID, "CI")
	do(mod, `{"type":"webhook-picture-token","webhook":1}`)
	token := nextOf(t, mod, "upload-token")["token"].(string)
	mod.Close()
	threadUser(t, h, 2, "mod", 20)
	if _, by, ok := h.RedeemWebhookPictureToken(token); !ok || by != (mumble.Identity{Session: 1, Name: "mod", Registered: true, UserID: 10}) {
		t.Errorf("got %+v %v", by, ok)
	}
}

// changedMeanwhile: a request that waits for another change is compared with
// what that one saved.
func changedMeanwhile(t *testing.T, h *Hub, mod *Conn, req string, other func() error) {
	t.Helper()
	done := make(chan struct{})
	h.manageMu.Lock()
	go func() { do(mod, "%s", req); close(done) }()
	time.Sleep(50 * time.Millisecond) // without the lock it would be done by now
	err := other()
	h.manageMu.Unlock()
	<-done
	if err != nil {
		t.Fatal(err)
	}
}

func TestInviteOnlyChangedMeanwhileIsLogged(t *testing.T) {
	h := newHub(t, "general")
	h.SetVoice(&fakeVoice{}, "")
	mod, lines := threadUser(t, h, 1, "mod", 10), stafflogtest.Watch(t, "mod")
	changedMeanwhile(t, h, mod, `{"type":"set-invite-only","on":false}`, func() error { return h.store.SetInviteOnly(true) })
	lines.Want("by_id", "10", "action", "set-invite-only", "target", "server", "on", "false")
}

// meanwhile runs once, between a request's checks and its change.
type meanwhileVoice struct {
	*fakeVoice
	meanwhile func()
}

func (v *meanwhileVoice) ModeratesIn(session, channel uint32) bool {
	if f := v.meanwhile; f != nil {
		v.meanwhile = nil
		f()
	}
	return v.fakeVoice.ModeratesIn(session, channel)
}

// Ids of deleted invites are used again.
func TestDeletedInviteIsLoggedWithItsChannel(t *testing.T) {
	h, v, _ := privateHub(t)
	mod, lines := threadUser(t, h, 1, "mod", 10), stafflogtest.Watch(t, "mod")
	h.store.AddInvite("a", store.Invite{Channel: 101})
	h.SetVoice(&meanwhileVoice{v, func() {
		h.store.DeleteInvite(1)
		h.store.AddInvite("b", store.Invite{Channel: 102})
	}}, "")
	do(mod, `{"type":"delete-invite","invite":1}`)
	lines.Want("by_id", "10", "action", "delete-invite", "target", "invite:1", "voice", "102")
	if m := next(t, mod); m["type"] != "invites" || m["voice"] != 101.0 { // the one they may see
		t.Errorf("answer %v", m)
	}
}

// An upload does not wait for the hub: a picture that was there and is gone
// has its line.
func TestWebhookPictureRemovedDuringAnUploadIsLogged(t *testing.T) {
	h := newHub(t, "general")
	h.SetVoice(&fakeVoice{}, "")
	mod := threadUser(t, h, 1, "mod", 10)
	createWebhook(t, mod, h.channels[0].ID, "CI")
	lines := stafflogtest.Watch(t, "mod")
	for range 300 {
		h.store.RemoveWebhookPicture(1)
		before, done := strings.Count(lines.Text(), "\n"), make(chan struct{})
		go func() { h.store.SetWebhookPicture(1, []byte("png"), clock); close(done) }()
		do(mod, `{"type":"remove-webhook-picture","webhook":1}`)
		<-done
		drain(mod)
		_, _, err := h.store.WebhookPicture(1)
		if gone, logged := err != nil, strings.Count(lines.Text(), "\n") > before; gone != logged {
			t.Fatalf("gone %v, logged %v", gone, logged)
		}
	}
}
