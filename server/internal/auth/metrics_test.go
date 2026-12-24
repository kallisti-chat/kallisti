package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

// metricsLogin logs in from a page of origin, at the address addr.
func metricsLogin(srv *httptest.Server, name, pw, origin, addr string) int {
	b, _ := json.Marshal(map[string]string{"name": name, "password": pw})
	req, _ := http.NewRequest("POST", srv.URL+"/api/login", strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	if origin != "https://app.example" {
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	}
	req.Header.Set("X-Forwarded-For", addr)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestFailedLoginsAreCounted(t *testing.T) {
	a, srv := setup(t)
	resp, _ := post(t, srv, "/api/accounts", map[string]string{"name": "alice", "password": "longpassword"}, nil)
	cookie := sessionCookie(resp)
	want := int64(0)
	login := func(what, name, pw, origin string, status int, adds int64) {
		t.Helper()
		if got := metricsLogin(srv, name, pw, origin, ""); got != status {
			t.Fatalf("%s: %d", what, got)
		}
		want += adds
		if got := a.FailedLogins.Load(); got != want {
			t.Errorf("%s: %d failed logins, want %d", what, got, want)
		}
	}
	const own, other = "https://app.example", "https://other.example"
	login("wrong", "alice", "wrong password", own, http.StatusUnauthorized, 1)
	login("right", "alice", "longpassword", own, http.StatusOK, 0)
	login("long name", strings.Repeat("x", maxLoginName+1), "guess", own, http.StatusUnauthorized, 1)
	login("unknown, other site", "nobody", "guess", other, http.StatusUnauthorized, 1)
	a.MumbleLogin = func(netip.Addr, string, string) (string, bool) { return "", false }
	login("Mumble refuses", "nobody", "guess", own, http.StatusUnauthorized, 1)

	if resp, v := post(t, srv, "/api/password", map[string]string{"old": "wrong", "new": "new password"}, cookie); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("password change: %d %v", resp.StatusCode, v)
	}
	if got := a.FailedLogins.Load(); got != want {
		t.Errorf("password change: %d failed logins, want %d", got, want)
	}
	if got := a.RateLimited.Load(); got != 0 {
		t.Errorf("%d rate limited", got)
	}
}

// Each refused request counts once in RateLimited.
func TestRateLimitedIsCounted(t *testing.T) {
	check := func(t *testing.T, a *Service, requests int, send func(i int) int) {
		t.Helper()
		refused := int64(0)
		for i := range requests {
			if send(i) == http.StatusTooManyRequests {
				refused++
			}
		}
		if got := a.RateLimited.Load(); refused == 0 || got != refused {
			t.Errorf("%d refused, %d counted", refused, got)
		}
	}
	t.Run("address", func(t *testing.T) {
		a, srv := setup(t)
		check(t, a, burst+3, func(int) int {
			return metricsLogin(srv, "x", "guess", "https://app.example", "")
		})
	})
	t.Run("name", func(t *testing.T) {
		a, srv := setup(t)
		post(t, srv, "/api/accounts", map[string]string{"name": "alice", "password": "longpassword"}, nil)
		a.TrustForwardedFor = true
		check(t, a, burst+5, func(i int) int {
			return metricsLogin(srv, "alice", "guess", "https://other.example", fmt.Sprintf("203.0.113.%d", i+1))
		})
	})
	t.Run("QR wait", func(t *testing.T) {
		a, srv := setup(t)
		check(t, a, 3*qrWaitBurst, func(int) int {
			resp, _ := post(t, srv, "/api/qr/wait", map[string]string{"secret": "nope"}, nil)
			return resp.StatusCode
		})
	})
}
