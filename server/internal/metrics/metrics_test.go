package metrics

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFormat(t *testing.T) {
	var n atomic.Int64
	n.Store(1<<53 + 1) // every digit stays
	var reading atomic.Bool
	h := Handler([]Metric{
		{"kallisti_a_total", "Counted.", Value(n.Load)},
		{"kallisti_unknown", "Not known.", func(func(string, int64)) {
			if reading.Swap(true) {
				t.Error("two scrapes read at once")
			}
			time.Sleep(time.Millisecond)
			reading.Store(false)
		}},
		{"kallisti_b", "By kind.", func(emit func(string, int64)) { emit(`kind="x"`, 1); emit(`kind="y"`, 0) }},
		// kind="x" is not known: its sibling is written all the same.
		{"kallisti_c", "Half known.", func(emit func(string, int64)) { emit(`kind="y"`, 2) }},
	})
	const want = "# HELP kallisti_a_total Counted.\n# TYPE kallisti_a_total counter\nkallisti_a_total 9007199254740993\n" +
		"# HELP kallisti_b By kind.\n# TYPE kallisti_b gauge\nkallisti_b{kind=\"x\"} 1\nkallisti_b{kind=\"y\"} 0\n" +
		"# HELP kallisti_c Half known.\n# TYPE kallisti_c gauge\nkallisti_c{kind=\"y\"} 2\n"
	var wg sync.WaitGroup
	for range 20 { // several scrapes at once
		wg.Go(func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
			if got := w.Body.String(); got != want {
				t.Errorf("got %q", got)
			}
			if ct := w.Header().Get("Content-Type"); ct != "text/plain; version=0.0.4; charset=utf-8" {
				t.Errorf("content type %q", ct)
			}
		})
	}
	wg.Wait()
}
