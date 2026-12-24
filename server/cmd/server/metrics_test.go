package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"kallisti.chat/server/internal/auth"
	"kallisti.chat/server/internal/backup"
	"kallisti.chat/server/internal/bridge"
	"kallisti.chat/server/internal/certs"
	"kallisti.chat/server/internal/config"
	"kallisti.chat/server/internal/metrics"
	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/mumble/pb"
	"kallisti.chat/server/internal/password"
	"kallisti.chat/server/internal/sidecar"
	"kallisti.chat/server/internal/store"
	"kallisti.chat/server/internal/stream"
)

// freeAddr is a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// metricsEnv sets up run() for a new server.
func metricsEnv(t *testing.T, setting string) (web string) {
	dir, web := t.TempDir(), freeAddr(t)
	// Not the settings of whoever runs the test.
	for _, k := range []string{"MUMBLE_HOST", "MUMBLE_CERT_FILE", "MUMBLE_KEY_FILE", "CERT_DIR", "RECORDING_DIR",
		"TRANSLATION_DIR", "BACKUP_DIR", "WHIP_UDP_PORT", "MUMBLED_SUPERUSER_PASSWORD",
		"OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_CLIENT_SECRET_FILE", "OIDC_NAME", "OIDC_REDIRECT_URL"} {
		t.Setenv(k, "")
	}
	for k, v := range map[string]string{
		"ALLOWED_ORIGINS": "*", "DB_PATH": dir + "/k.db", "UPLOAD_DIR": dir + "/up", "WEB_DIR": "",
		"LISTEN_PORT": web[strings.LastIndex(web, ":")+1:], "MUMBLE_LISTEN": "127.0.0.1:0", "MUMBLE_PUBLIC_PORT": "0",
		"METRICS_LISTEN": setting, "MEDIA_PREVIEWS": "0",
	} {
		t.Setenv(k, v)
	}
	return web
}

// get asks until the server is up.
func get(t *testing.T, addr, path string) (int, string) {
	t.Helper()
	client := http.Client{Timeout: 5 * time.Second}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if resp, err := client.Get("http://" + addr + path); err == nil {
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(b)
		}
	}
	t.Fatalf("no answer from %s", addr)
	return 0, ""
}

func TestMetricsPortTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	metricsEnv(t, ln.Addr().String())
	done := make(chan error, 1)
	go func() { done <- run() }()
	select {
	case err = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the server started")
	}
	if err == nil || !strings.Contains(err.Error(), "METRICS_LISTEN") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(os.Getenv("DB_PATH")); err == nil {
		t.Error("the database was opened")
	}
}

func TestMetricsOnlyOnTheirOwnPort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a process cannot interrupt itself")
	}
	if ln, err := listenMetrics(""); ln != nil || err != nil {
		t.Fatalf("without the setting: %v, %v", ln, err)
	}
	for _, on := range []bool{true, false} {
		addr, setting := freeAddr(t), ""
		if on {
			setting = addr
		}
		web := metricsEnv(t, setting)
		done := make(chan error, 1)
		go func() { done <- run() }()
		if code, _ := get(t, web, "/healthz"); code != 200 {
			t.Fatal("not healthy")
		}
		if _, body := get(t, web, "/metrics"); strings.Contains(body, "kallisti_") {
			t.Errorf("metrics on the public port (setting %q)", setting)
		}
		if on {
			if code, body := get(t, addr, "/metrics"); code != 200 || !strings.Contains(body, "\nkallisti_database_bytes ") {
				t.Errorf("metrics: %d %q", code, body)
			}
			if code, _ := get(t, addr, "/healthz"); code != 404 {
				t.Errorf("more than metrics: %d", code)
			}
		}
		self, _ := os.FindProcess(os.Getpid())
		self.Signal(os.Interrupt)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if _, err := net.Dial("tcp", addr); err == nil {
			t.Error("still listens after the end")
		}
	}
}

// What a scrape reads is closed after stop: it must not return early.
func TestMetricsStopWaitsForAScrape(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	stop := serveMetrics(ln, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	}))
	got := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/metrics")
		if err == nil {
			resp.Body.Close()
		}
		got <- err
	}()
	<-entered
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Error("stopped during a scrape")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	<-stopped
	if err := <-got; err != nil {
		t.Errorf("the scrape: %v", err)
	}
}

// mark is in everything of a user's: none of it may reach the numbers.
const mark = "Zq7x"

type metricsServer struct {
	cfg      config.Config
	db       *store.Store
	accounts *auth.Service
	hub      *sidecar.Hub
	b        *builtin
	channel  int64 // a text channel
	secrets  []string
}

func newMetricsServer(t *testing.T) *metricsServer {
	t.Setenv("MUMBLED_SUPERUSER_PASSWORD", "") // startBuiltin reads it
	dir := filepath.Join(t.TempDir(), mark)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &metricsServer{cfg: config.Config{DBPath: filepath.Join(dir, "k.db"), BackupDir: filepath.Join(dir, "backups")},
		secrets: []string{mark, dir}}
	var err error
	if s.db, err = store.Open(s.cfg.DBPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Close() })
	if err := s.db.EnsureChannels([]string{mark + "-text"}); err != nil {
		t.Fatal(err)
	}
	channels, err := s.db.Channels()
	if err != nil {
		t.Fatal(err)
	}
	s.channel = channels[0].ID
	if s.hub, err = sidecar.NewHub(s.db, time.Now); err != nil {
		t.Fatal(err)
	}
	if s.b, err = startBuiltin(&config.Builtin{Listen: "127.0.0.1:0", ServerName: mark, MaxUsers: 100, CertDir: dir}, s.db, s.hub, "", nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.b.close)
	s.accounts = &auth.Service{Store: s.db, Now: time.Now, MumbleLogin: s.b.srv.CheckPassword}
	return s
}

func (s *metricsServer) account(t *testing.T, name, pw string) tls.Certificate {
	certPEM, keyPEM, _ := certs.Generate(name)
	hash, _ := password.Hash(pw)
	if _, err := s.db.CreateAccount(store.Account{Name: name, PasswordHash: hash, CertPEM: certPEM, KeyPEM: keyPEM}, time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	cert, err := certs.Load(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	s.secrets = append(s.secrets, name, pw)
	return cert
}

// join authenticates at the voice server and reads until it answers. It
// returns the connection, the session and the channel named General.
func (s *metricsServer) join(t *testing.T, up bridge.Upstream, name, pw string, want uint16) (net.Conn, uint32, uint32) {
	t.Helper()
	s.secrets = append(s.secrets, up.IP, name, pw)
	conn, err := s.b.dial(context.Background(), up)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	go conn.Write(append(mumble.MessageFrame(mumble.TypeVersion, &pb.Version{VersionV2: proto.Uint64(1<<48 | 5<<32)}),
		mumble.MessageFrame(mumble.TypeAuthenticate, &pb.Authenticate{Username: &name, Password: &pw, Opus: proto.Bool(true)})...))
	var general uint32
	for {
		var header [6]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			t.Fatal(err)
		}
		body := make([]byte, binary.BigEndian.Uint32(header[2:]))
		if _, err := io.ReadFull(conn, body); err != nil {
			t.Fatal(err)
		}
		switch typ := binary.BigEndian.Uint16(header[:2]); typ {
		case mumble.TypeChannelState:
			var m pb.ChannelState
			if proto.Unmarshal(body, &m) == nil && m.GetName() == "General" {
				general = m.GetChannelId()
			}
		case mumble.TypeServerSync, mumble.TypeReject:
			if typ != want {
				t.Fatalf("%s: response %d, want %d", name, typ, want)
			}
			var m pb.ServerSync
			proto.Unmarshal(body, &m)
			conn.SetDeadline(time.Time{})
			go io.Copy(io.Discard, conn) // or the server's writes block
			return conn, m.GetSession(), general
		}
	}
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no " + what)
		}
	}
}

func (s *metricsServer) move(t *testing.T, conn net.Conn, session, channel uint32) {
	t.Helper()
	conn.Write(mumble.MessageFrame(mumble.TypeUserState, &pb.UserState{Session: &session, ChannelId: &channel}))
	waitFor(t, "move", func() bool {
		c, ok := s.b.srv.UserChannel(session)
		return ok && c == channel
	})
}

// online connects a new web account.
func (s *metricsServer) online(t *testing.T, name, ip string) (net.Conn, uint32, uint32) {
	cert := s.account(t, name, mark+"-password")
	return s.join(t, bridge.Upstream{IP: ip, AccountName: name, Cert: &cert}, name, "", mumble.TypeServerSync)
}

func (s *metricsServer) webLogin(t *testing.T, ip, name, pw string, want int) {
	t.Helper()
	s.secrets = append(s.secrets, ip, name, pw)
	body, _ := json.Marshal(map[string]string{"name": name, "password": pw})
	r := httptest.NewRequest("POST", "/api/login", bytes.NewReader(body))
	r.RemoteAddr = ip + ":1234"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.accounts.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("web login: %d %s", w.Code, w.Body)
	}
	if want == http.StatusOK {
		cookies := w.Result().Cookies()
		if len(cookies) == 0 || cookies[0].Value == "" {
			t.Fatal("no session token")
		}
		s.secrets = append(s.secrets, cookies[0].Value)
	}
}

func (s *metricsServer) say(t *testing.T) {
	text := mark + " message"
	s.secrets = append(s.secrets, text)
	if _, err := s.db.AddMessage(store.NewMessage{ChannelID: s.channel, Author: mark + "-alice", Text: text, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// scrape is what /metrics answers: the output and its series' values.
func (s *metricsServer) scrape(b *builtin, uploads *atomic.Int64) (string, map[string]int64) {
	w := httptest.NewRecorder()
	metrics.Handler(serverMetrics(s.cfg, s.db, s.accounts, s.hub, b, uploads)).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	series := map[string]int64{}
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if name, value, ok := strings.Cut(line, " "); ok && name != "#" {
			series[name], _ = strconv.ParseInt(value, 10, 64)
		}
	}
	return w.Body.String(), series
}

// One server with a little of everything, then more of everything.
func TestMetricsKnownState(t *testing.T) {
	s := newMetricsServer(t)
	voice, voiceSession, general := s.online(t, mark+"-bob", "203.0.113.78")
	s.move(t, voice, voiceSession, general)
	// The stream hub hears of moves later, in order, and ends a stream on
	// news of another channel. A second user's stream that ends on their
	// way back to the lobby shows that bob's moves have all arrived.
	lobby, session, _ := s.online(t, mark+"-alice", "203.0.113.77")
	s.move(t, lobby, session, general)
	start := func(session uint32) {
		if err := s.b.streams.Start(session, stream.Config{Codec: "vp8", Width: 640, Height: 480}); err != nil {
			t.Fatal(err)
		}
	}
	start(session)
	s.move(t, lobby, session, 0)
	waitFor(t, "the stream's end", func() bool { return len(s.b.streams.Streams()) == 0 })
	start(voiceSession)
	for range 3 {
		s.say(t)
	}
	s.webLogin(t, "203.0.113.80", mark+"-alice", mark+"-password", http.StatusOK)
	s.webLogin(t, "203.0.113.81", mark+"-nobody", mark+"-wrong", http.StatusUnauthorized)
	s.webLogin(t, "203.0.113.81", mark+"-nobody", mark+"-again", http.StatusUnauthorized)
	s.join(t, bridge.Upstream{IP: "203.0.113.82"}, mark+"-alice", mark+"-guess", mumble.TypeReject)
	name := mark + "-upload.png"
	s.secrets = append(s.secrets, name)
	if _, err := s.db.AddUpload(store.Upload{Key: mark + "key", Name: name, Type: "image/png", Size: 4321, Author: mark + "-alice"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if _, err := backup.FromFile(s.cfg.DBPath, s.cfg.BackupDir, 3, at); err != nil {
		t.Fatal(err)
	}
	uploads, _ := uploadTotal(s.db, true)
	// Each limit its own number: a swapped one shows.
	s.accounts.RateLimited.Store(5)
	s.hub.ChatLimited.Store(6)
	s.hub.APILimited.Store(7)
	s.b.srv.LoginsLimited.Store(8)

	var out string
	var got map[string]int64
	waitFor(t, "database size like its files'", func() bool {
		out, got = s.scrape(s.b, uploads)
		files, _ := filepath.Glob(s.cfg.DBPath + "*")
		var size int64
		for _, f := range files {
			if info, err := os.Stat(f); err == nil {
				size += info.Size()
			}
		}
		return len(files) == 3 && got["kallisti_database_bytes"] == size
	})
	delete(got, "kallisti_database_bytes")
	want := map[string]int64{
		"kallisti_messages_total":                           3,
		"kallisti_upload_storage_bytes":                     4321,
		"kallisti_last_backup_timestamp_seconds":            at.Unix(),
		`kallisti_failed_logins_total{source="web"}`:        2,
		`kallisti_failed_logins_total{source="mumble"}`:     1,
		`kallisti_rate_limited_total{limit="accounts"}`:     5,
		`kallisti_rate_limited_total{limit="chat"}`:         6,
		`kallisti_rate_limited_total{limit="api"}`:          7,
		`kallisti_rate_limited_total{limit="mumble_login"}`: 8,
		"kallisti_people_online":                            2,
		"kallisti_people_in_voice":                          1,
		"kallisti_streams":                                  1,
	}
	if !maps.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}

	t.Run("privacy", func(t *testing.T) {
		for _, secret := range s.secrets {
			if secret != "" && strings.Contains(out, secret) {
				t.Errorf("%q is in the output", secret)
			}
		}
		line := regexp.MustCompile(`^(# (HELP|TYPE) kallisti_[a-z_]+ .+|kallisti_[a-z_]+(\{[a-z]+="[a-z_]+"\})? [0-9]+)$`)
		heads := map[string]int{}
		for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			if !line.MatchString(l) {
				t.Errorf("unexpected line %q", l)
			} else if f := strings.Fields(l); f[0] == "#" {
				heads[f[1]+" "+f[2]]++
			} else {
				name, _, _ := strings.Cut(f[0], "{")
				if heads["HELP "+name] != 1 || heads["TYPE "+name] != 1 {
					t.Errorf("%s: not one HELP and one TYPE before it", name)
				}
			}
		}
		for head, n := range heads {
			if n != 1 {
				t.Errorf("%d times %s", n, head)
			}
		}
	})

	t.Run("Murmur", func(t *testing.T) {
		_, got := s.scrape(nil, uploads)
		delete(want, "kallisti_people_online")
		delete(want, "kallisti_people_in_voice")
		delete(want, "kallisti_streams")
		delete(want, `kallisti_failed_logins_total{source="mumble"}`)
		delete(want, `kallisti_rate_limited_total{limit="mumble_login"}`)
		want["kallisti_database_bytes"] = got["kallisti_database_bytes"]
		if !maps.Equal(got, want) {
			t.Errorf("got %v\nwant %v", got, want)
		}
	})

	t.Run("unknown upload total", func(t *testing.T) {
		off, measure := uploadTotal(s.db, false)
		measure()
		if n := off.Load(); n != -1 {
			t.Errorf("measured with metrics off: %d", n)
		}
		if out, _ := s.scrape(s.b, off); strings.Contains(out, "kallisti_upload_storage_bytes") {
			t.Error("an unknown total is in the output")
		}
	})

	t.Run("same series with many users", func(t *testing.T) {
		_, before := s.scrape(s.b, uploads)
		channels := []string{mark + "-text"}
		for i := range 20 {
			n := strconv.Itoa(i)
			s.online(t, mark+"-user"+n, "198.51.100."+n)
			s.say(t)
			channels = append(channels, mark+"-channel"+n)
		}
		if err := s.db.EnsureChannels(channels); err != nil {
			t.Fatal(err)
		}
		if cs, err := s.db.Channels(); err != nil || len(cs) != 21 {
			t.Fatalf("%d channels, %v", len(cs), err)
		}
		for i := range 5 {
			n := strconv.Itoa(i)
			s.webLogin(t, "192.0.2."+n, mark+"-unknown"+n, mark+"-wrong", http.StatusUnauthorized)
			s.join(t, bridge.Upstream{IP: "192.0.2.1" + n}, mark+"-user"+n, mark+"-guess", mumble.TypeReject)
		}
		out, after := s.scrape(s.b, uploads)
		if after["kallisti_people_online"] != 22 || !slices.Equal(slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after))) {
			t.Errorf("series changed:\n%v\n%v", before, after)
		}
		if strings.Contains(out, mark) {
			t.Error("a user's name is in the output")
		}
	})
}

func TestUploadTotal(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	add := func(key string, size int64) {
		if _, err := db.AddUpload(store.Upload{Key: key, Size: size}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	add("a", 100)
	total, measure := uploadTotal(db, true)
	check := func(when string, want int64) {
		t.Helper()
		if n := total.Load(); n != want {
			t.Errorf("%s: %d, want %d", when, n, want)
		}
	}
	check("at the start", 100)
	add("b", 23)
	measure()
	check("a minute later", 123)
	db.Close()
	measure()
	check("the database cannot be read", -1)
}
