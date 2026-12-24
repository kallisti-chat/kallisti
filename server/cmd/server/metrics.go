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
	"time"

	"kallisti.chat/server/internal/config"
	"kallisti.chat/server/internal/metrics"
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

// serverMetrics are the numbers of /metrics.
func serverMetrics(cfg config.Config) []metrics.Metric {
	return []metrics.Metric{
		{Name: "kallisti_database_bytes", Help: "Size of the database file with its -wal and -shm files, without backups.", Read: func(emit func(label string, value int64)) {
			if n, ok := databaseBytes(cfg.DBPath); ok {
				emit("", n)
			}
		}},
	}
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
