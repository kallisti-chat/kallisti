package main

import (
	"net"
	"strconv"
	"testing"
	"time"

	"kallisti.chat/server/internal/config"
)

// A listener on one address does not answer on another.
func TestListenOneAddress(t *testing.T) {
	// The port is 0, a free one: the result is the one taken.
	open := func(addr string) string {
		ln, err := listen(config.Config{ListenAddr: addr})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		got := ln.Addr().(*net.TCPAddr)
		if addr != "" && !got.IP.Equal(net.ParseIP(addr)) {
			t.Errorf("LISTEN_ADDR=%s listens on %s", addr, got.IP)
		}
		return strconv.Itoa(got.Port)
	}
	answers := func(host, port string) bool {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), time.Second)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	}
	all, port := open(""), open("127.0.0.1")
	if !answers("127.0.0.1", port) {
		t.Error("LISTEN_ADDR=127.0.0.1 does not answer on 127.0.0.1")
	}

	// The second address must answer without LISTEN_ADDR, or its silence
	// below shows nothing. ::1 where there is IPv6, else 127.0.0.2 (local
	// on Linux, not on macOS).
	other := ""
	for _, host := range []string{"::1", "127.0.0.2"} {
		if answers(host, all) {
			other = host
			break
		}
	}
	if other == "" {
		t.Skip("no second address: neither ::1 nor 127.0.0.2 answers")
	}
	t.Logf("second address: %s", other)

	if answers(other, port) {
		t.Errorf("LISTEN_ADDR=127.0.0.1 answers on %s too", other)
	}

	if other == "::1" { // IPv6 is there: an address with colons is joined right
		if !answers("::1", open("::1")) {
			t.Error("LISTEN_ADDR=::1 does not answer on ::1")
		}
	}
}
