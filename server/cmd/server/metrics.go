package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"kallisti.chat/server/internal/auth"
	"kallisti.chat/server/internal/backup"
	"kallisti.chat/server/internal/config"
	"kallisti.chat/server/internal/metrics"
	"kallisti.chat/server/internal/sidecar"
	"kallisti.chat/server/internal/store"
)

// listenMetrics binds METRICS_LISTEN (empty: no listener).
func listenMetrics(addr string) (net.Listener, error) {
	if addr == "" {
		return nil, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("cannot listen on METRICS_LISTEN %s: %w", addr, err)
	}
	return ln, nil
}

// serveMetrics serves /metrics alone on ln until the returned stop is called.
func serveMetrics(ln net.Listener, h http.Handler) (stop func()) {
	if ln == nil {
		return func() {}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", h)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 3 * time.Minute}
	slog.Info("metrics listening", "listen", ln.Addr().String())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("metrics are off", "err", err)
		}
	}()
	return func() {
		// Waits up to 2 s for scrapes in progress: they read what closes
		// after this (a later one finds the database closed, which is only
		// logged). Not longer: by default Docker kills the process 10 s after
		// asking it to stop, and the web server may use 5 of them.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			srv.Close()
		}
		<-done
	}
}

// uploadTotal holds the size of the uploads, -1 when not known, and
// sums once before it returns. measure sums again: the sum reads the whole
// table, so not at each scrape. Not on: the database is never read.
func uploadTotal(db *store.Store, on bool) (total *atomic.Int64, measure func()) {
	total = new(atomic.Int64)
	total.Store(-1)
	measure = func() {
		if !on {
			return
		}
		n, err := db.UploadBytes()
		if err != nil {
			slog.Error("metrics: uploads", "err", err)
			n = -1 // an old value would pass for a new one
		}
		total.Store(n)
	}
	measure()
	return total, measure
}

// serverMetrics are the numbers of /metrics. b is nil with Murmur: what
// only the voice server knows is left out then. uploads: -1 when not known.
func serverMetrics(cfg config.Config, db *store.Store, accounts *auth.Service, hub *sidecar.Hub, b *builtin, uploads *atomic.Int64) []metrics.Metric {
	type emit = func(label string, value int64)
	out := []metrics.Metric{
		{Name: "kallisti_messages_total", Help: "Chat messages stored, deleted ones included. Kept in the database: a restart does not reset it.", Read: func(emit emit) {
			n, err := db.MessagesEver()
			if err != nil {
				slog.Error("metrics: messages", "err", err)
				return
			}
			emit("", n)
		}},
		{Name: "kallisti_upload_storage_bytes", Help: "Size of the uploaded files the database lists, without previews, recordings, emoji and stickers. Updated every minute.", Read: func(emit emit) {
			if n := uploads.Load(); n >= 0 {
				emit("", n)
			}
		}},
		{Name: "kallisti_database_bytes", Help: "Size of the database file with its -wal and -shm files, without backups.", Read: func(emit emit) {
			if n, ok := databaseBytes(cfg.DBPath); ok {
				emit("", n)
			}
		}},
		{Name: "kallisti_last_backup_timestamp_seconds", Help: "Unix time at which the newest finished backup in BACKUP_DIR was started.", Read: func(emit emit) {
			if at, ok := backup.Last(cfg.BackupDir); ok {
				emit("", at.Unix())
			}
		}},
		{Name: "kallisti_failed_logins_total", Help: "Logins refused for a wrong name, password or certificate since the start.", Read: func(emit emit) {
			emit(`source="web"`, accounts.FailedLogins.Load())
			if b != nil {
				emit(`source="mumble"`, b.srv.FailedLogins.Load())
			}
		}},
		{Name: "kallisti_rate_limited_total", Help: "Requests refused since the start because too many came in a short time.", Read: func(emit emit) {
			emit(`limit="accounts"`, accounts.RateLimited.Load())
			emit(`limit="chat"`, hub.ChatLimited.Load())
			emit(`limit="api"`, hub.APILimited.Load())
			if b != nil {
				emit(`limit="mumble_login"`, b.srv.LoginsLimited.Load())
			}
		}},
	}
	if b == nil {
		return out
	}
	var voice int // counted with those online, just before it is asked for
	return append(out,
		metrics.Metric{Name: "kallisti_people_online", Help: "People connected: an account once whatever its devices, a guest without an account once per connection.", Read: metrics.Value(func() int64 {
			var online int
			online, voice = b.srv.Counts()
			return int64(online)
		})},
		metrics.Metric{Name: "kallisti_people_in_voice", Help: "People in a voice channel, muted ones included. The lobby and text channels do not count.", Read: metrics.Value(func() int64 { return int64(voice) })},
		metrics.Metric{Name: "kallisti_streams", Help: "Streams started and not ended: screens and cameras, from browsers and OBS.", Read: metrics.Value(func() int64 {
			return int64(len(b.streams.Streams()))
		})})
}

// databaseBytes is what the database takes on disk.
func databaseBytes(path string) (n int64, ok bool) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		if err == nil {
			n += info.Size()
		} else if suffix == "" || !errors.Is(err, fs.ErrNotExist) {
			return 0, false
		}
	}
	return n, true
}
