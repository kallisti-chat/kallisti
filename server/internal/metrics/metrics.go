// Package metrics writes the server's totals in the Prometheus text format
// (version 0.0.4). By hand: a few whole numbers need no library.
package metrics

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

// Metric is one number, or one per value of a fixed label. Name, Help and
// labels are constants in the code (nothing is escaped) and never hold
// anything of a user's.
type Metric struct {
	Name string // ending in _total: a counter, else a gauge
	Help string
	// Read calls emit with the value now. A number that is not known is not
	// emitted: 0 would be a claim. label: `kind="password"`, or empty.
	Read func(emit func(label string, value int64))
}

// Value reads a metric that is always known and has no label (Load of an
// atomic.Int64, for example).
func Value(get func() int64) func(emit func(string, int64)) {
	return func(emit func(string, int64)) { emit("", get()) }
}

// Handler answers with all metrics, in this order.
func Handler(all []Metric) http.Handler {
	var mu sync.Mutex // one scrape reads at a time, however many ask
	collect := func() []byte {
		mu.Lock()
		defer mu.Unlock()
		var out bytes.Buffer
		for _, m := range all {
			kind := "gauge"
			if strings.HasSuffix(m.Name, "_total") {
				kind = "counter"
			}
			head := fmt.Sprintf("# HELP %s %s\n# TYPE %s %s\n", m.Name, m.Help, m.Name, kind)
			m.Read(func(label string, value int64) {
				if label != "" {
					label = "{" + label + "}"
				}
				fmt.Fprintf(&out, "%s%s%s %d\n", head, m.Name, label, value)
				head = "" // once, and only with a value
			})
		}
		return out.Bytes()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Prometheus refuses an answer without this type.
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Write(collect())
	})
}
