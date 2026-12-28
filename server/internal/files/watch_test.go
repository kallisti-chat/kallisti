package files

import (
	"errors"
	"runtime"
	"testing"
	"testing/synctest"
	"time"
)

func TestWatchSpace(t *testing.T) {
	logged := captureLog(t)
	synctest.Test(t, func(t *testing.T) {
		// One reading a check; an error or no size tells nothing.
		readings := []struct {
			free, total int64
			err         error
		}{{500, 1000, nil}, {400, 1000, nil}, {1, 1000, errors.New("gone")}, {1, 0, nil}, {300, 1 << 40, nil}}
		h := &Handler{FreeSpace: func(string) (int64, int64, error) {
			r := readings[0]
			readings = readings[1:]
			return r.free, r.total, r.err
		}}
		type report struct {
			at            time.Duration
			free, reserve int64
		}
		got, start := make(chan report, 10), time.Now()
		go h.WatchSpace(time.Hour, func(free, reserve int64) {
			got <- report{time.Since(start), free, reserve}
			if len(readings) == 0 {
				runtime.Goexit() // the only way out of its loop
			}
		})
		for _, want := range []report{{0, 500, 100}, {time.Hour, 400, 100}, {4 * time.Hour, 300, 1 << 30}} {
			// No report at all ends the bubble as a deadlock.
			if r := <-got; r != want {
				t.Fatalf("got %+v, want %+v", r, want)
			}
		}
	})
	if logged.count("level=") > 0 {
		t.Fatalf("logged: %s", logged.b.String())
	}
}
