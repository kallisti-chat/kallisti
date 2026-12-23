package stream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"kallisti.chat/server/internal/clientip"
)

func dialStream(t *testing.T, srv *httptest.Server, token string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	ws.Write(ctx, websocket.MessageText, []byte(`{"type":"auth","token":"`+token+`"}`))
	return ws
}

func readText(t *testing.T, ws *websocket.Conn, want string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %q: %v", want, err)
		}
		if typ != websocket.MessageText {
			continue
		}
		var m map[string]any
		json.Unmarshal(data, &m)
		if m["type"] == want {
			return m
		}
	}
}

func TestHandlerForwardsFrames(t *testing.T) {
	hub := New(&fakeVoice{channels: map[uint32]uint32{1: 5, 2: 5}})
	tokens := NewTokens()
	srv := httptest.NewServer(&Handler{Hub: hub, Redeem: tokens.Redeem, AllowedOrigins: []string{"*"}, BytesPerSecond: 1 << 20})
	defer srv.Close()
	streamer := dialStream(t, srv, tokens.Issue(guest(1)))
	viewer := dialStream(t, srv, tokens.Issue(guest(2)))
	ctx := context.Background()
	streamer.Write(ctx, websocket.MessageText, []byte(`{"type":"start","codec":"vp8","width":640,"height":360}`))
	readText(t, streamer, "started")
	viewer.Write(ctx, websocket.MessageText, []byte(`{"type":"watch","session":1}`))
	readText(t, viewer, "stream")
	readText(t, streamer, "keyframe")
	streamer.Write(ctx, websocket.MessageBinary, frame(true, 42))
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		typ, data, err := viewer.Read(rctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ == websocket.MessageBinary {
			if data[3] != 1 || data[len(data)-1] != 42 {
				t.Fatalf("frame %v", data)
			}
			break
		}
	}
	// A token works once.
	again := dialStream(t, srv, "nope")
	if _, _, err := again.Read(rctx); err == nil {
		t.Fatal("a bad token was let in")
	}
}

func TestHandlerDynamicLimits(t *testing.T) {
	hub := New(&fakeVoice{channels: map[uint32]uint32{1: 5}})
	tokens := NewTokens()
	srv := httptest.NewServer(&Handler{
		Hub:            hub,
		Redeem:         tokens.Redeem,
		AllowedOrigins: []string{"*"},
		BytesPerSecond: 1 << 20,
		Limits: func() (int, int, int) {
			return 2_000_000, 1080, 30
		},
	})
	defer srv.Close()
	ws := dialStream(t, srv, tokens.Issue(guest(1)))
	ready := readText(t, ws, "ready")
	limits, ok := ready["limits"].(map[string]any)
	if !ok || limits["bytesPerSecond"] != float64(2_000_000) || limits["maxSide"] != float64(1080) || limits["maxFps"] != float64(30) {
		t.Fatalf("expected dynamic limits, got %v", ready)
	}
}

// The admins' largest side holds on the server too, not only in our client.
func TestHandlerRefusesAPictureAboveTheLimit(t *testing.T) {
	hub := New(&fakeVoice{channels: map[uint32]uint32{1: 5}})
	tokens := NewTokens()
	srv := httptest.NewServer(&Handler{
		Hub: hub, Redeem: tokens.Redeem, AllowedOrigins: []string{"*"}, BytesPerSecond: 1 << 20,
		Limits: func() (int, int, int) { return 1 << 20, 1280, 30 },
	})
	defer srv.Close()
	ws := dialStream(t, srv, tokens.Issue(guest(1)))
	ctx := context.Background()
	ws.Write(ctx, websocket.MessageText, []byte(`{"type":"start","codec":"vp8","width":1920,"height":1080}`))
	if m := readText(t, ws, "error"); !strings.Contains(m["message"].(string), "1280") {
		t.Fatalf("got %v", m)
	}
	ws.Write(ctx, websocket.MessageText, []byte(`{"type":"start","codec":"vp8","width":1280,"height":720}`))
	readText(t, ws, "started")
}

// dialFrom opens a connection as the proxy would for a client at ip, and
// sends nothing. The status is the refusal's, or 101.
func dialFrom(t *testing.T, srv *httptest.Server, ip string) (*websocket.Conn, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"),
		&websocket.DialOptions{HTTPHeader: http.Header{"X-Forwarded-For": {ip}}})
	if resp == nil {
		t.Fatal(err)
	}
	if err == nil {
		t.Cleanup(func() { ws.CloseNow() })
	}
	return ws, resp.StatusCode
}

func limitedServer(t *testing.T, max, maxPerIP int) (*httptest.Server, *Tokens) {
	t.Helper()
	tokens := NewTokens()
	srv := httptest.NewServer(&Handler{
		Hub: New(&fakeVoice{channels: map[uint32]uint32{1: 5}}), Redeem: tokens.Redeem,
		AllowedOrigins: []string{"*"}, BytesPerSecond: 1 << 20,
		Conns: clientip.NewConns(max, maxPerIP), TrustForwardedFor: true,
	})
	t.Cleanup(srv.Close)
	return srv, tokens
}

// Connections count before they send a token.
func TestHandlerLimitsConnections(t *testing.T) {
	srv, _ := limitedServer(t, 3, 2)
	for _, c := range []struct {
		ip   string
		want int
	}{
		{"2001:db8:1:2::1", http.StatusSwitchingProtocols},
		{"2001:db8:1:2::2", http.StatusSwitchingProtocols},
		{"2001:db8:1:2::3", http.StatusTooManyRequests}, // the same /64
		{"192.0.2.1", http.StatusSwitchingProtocols},
		{"192.0.2.2", http.StatusServiceUnavailable}, // the total
	} {
		if _, got := dialFrom(t, srv, c.ip); got != c.want {
			t.Errorf("%s: %d, want %d", c.ip, got, c.want)
		}
	}
}

func TestHandlerFreesThePlace(t *testing.T) {
	auth := func(t *testing.T, ws *websocket.Conn, token string) {
		t.Helper()
		if err := ws.Write(context.Background(), websocket.MessageText, []byte(`{"type":"auth","token":"`+token+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	for name, end := range map[string]func(*testing.T, *websocket.Conn, *Tokens){
		"close": func(t *testing.T, ws *websocket.Conn, tokens *Tokens) {
			auth(t, ws, tokens.Issue(guest(1)))
			readText(t, ws, "ready")
			ws.Close(websocket.StatusNormalClosure, "")
		},
		"gone before the token": func(_ *testing.T, ws *websocket.Conn, _ *Tokens) { ws.CloseNow() },
		"bad token": func(t *testing.T, ws *websocket.Conn, _ *Tokens) {
			auth(t, ws, "nope")
			ws.Read(context.Background()) // answers the server's close
		},
		// The server ends it after authTimeout.
		"timeout": func(_ *testing.T, ws *websocket.Conn, _ *Tokens) { ws.Read(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv, tokens := limitedServer(t, 1, 1)
			ws, status := dialFrom(t, srv, "192.0.2.1")
			if ws == nil {
				t.Fatalf("first: %d", status)
			}
			if _, status := dialFrom(t, srv, "192.0.2.1"); status != http.StatusServiceUnavailable {
				t.Fatalf("second: %d, want 503", status)
			}
			end(t, ws, tokens)
			// The handler returns a moment after the client sees the end.
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if _, status := dialFrom(t, srv, "192.0.2.1"); status == http.StatusSwitchingProtocols {
					return
				} else if time.Now().After(deadline) {
					t.Fatalf("the place is still taken: %d", status)
				}
			}
		})
	}
}
