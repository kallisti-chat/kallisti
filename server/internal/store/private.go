package store

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// createPrivate makes the file of a new database, readable by its owner
// only: it holds password hashes and private keys, and SQLite would make
// it with 0644 under the usual umask. The -wal and -shm files get the
// database's mode. Any error is left to SQLite, which meets it too and
// reports it.
func createPrivate(dsn string) {
	file := newDatabaseFile(dsn)
	for range 200 { // symlinks, as many as SQLite follows
		if file == "" {
			return
		}
		// O_EXCL: never opens an existing database, as closing it would drop
		// the locks SQLite holds on it in this process.
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- the operator's DB_PATH
		if err == nil {
			f.Close()
			return
		}
		// O_EXCL does not follow a symlink, whose target may be missing.
		target, err := os.Readlink(file)
		if err != nil {
			return
		}
		if !filepath.IsAbs(target) {
			dir, _ := filepath.Split(file)
			target = dir + target // not Join: "x/.." may lead elsewhere
		}
		file = target
	}
}

// newDatabaseFile is the file that SQLite makes for a "file:" URI if it is
// not there yet, read as SQLite does (see sqlite.org/uri.html). Empty: it
// makes none.
func newDatabaseFile(dsn string) string {
	// The driver refuses a query it cannot parse.
	_, all, _ := strings.Cut(dsn, "?")
	if _, err := url.ParseQuery(all); err != nil {
		return ""
	}
	file := strings.TrimPrefix(dsn, "file:")
	if rest, ok := strings.CutPrefix(file, "//"); ok {
		host, path, ok := strings.Cut(rest, "/")
		if !ok || host != "" && host != "localhost" {
			return "" // refused
		}
		file = "/" + path
	}
	file, _, _ = strings.Cut(file, "#")
	file, query, _ := strings.Cut(file, "?")
	for param := range strings.SplitSeq(query, "&") {
		name, value, _ := strings.Cut(param, "=")
		name, value = uriDecode(name), uriDecode(value)
		// In memory, only a file that is there, or with another file's mode.
		if name == "mode" && value != "rwc" || name == "vfs" && value != "unix" || name == "modeof" {
			return ""
		}
	}
	if file = uriDecode(file); file == ":memory:" {
		return ""
	}
	return strings.TrimRight(file, "/") // as SQLite does
}

var uriEscape = regexp.MustCompile(`%[0-9a-fA-F]{2}`)

// uriDecode decodes %xx, and leaves a % without two hex digits. %00 ends s.
func uriDecode(s string) string {
	s = uriEscape.ReplaceAllStringFunc(s, func(e string) string {
		b, _ := hex.DecodeString(e[1:])
		return string(b)
	})
	s, _, _ = strings.Cut(s, "\x00")
	return s
}

var chmod = os.Chmod // tests make it fail

// makePrivate takes the access of others from an existing database and the
// files beside it (made by an older version). Where that fails (a file of
// another owner, a volume without modes) the server still works: only a
// warning. The error is that of a database that does not open.
func makePrivate(db *sql.DB) error {
	// SQLite's own name of the file: symlinks are resolved, and the -wal
	// and -shm files are beside it. Empty for a database in memory. The
	// first row is the main database.
	var seq int
	var name, file string
	if err := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &file); err != nil || file == "" {
		return err
	}
	// The database first: if it stays open to others, so must the files
	// beside it, or its owner could not open it any more.
	err := removeOthersAccess(file)
	if err == nil {
		err = errors.Join(removeOthersAccess(file+"-wal"), removeOthersAccess(file+"-shm"))
	}
	if err != nil {
		slog.Warn("other users of this machine may be able to read the database", "err", err)
	}
	return nil
}

func removeOthersAccess(file string) error {
	info, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	mode := info.Mode().Perm()
	if mode&0o077 == 0 {
		return nil
	}
	if err := chmod(file, mode&^0o077); err != nil {
		return err
	}
	// Some volumes accept it and change nothing. (Windows has no such modes:
	// it always reports others' access.)
	if info, err = os.Stat(file); err == nil && info.Mode().Perm()&0o077 != 0 && runtime.GOOS != "windows" {
		err = fmt.Errorf("chmod %s: no effect, the mode is still %o", file, info.Mode().Perm())
	}
	return err
}
