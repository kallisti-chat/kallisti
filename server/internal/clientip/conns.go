package clientip

import (
	"net/http"
	"sync"
)

// Conns counts open connections, in total and per address (see Key).
type Conns struct {
	max, maxPerIP int
	mu            sync.Mutex
	active        int
	perIP         map[string]int
}

func NewConns(max, maxPerIP int) *Conns {
	return &Conns{max: max, maxPerIP: maxPerIP, perIP: map[string]int{}}
}

// Add counts a new connection and returns 0, or returns the HTTP status
// that refuses it. Each counted one needs a Remove.
func (c *Conns) Add(ip string) int {
	ip = Key(ip)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.active >= c.max:
		return http.StatusServiceUnavailable
	case c.perIP[ip] >= c.maxPerIP:
		return http.StatusTooManyRequests
	}
	c.active++
	c.perIP[ip]++
	return 0
}

// Remove frees the place of a connection that Add counted.
func (c *Conns) Remove(ip string) {
	ip = Key(ip)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active--
	if c.perIP[ip]--; c.perIP[ip] <= 0 {
		delete(c.perIP, ip)
	}
}

// Active is how many connections are open.
func (c *Conns) Active() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active
}
