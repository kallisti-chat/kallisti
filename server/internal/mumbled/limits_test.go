package mumbled

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/mumble/pb"
)

// plainUDP sends one unencrypted packet and returns the reply.
func plainUDP(t *testing.T, addr string, packet []byte) []byte {
	t.Helper()
	raddr, _ := net.ResolveUDPAddr("udp", addr)
	conn, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write(packet)
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("no reply: %v", err)
	}
	return buf[:n]
}

func TestServerListPing(t *testing.T) {
	addr := startWith(t, "127.0.0.1", Config{MaxUsers: 50})
	dial(t, addr, "alice")
	ident := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	reply := plainUDP(t, addr, append([]byte{0, 0, 0, 0}, ident...))
	if len(reply) != 24 || binary.BigEndian.Uint32(reply) != 0x010500 || !bytes.Equal(reply[4:12], ident) {
		t.Fatalf("reply %x", reply)
	}
	users, max, bw := binary.BigEndian.Uint32(reply[12:]), binary.BigEndian.Uint32(reply[16:]), binary.BigEndian.Uint32(reply[20:])
	if users != 1 || max != 50 || bw != maxBandwidth {
		t.Fatalf("users %d max %d bandwidth %d", users, max, bw)
	}
}

func TestExtendedPing(t *testing.T) {
	addr := startWith(t, "127.0.0.1", Config{MaxUsers: 50})
	req := []byte{1}
	req = protowire.AppendTag(req, 1, protowire.VarintType)
	req = protowire.AppendVarint(req, 777)
	req = protowire.AppendTag(req, 2, protowire.VarintType)
	req = protowire.AppendVarint(req, 1)
	reply := plainUDP(t, addr, req)
	if reply[0] != 1 {
		t.Fatalf("reply %x", reply)
	}
	fields := map[protowire.Number]uint64{}
	b := reply[1:]
	for len(b) > 0 {
		num, _, n := protowire.ConsumeTag(b)
		v, m := protowire.ConsumeVarint(b[n:])
		fields[num], b = v, b[n+m:]
	}
	if fields[1] != 777 || fields[3] != versionV2 || fields[5] != 50 || fields[6] != maxBandwidth {
		t.Fatalf("fields %v", fields)
	}
}

func TestServerFull(t *testing.T) {
	db := testDB(t)
	addr := startWith(t, "127.0.0.1", Config{MaxUsers: 1, DB: db})
	dial(t, addr, "alice")
	c, _ := tryDial(t, addr, "bob")
	var r pb.Reject
	proto.Unmarshal(c.expect(mumble.TypeReject), &r)
	if r.GetType() != pb.Reject_ServerFull {
		t.Fatalf("reject %v", &r)
	}
}

func TestConnectionsPerIP(t *testing.T) {
	addr := startWith(t, "127.0.0.1", Config{MaxPerIP: 2})
	dial(t, addr, "alice")
	dial(t, addr, "bob")
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err == nil {
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = conn.Read(make([]byte, 1))
		conn.Close()
	}
	if err == nil {
		t.Fatal("a third connection from one IP was served")
	}
}

func TestConnectionCounts(t *testing.T) {
	var c conns
	a := netip.MustParseAddr("10.0.0.1")
	if !c.add(a, 2) || !c.add(a, 2) || c.add(a, 2) {
		t.Fatal("per-IP limit")
	}
	c.authenticated(a)
	c.remove(a, false)
	c.remove(a, true)
	if len(c.perIP) != 0 || c.pending != 0 {
		t.Fatalf("left over: %v pending %d", c.perIP, c.pending)
	}
	// One IPv6 network counts as one address.
	x, y := netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("2001:db8::2")
	if !c.add(x, 1) || c.add(y, 1) {
		t.Fatal("a /64 is one address")
	}
	// No per-IP limit (0): only the handshake cap.
	var d conns
	for i := range maxPending {
		if !d.add(netip.AddrFrom4([4]byte{10, 1, byte(i >> 8), byte(i)}), 0) {
			t.Fatalf("refused connection %d", i)
		}
	}
	if d.add(netip.MustParseAddr("10.9.9.9"), 0) {
		t.Fatal("more open handshakes than the cap")
	}
	if len(d.pendingPerIP) != maxPending {
		t.Fatalf("a refused connection was counted: %d addresses", len(d.pendingPerIP))
	}
}

// One IPv6 /64, and IPv4 with its mapped form, share the open handshakes.
func TestPendingCountsPerAddress(t *testing.T) {
	other := netip.MustParseAddr("2001:db8:0:1::1")
	for _, p := range [][2]string{{"2001:db8::1", "2001:db8::ffff:2"}, {"192.0.2.1", "::ffff:192.0.2.1"}} {
		var c conns
		x, y := netip.MustParseAddr(p[0]), netip.MustParseAddr(p[1])
		for i := range maxPendingPerIP {
			if !c.add([]netip.Addr{x, y}[i%2], 0) {
				t.Fatalf("%v: refused connection %d", p, i)
			}
		}
		if c.add(x, 0) || c.add(y, 0) {
			t.Fatalf("%v: not counted together", p)
		}
		if !c.add(other, 0) {
			t.Fatalf("%v: another /64 is refused", p)
		}
		c.remove(other, true)
		c.authenticated(y)
		if !c.add(x, 0) || c.add(x, 0) {
			t.Fatalf("%v: a login did not free one place", p)
		}
		c.remove(x, false) // the one that logged in
		for range maxPendingPerIP {
			c.remove(y, true)
		}
		if len(c.perIP) != 0 || len(c.pendingPerIP) != 0 || c.pending != 0 {
			t.Fatalf("%v: left over: %v %v pending %d", p, c.perIP, c.pendingPerIP, c.pending)
		}
	}
}

// pipeListener hands Serve pipes that claim any remote address: a test
// host may have only one loopback address.
type pipeListener chan net.Conn

func (l pipeListener) Accept() (net.Conn, error) {
	if c, ok := <-l; ok {
		return c, nil
	}
	return nil, net.ErrClosed
}

func (l pipeListener) Close() error   { close(l); return nil }
func (l pipeListener) Addr() net.Addr { return nil }

func (l pipeListener) dial(t *testing.T, ip netip.Addr) net.Conn {
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close() })
	l <- fromConn{b, net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, 1))}
	return a
}

type fromConn struct {
	net.Conn
	from net.Addr
}

func (c fromConn) RemoteAddr() net.Addr { return c.from }

// In a synctest bubble, so the handshake timeout takes no real time.
func TestOpenHandshakesPerAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, err := New(Config{})
		if err != nil {
			t.Fatal(err)
		}
		ln := make(pipeListener)
		go s.Serve(ln)
		t.Cleanup(func() {
			ln.Close()
			s.Close()
		})
		a, b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
		// open checks a's open handshakes; no other address keeps any.
		open := func(when string, n int) {
			t.Helper()
			synctest.Wait()
			s.conns.mu.Lock()
			defer s.conns.mu.Unlock()
			if got := s.conns.pendingPerIP[a]; got != n || s.conns.pending != n {
				t.Fatalf("%s: %d open from the address, %d in all, want %d", when, got, s.conns.pending, n)
			}
		}
		var silent []net.Conn
		for range maxPendingPerIP {
			silent = append(silent, ln.dial(t, a))
		}
		over := ln.dial(t, a)
		over.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := over.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("a handshake over the limit was not refused: %v", err)
		}
		open("after a refusal", maxPendingPerIP)
		joined(t, startClient(t, ln.dial(t, b), 1, 5, "bob", ""))
		joined(t, webClient(t, s, Origin{Host: a}, "webby")) // not counted
		open("after other logins", maxPendingPerIP)

		silent[0].Close()
		open("after a close", maxPendingPerIP-1)
		alice := joined(t, startClient(t, ln.dial(t, a), 1, 5, "alice", ""))
		open("after a login", maxPendingPerIP-1)
		startClient(t, ln.dial(t, a), 1, 5, "two words", "").expect(mumble.TypeReject)
		open("after a reject", maxPendingPerIP-1)
		time.Sleep(handshakeTimeout)
		open("after the timeout", 0)
		if n := len(s.conns.pendingPerIP); n != 0 {
			t.Fatalf("%d addresses left in pendingPerIP", n)
		}
		alice.send(mumble.TypePing, &pb.Ping{})
		alice.expect(mumble.TypePing) // still connected
	})
}

func TestLoginFailuresCountIPv6Slash64s(t *testing.T) {
	var l logins
	for range maxLoginFailures {
		l.failed(netip.MustParseAddr("2001:db8:1:2::1"))
	}
	if !l.blocked(netip.MustParseAddr("2001:db8:1:2::2")) {
		t.Error("the same /64 is not blocked")
	}
	if l.blocked(netip.MustParseAddr("2001:db8:1:3::1")) {
		t.Error("another /64 is blocked")
	}
	for range maxLoginFailures {
		l.failed(netip.MustParseAddr("192.0.2.1"))
	}
	if l.blocked(netip.MustParseAddr("192.0.2.2")) {
		t.Error("another IPv4 address is blocked")
	}
}

func TestParsePingRefusesOtherBytes(t *testing.T) {
	for _, b := range [][]byte{{0x0a, 0x01, 0x00}, {0x08}, {0x18, 0x01}} {
		if _, _, ok := parsePing(b); ok {
			t.Errorf("accepted %x", b)
		}
	}
}

func TestSuperUserJoinsAFullServer(t *testing.T) {
	db := testDB(t)
	setAdminPassword(db, "admin")
	addr := startWith(t, "127.0.0.1", Config{MaxUsers: 1, DB: db})
	dial(t, addr, "alice")
	superUser(t, addr)
}

func TestVoiceTargetsAreRateLimited(t *testing.T) {
	s, addr := startServerAndListen(t, "127.0.0.1", Config{}, openACL)
	alice := dial(t, addr, "alice")
	bob := dial(t, addr, "bob")
	s.mu.Lock()
	limiter := s.clients[alice.session].targetLimiter
	s.mu.Unlock()
	limiter.SetLimit(0)
	limiter.SetBurst(0) // empty, and it does not fill up
	alice.send(mumble.TypeVoiceTarget, &pb.VoiceTarget{Id: proto.Uint32(1), Targets: []*pb.VoiceTarget_Target{{Session: []uint32{bob.session}}}})
	alice.send(mumble.TypePing, &pb.Ping{})
	alice.expect(mumble.TypePing) // the target came first
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.state.Users[alice.session].Targets); n != 0 {
		t.Fatalf("%d targets", n)
	}
}
