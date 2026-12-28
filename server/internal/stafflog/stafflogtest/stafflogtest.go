// Package stafflogtest lets tests see the lines of package stafflog.
package stafflogtest

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"os"
	"strings"
	"sync"
	"testing"

	"kallisti.chat/server/internal/stafflog"
)

var (
	install sync.Once
	mu      sync.Mutex
	watched = map[*Lines]bool{}
)

// Lines are the lines of one user's changes since Watch.
type Lines struct {
	t    testing.TB
	by   string
	all  []map[string]string
	text strings.Builder
}

// Watch collects the lines of changes by the user with this name until the
// test ends. Tests that run at the same time need different names. The first
// call replaces slog's default handler for the whole process.
func Watch(t testing.TB, by string) *Lines {
	// Not a wrapper of the old default handler: it writes through package
	// log, which SetDefault points back at the new one (a deadlock).
	install.Do(func() { slog.SetDefault(slog.New(capture{slog.NewTextHandler(os.Stderr, nil)})) })
	l := &Lines{t: t, by: by}
	mu.Lock()
	watched[l] = true
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		delete(watched, l)
		mu.Unlock()
	})
	return l
}

// Text is the lines so far as the log shows them: to look for what must not
// be in it.
func (l *Lines) Text() string {
	mu.Lock()
	defer mu.Unlock()
	return l.text.String()
}

// Want checks that there is exactly one line since the last Want or None,
// with exactly these attributes besides by: "action", "ban", "by_id", "7", ...
func (l *Lines) Want(attrs ...string) {
	l.t.Helper()
	want := map[string]string{"by": l.by}
	for i := 0; i+1 < len(attrs); i += 2 {
		want[attrs[i]] = attrs[i+1]
	}
	got := l.take()
	if len(got) != 1 || !maps.Equal(got[0], want) {
		l.t.Fatalf("%d lines %v, want one: %v", len(got), got, want)
	}
}

// None checks that there is no line since the last Want or None.
func (l *Lines) None() {
	l.t.Helper()
	if got := l.take(); len(got) > 0 {
		l.t.Fatalf("lines %v, want none", got)
	}
}

func (l *Lines) take() []map[string]string {
	mu.Lock()
	defer mu.Unlock()
	got := l.all
	l.all = nil
	return got
}

type capture struct{ slog.Handler }

func (c capture) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == stafflog.Message {
		attrs := map[string]string{}
		r.Attrs(func(a slog.Attr) bool {
			attrs[a.Key] = a.Value.String()
			return true
		})
		var text bytes.Buffer
		slog.NewTextHandler(&text, nil).Handle(ctx, r)
		mu.Lock()
		for l := range watched {
			if l.by == attrs["by"] {
				l.all = append(l.all, attrs)
				l.text.Write(text.Bytes())
			}
		}
		mu.Unlock()
	}
	return c.Handler.Handle(ctx, r)
}
