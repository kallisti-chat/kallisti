package mumbled

import "testing"

// The disk warning and the server's settings are for admins only.
func TestIsAdminByRole(t *testing.T) {
	s, addr := rolesServer(t)
	su := superUser(t, addr)
	admin, adminID := registered(t, addr, "admin")
	mod, modID := registered(t, addr, "mod")
	user, _ := registered(t, addr, "user")
	guest := dial(t, addr, "guest")
	if err := s.SetAdmin(su.session, adminID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetModerator(su.session, modID, true); err != nil {
		t.Fatal(err)
	}
	for c, want := range map[*testClient]bool{su: true, admin: true, mod: false, user: false, guest: false} {
		if s.IsAdmin(c.session) != want {
			t.Errorf("session %d: IsAdmin is %v", c.session, !want)
		}
	}
}
