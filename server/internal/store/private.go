package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"runtime"
	"strings"
)

// createPrivate makes the file of a new database, readable by its owner
// only: it holds password hashes and private keys, and SQLite would make
// it with 0644 under the usual umask. The -wal and -shm files get the
// database's mode. Any error is left to SQLite, which meets it too and
// reports it.
func createPrivate(path string) {
	// Open puts the path into a URI, where these name another file or none.
	// makePrivate corrects such a database, just after SQLite made it.
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "%?#") {
		return
	}
	// O_EXCL: never opens an existing database, as closing it would drop
	// the locks SQLite holds on it in this process.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- the operator's DB_PATH
	if err == nil {
		f.Close()
	}
}

var chmod = os.Chmod // tests make it fail

// makePrivate takes the access of others from an existing database and the
// files beside it (made by an older version, or see createPrivate). Where
// that fails (a file of another owner, a volume without modes) the server
// still works: only a warning. The error is that of a database that does
// not open.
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
