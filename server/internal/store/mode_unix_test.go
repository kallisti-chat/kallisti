//go:build unix

package store

import (
	"bytes"
	"database/sql"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// umask is the whole process's: no test here may run in parallel.
func umask(t *testing.T, mask int) {
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

func openWritten(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.EnsureChannels([]string{"general"}); err != nil {
		t.Fatal(err)
	}
	return s
}

// wantOwnerOnly: the folder has the database, its -wal and its -shm, each
// for its owner only but those in readable (0644), and nothing else.
func wantOwnerOnly(t *testing.T, db string, readable ...string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(db))
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, info.Mode().String()+" "+e.Name())
	}
	for _, suffix := range []string{"", "-shm", "-wal"} {
		mode := "-rw------- "
		if slices.Contains(readable, suffix) {
			mode = "-rw-r--r-- "
		}
		want = append(want, mode+filepath.Base(db)+suffix)
	}
	if !slices.Equal(got, want) {
		t.Errorf("files:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// olderDatabase makes db as an older server left it when it was killed: all
// three files readable by others, and the channel "general" only in the
// -wal. (Close removes -wal and -shm, so they are copied before it.)
func olderDatabase(t *testing.T, db string) {
	t.Helper()
	umask(t, 0o022)
	live := filepath.Join(t.TempDir(), "live.db")
	s := openWritten(t, live)
	defer s.Close()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(live + suffix)
		if err != nil || len(data) == 0 {
			t.Fatalf("%q: %d bytes, %v", suffix, len(data), err)
		}
		if err := os.WriteFile(db+suffix, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// openOlder opens such a database and checks that its data is there.
func openOlder(t *testing.T, path string) {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if chans, err := s.Channels(); err != nil || len(chans) != 1 || chans[0].Name != "general" {
		t.Fatalf("channels %+v %v", chans, err)
	}
}

// The database holds password hashes and private keys: only its owner reads
// it, from its first byte (no chmod later) and whatever the umask (the
// container image sets none).
func TestNewDatabaseIsReadableByItsOwnerOnly(t *testing.T) {
	defer func() { chmod = os.Chmod }()
	chmod = func(name string, _ fs.FileMode) error {
		t.Errorf("%s was readable by others at first", name)
		return nil
	}
	for _, mask := range []int{0o022, 0} {
		umask(t, mask)
		for _, name := range []string{"k.db", "a b.db"} {
			db := filepath.Join(t.TempDir(), name)
			openWritten(t, db)
			wantOwnerOnly(t, db)
		}
	}
}

// SQLite reads the path as a URI, so its file can have another name, and
// through a link it makes the missing target. Those are corrected once they
// are there, and no other file appears.
func TestNewDatabaseWithOddPathBecomesOwnerOnly(t *testing.T) {
	umask(t, 0o022)
	for path, file := range map[string]string{"a%20b.db": "a b.db", "a?b.db": "a", "a#b.db": "a"} {
		dir := t.TempDir()
		openWritten(t, filepath.Join(dir, path))
		wantOwnerOnly(t, filepath.Join(dir, file))
	}
	db := filepath.Join(t.TempDir(), "k.db")
	openWritten(t, "//"+db)
	wantOwnerOnly(t, db)

	db, link := filepath.Join(t.TempDir(), "k.db"), filepath.Join(t.TempDir(), "link.db")
	if err := os.Symlink(db, link); err != nil {
		t.Fatal(err)
	}
	openWritten(t, link)
	wantOwnerOnly(t, db)
}

func TestDatabaseInMemoryMakesNoFile(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, path := range []string{":memory:", "k.db?mode=memory&x=1"} {
		openWritten(t, path)
		if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
			t.Errorf("%s: files %v %v", path, entries, err)
		}
	}
}

func TestOlderDatabaseBecomesOwnerOnly(t *testing.T) {
	db := filepath.Join(t.TempDir(), "k.db")
	olderDatabase(t, db)
	openOlder(t, db)
	wantOwnerOnly(t, db)
}

// Through a link, SQLite keeps -wal and -shm beside the target.
func TestLinkedDatabaseBecomesOwnerOnly(t *testing.T) {
	db, link := filepath.Join(t.TempDir(), "k.db"), filepath.Join(t.TempDir(), "link.db")
	olderDatabase(t, db)
	if err := os.Symlink(db, link); err != nil {
		t.Fatal(err)
	}
	openOlder(t, link)
	wantOwnerOnly(t, db)
}

// Whatever is in it: also when the schema then fails, and when a table has
// the name of SQLite's own list of files.
func TestOddDatabaseBecomesOwnerOnly(t *testing.T) {
	umask(t, 0o022)
	for table, opens := range map[string]bool{"sessions": false, "pragma_database_list": true} {
		db := filepath.Join(t.TempDir(), "k.db")
		raw, err := sql.Open("sqlite", db)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(`CREATE TABLE ` + table + ` (other TEXT)`); err != nil {
			t.Fatal(err)
		}
		raw.Close()
		s, err := Open(db)
		if err == nil {
			defer s.Close()
		}
		if (err == nil) != opens {
			t.Errorf("%s: %v", table, err)
		}
		info, err := os.Stat(db)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s: mode %o", table, mode)
		}
	}
}

// A file of another user, or a volume that accepts a chmod and changes
// nothing: the server started before, so it still does, with one warning.
// When it is the database, -wal and -shm stay as they are too: closed to the
// database's owner, they would keep that user from opening it.
func TestOpenGoesOnWhenChmodFails(t *testing.T) {
	logger, writer, flags := slog.Default(), log.Writer(), log.Flags()
	defer func() {
		chmod = os.Chmod
		slog.SetDefault(logger)
		log.SetOutput(writer) // SetDefault changed these two as well
		log.SetFlags(flags)
	}()
	for _, answer := range []error{syscall.EPERM, nil} {
		for unchanged, readable := range map[string][]string{
			"k.db":     {"", "-shm", "-wal"},
			"k.db-wal": {"-wal"},
			"k.db-shm": {"-shm"},
		} {
			db := filepath.Join(t.TempDir(), "k.db")
			olderDatabase(t, db)
			var out bytes.Buffer
			slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
			chmod = func(name string, mode fs.FileMode) error {
				if filepath.Base(name) == unchanged {
					return answer
				}
				return os.Chmod(name, mode)
			}
			openOlder(t, db)
			if n := strings.Count(out.String(), "level=WARN"); n != 1 {
				t.Errorf("%s, %v: %d warnings:\n%s", unchanged, answer, n, out.String())
			}
			wantOwnerOnly(t, db, readable...)
		}
	}
}
