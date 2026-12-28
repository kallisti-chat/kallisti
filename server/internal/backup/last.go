package backup

import (
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Last is when the newest finished copy in dir was started. ok is false
// without one.
func Last(dir string) (at time.Time, ok bool) {
	all, _ := os.ReadDir(dir) // sorted by name
	for _, e := range slices.Backward(all) {
		if at, ok := finished(filepath.Join(dir, e.Name())); ok {
			return at, true
		}
	}
	return time.Time{}, false
}
