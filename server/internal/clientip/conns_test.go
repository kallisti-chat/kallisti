package clientip

import (
	"net/http"
	"testing"
)

func TestConns(t *testing.T) {
	c := NewConns(3, 2)
	add := func(ip string, want int) {
		t.Helper()
		if got := c.Add(ip); got != want {
			t.Errorf("%s: %d, want %d", ip, got, want)
		}
	}
	add("2001:db8:1:2::1", 0)
	add("2001:db8:1:2::2", 0)
	add("2001:db8:1:2::3", http.StatusTooManyRequests) // the same /64
	add("192.0.2.1", 0)
	add("192.0.2.2", http.StatusServiceUnavailable) // the total
	c.Remove("2001:db8:1:2::1")
	add("2001:db8:1:2::3", 0) // refused ones were not counted
	c.Remove("2001:db8:1:2::2")
	c.Remove("2001:db8:1:2::3")
	c.Remove("192.0.2.1")
	if c.active != 0 || len(c.perIP) != 0 {
		t.Errorf("left over: %d, %v", c.active, c.perIP)
	}
}
