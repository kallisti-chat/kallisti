package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Last is when the newest finished copy in dir was started, by its name
// (copying a folder elsewhere changes the file times). A copy that was cut
// off, or still runs, is empty or has its journal next to it. ok is false
// without one.
func Last(dir string) (at time.Time, ok bool) {
	all, _ := os.ReadDir(dir) // sorted by name
	for _, e := range slices.Backward(all) {
		t, err := time.Parse("kallisti-20060102-150405.db", e.Name())
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name()+"-journal")); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return t, true
	}
	return time.Time{}, false
}
