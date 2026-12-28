// Package backup makes consistent copies of the SQLite database, before
// the server starts (and changes the database: migrations are one-way) and
// daily while it runs, and keeps the newest few.
package backup

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	layout  = "kallisti-20060102-150405.db" // of a copy: when it was started, in UTC
	pattern = "kallisti-*.db"
)

// Run writes a copy named after the time into dir (VACUUM INTO: a
// consistent snapshot) and removes all but the newest keep copies. The copy
// gets that name only when it is finished: a killed process leaves a
// temporary file that does not count as a copy, and the next Run removes it.
func Run(db *sql.DB, dir string, keep int, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// All of them, whatever their age: a server that is killed at each start
	// must not fill the disk. If another server is still writing one, its
	// copy fails; no finished copy is lost.
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if ok, _ := filepath.Match(pattern+".tmp[0-9]*", f.Name()); ok { // and its -journal
			if err := os.Remove(filepath.Join(dir, f.Name())); err != nil {
				slog.Warn("remove unfinished backup", "file", f.Name(), "err", err)
			}
		}
	}
	path := filepath.Join(dir, now.UTC().Format(layout))
	if err := write(db, path); err != nil {
		return "", fmt.Errorf("backup to %s: %w", path, err)
	}
	old, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		return path, err
	}
	// Unfinished files of older versions, and files with other names, take no
	// place and stay.
	old = slices.DeleteFunc(old, func(f string) bool { _, ok := finished(f); return !ok })
	slices.Sort(old) // the names sort by time
	for _, f := range old[:max(0, len(old)-keep)] {
		if err := os.Remove(f); err != nil {
			slog.Warn("remove old backup", "file", f, "err", err)
		}
	}
	return path, nil
}

// finished tells whether path is a finished copy, and when that was started,
// by its name (copying a folder elsewhere changes the file times). A file
// without such a name is not a copy. Older versions gave a copy its name
// before it was finished: one that was cut off is empty or has its journal
// next to it.
func finished(path string) (at time.Time, ok bool) {
	at, err := time.Parse(layout, filepath.Base(path))
	if err != nil {
		return time.Time{}, false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return time.Time{}, false
	}
	// Any other error: the journal may be there.
	if _, err := os.Stat(path + "-journal"); !os.IsNotExist(err) {
		return time.Time{}, false
	}
	return at, true
}

// write copies the database to a temporary file next to path, which gets
// that name when it is complete and on the disk.
func write(db *sql.DB, path string) error {
	// The copy holds password and token hashes: only this user reads it,
	// from its first byte and whatever the umask or an older folder's mode
	// (CreateTemp: 0600). VACUUM INTO writes into an empty file and keeps
	// its mode. mode=rw: if another server removed the file (see Run), this
	// is an error, and not a new file that others can read. The random name
	// keeps the rename below from moving that server's unfinished copy.
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	uri := "file:" + strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(f.Name()) + "?mode=rw"
	if _, err := db.Exec(`VACUUM INTO ?`, uri); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// A rename alone would replace a copy that another server made in the
	// same second. A link does not; where the file system has none (exFAT),
	// take the name first and replace only that empty file.
	if err := os.Link(f.Name(), path); err == nil || os.IsExist(err) || os.IsNotExist(err) {
		return err // not exist: another server removed the file
	}
	own, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- the operator's backup folder and a name made of the time
	if err != nil {
		return err
	}
	own.Close()
	if err := os.Rename(f.Name(), path); err != nil {
		os.Remove(path) // no empty file as the newest copy
		return err
	}
	return nil
}

// BeforeStart copies the database as it is, before the server opens it
// (an update may migrate it). No database yet (a new server): nothing.
func BeforeStart(dbPath, dir string, keep int, now time.Time) (string, error) {
	if _, err := os.Stat(dbPath); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return FromFile(dbPath, dir, keep, now)
}

// FromFile is Run on a connection of its own. The server has one
// connection for everything (see store.Open), and a copy on it would hold
// up every message and login until it is done. A second connection only
// reads (the database is in WAL mode), so the server goes on meanwhile.
func FromFile(dbPath, dir string, keep int, now time.Time) (string, error) {
	// Read-only: a database file that is gone must be an error, not a new
	// empty file with a copy of it as a good backup.
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	return Run(db, dir, keep, now)
}

// Daily runs a backup every day (the first a day after the start, which
// had its own: see BeforeStart), until the process ends.
func Daily(dbPath, dir string, keep int) {
	for {
		time.Sleep(24 * time.Hour)
		if path, err := FromFile(dbPath, dir, keep, time.Now()); err != nil {
			slog.Error("database backup", "err", err)
		} else {
			slog.Info("database backup", "file", path)
		}
	}
}
