package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"kallisti.chat/server/internal/bridge"
	"kallisti.chat/server/internal/config"
	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/sidecar"
)

// nameClient is a connection's chat side: the events it got, by type.
func nameClient(t *testing.T, h *sidecar.Hub, id mumble.Identity) (request func(string, any), event func(string) map[string]any) {
	c := h.Connect()
	t.Cleanup(c.Close)
	c.SetIdentity(id)
	request = func(typ string, name any) {
		raw, _ := json.Marshal(map[string]any{"type": typ, "name": name})
		c.Handle(raw)
	}
	event = func(typ string) map[string]any {
		t.Helper()
		for end := time.After(5 * time.Second); ; {
			select {
			case raw := <-c.Outbox():
				var m map[string]any
				if json.Unmarshal(raw, &m); m["type"] == typ {
					return m
				}
			case <-end:
				t.Fatalf("no %s event", typ)
			}
		}
	}
	return request, event
}

// With the real voice server and accounts: nobody logs in, connects or is
// known to Mumble by a display name, and it stays over a restart.
func TestDisplayNameOnTheBuiltInServer(t *testing.T) {
	s := newMetricsServer(t)
	const pw = "a long password"
	cert := s.account(t, "bob", pw)
	s.join(t, bridge.Upstream{IP: "203.0.113.5", AccountName: "bob", Cert: &cert}, "bob", "", mumble.TypeServerSync)
	user, ok := s.hub.PushUser("bob")
	if !ok {
		t.Fatal("bob is not registered")
	}
	session, _ := s.b.sessionOf("bob")
	set, event := nameClient(t, s.hub, mumble.Identity{Session: session, Name: "bob", Registered: true, UserID: user})
	set("set-display-name", "Eve")
	if m := event("display-name"); m["name"] != "Eve" || m["id"] != float64(user) || m["showHandle"] != false {
		t.Fatalf("got %v", m)
	}
	// Mumble, the registration and the web account know only bob.
	if n := s.b.srv.Users()[user]; n != "bob" {
		t.Fatalf("registration %q", n)
	}
	if o := s.b.srv.Online()[user]; o.Name != "bob" {
		t.Fatalf("online as %q", o.Name)
	}
	s.webLogin(t, "203.0.113.6", "bob", pw, http.StatusOK)
	s.webLogin(t, "203.0.113.6", "Eve", pw, http.StatusUnauthorized)
	if acc, _ := accountLogin(s.db)("Eve", pw); acc != nil {
		t.Fatalf("a Mumble login as %+v", acc)
	}
	if s.b.nameTaken("eve") {
		t.Fatal("a display name takes a handle")
	}
	if _, ok := s.hub.PushUser("Eve"); ok {
		t.Fatal("pushes by a display name")
	}
	// So the name is free as a handle. Then both show their handles.
	s.online(t, "eve", "203.0.113.7")
	eve, ok := s.hub.PushUser("eve")
	if !ok || eve == user {
		t.Fatalf("eve is user %d", eve)
	}
	for range 2 {
		if m := event("display-name"); m["showHandle"] != true {
			t.Fatalf("got %v", m)
		}
	}
	// The next start, with the same database.
	hub, err := sidecar.NewHub(s.db, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := startBuiltin(&config.Builtin{Listen: "127.0.0.1:0", ServerName: "again", MaxUsers: 10, CertDir: filepath.Dir(s.cfg.DBPath)}, s.db, hub, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	_, event = nameClient(t, hub, mumble.Identity{Session: 99, Name: "visitor"})
	want := fmt.Sprint([]any{map[string]any{"id": user, "name": "Eve", "showHandle": true}, map[string]any{"id": eve, "name": "", "showHandle": true}})
	if got := fmt.Sprint(event("ready")["displayNames"]); got != want {
		t.Fatalf("after a restart: %s, want %s", got, want)
	}
}
