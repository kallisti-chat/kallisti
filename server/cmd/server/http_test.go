package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"kallisti.chat/server/internal/auth"
	"kallisti.chat/server/internal/store"
)

func TestNosniffResponses(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	accounts := &auth.Service{Store: db, Now: time.Now, AllowedOrigins: []string{"https://app.example"}}
	mux := http.NewServeMux()
	for _, path := range auth.Paths {
		mux.Handle(path, accounts)
	}
	mux.HandleFunc("/media", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "clip.mp4", time.Time{}, strings.NewReader("0123456789"))
	})
	mux.HandleFunc("/oauth/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	})

	for _, tc := range []struct {
		name, method, path string
		status             int
	}{
		{"server info", "GET", "/api/server", http.StatusOK},
		{"unauthenticated", "GET", "/api/me", http.StatusUnauthorized},
		{"invalid content type", "POST", "/api/login", http.StatusUnsupportedMediaType},
		{"preflight", "OPTIONS", "/api/login", http.StatusNoContent},
		{"auth redirect", "GET", "/oauth/redirect", http.StatusFound},
		{"mux redirect", "GET", "/api/qr", http.StatusTemporaryRedirect},
		{"not found", "GET", "/missing", http.StatusNotFound},
		{"media range", "GET", "/media", http.StatusPartialContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Header.Set("Origin", "https://app.example")
			if tc.path == "/media" {
				r.Header.Set("Range", "bytes=2-5")
			}
			before, after := httptest.NewRecorder(), httptest.NewRecorder()
			mux.ServeHTTP(before, r)
			nosniff(mux).ServeHTTP(after, r)
			if after.Code != tc.status || after.Code != before.Code || after.Body.String() != before.Body.String() {
				t.Fatalf("response changed: before %d %q, after %d %q; want status %d", before.Code, before.Body.String(), after.Code, after.Body.String(), tc.status)
			}
			// Inspect the headers as sent, not later changes to the writer.
			got := after.Result().Header
			if values := got.Values("X-Content-Type-Options"); !reflect.DeepEqual(values, []string{"nosniff"}) {
				t.Fatalf("nosniff header: %v", values)
			}
			want := before.Result().Header
			want.Set("X-Content-Type-Options", "nosniff")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("other headers changed: got %v, want %v", got, want)
			}
		})
	}
}

func TestNosniffWebSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	srv := httptest.NewServer(nosniff(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := w.(http.Flusher); !ok {
			t.Error("streaming writer lost Flusher")
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept WebSocket: %v", err)
			return
		}
		defer conn.CloseNow()
		kind, data, err := conn.Read(ctx)
		if err == nil {
			err = conn.Write(ctx, kind, data)
		}
		if err != nil {
			t.Errorf("echo WebSocket: %v", err)
		}
	})))
	defer srv.Close()
	conn, resp, err := websocket.Dial(ctx, srv.URL+"/ws", nil)
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("upgrade: %d %v", resp.StatusCode, resp.Header)
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	kind, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if kind != websocket.MessageText || string(data) != "hello" {
		t.Fatalf("echo: %v %q", kind, data)
	}
}

// /healthz: 200 while the database answers, 503 when it does not.
func TestHealth(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	get := func() int {
		w := httptest.NewRecorder()
		health(db.DB())(w, httptest.NewRequest("GET", "/healthz", nil))
		return w.Code
	}
	if got := get(); got != http.StatusOK {
		t.Fatalf("got %d", got)
	}
	db.Close()
	if got := get(); got != http.StatusServiceUnavailable {
		t.Fatalf("closed database: got %d", got)
	}
}

// Idle connections are closed; busy and upgraded ones are not.
func TestIdleConnections(t *testing.T) {
	var idle time.Duration // set below, before the server runs
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) {})
	// A download and an event stream: a piece, a long silence once the client
	// has it, the rest.
	gotFirst := map[string]chan struct{}{"/download": make(chan struct{}), "/events": make(chan struct{})}
	slow := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download" {
			w.Header().Set("Content-Length", "10")
		} else {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		io.WriteString(w, "first,")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
		select {
		case <-gotFirst[r.URL.Path]:
			time.Sleep(2 * idle)
			io.WriteString(w, "last")
		case <-r.Context().Done():
		}
	}
	mux.HandleFunc("/download", slow)
	mux.HandleFunc("/events", slow)
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return // the client's Dial fails
		}
		defer conn.CloseNow()
		if kind, data, err := conn.Read(r.Context()); err == nil {
			conn.Write(r.Context(), kind, data)
		}
	})

	srv := newWebServer(mux)
	if srv.IdleTimeout <= 2*time.Minute || srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Errorf("idle %v, read %v, write %v", srv.IdleTimeout, srv.ReadTimeout, srv.WriteTimeout)
	}
	// Scaled, not set: without a timeout in newWebServer there is none here.
	srv.IdleTimeout /= 1000
	idle = srv.IdleTimeout
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() }) // not defer: the subtests are parallel
	url := "http://" + ln.Addr().String()

	t.Run("idle", func(t *testing.T) {
		t.Parallel()
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		start := time.Now() // before the server can start its idle timer
		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil || resp.Close {
			t.Fatalf("not kept alive: close %v, err %v", resp.Close, err)
		}
		if _, err := br.ReadByte(); err != io.EOF {
			t.Fatalf("want EOF from the server, got %v", err)
		}
		if d := time.Since(start); d < idle {
			t.Fatalf("closed after %v", d)
		}
	})
	for path, got := range gotFirst {
		t.Run(path[1:], func(t *testing.T) {
			t.Parallel()
			client := &http.Client{Timeout: 5 * time.Second}
			resp, err := client.Get(url + path)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			first := make([]byte, len("first,"))
			if _, err := io.ReadFull(resp.Body, first); err != nil {
				t.Fatal(err)
			}
			close(got)
			if rest, err := io.ReadAll(resp.Body); err != nil || string(first)+string(rest) != "first,last" {
				t.Fatalf("got %q then %q, %v", first, rest, err)
			}
		})
	}
	t.Run("websocket", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		conn, _, err := websocket.Dial(ctx, url+"/ws", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		time.Sleep(2 * idle)
		if err := conn.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
			t.Fatal(err)
		}
		if _, data, err := conn.Read(ctx); err != nil || string(data) != "hello" {
			t.Fatalf("echo: %q, %v", data, err)
		}
	})
}
