package main

import (
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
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
