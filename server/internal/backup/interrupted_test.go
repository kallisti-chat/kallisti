package backup

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDB is a database that calls the function in place of VACUUM INTO, with
// the file to write and what SQLite gets as its name.
type fakeDB func(path, uri string) error

func (f fakeDB) Connect(context.Context) (driver.Conn, error) { return f, nil }
func (f fakeDB) Driver() driver.Driver                        { return nil }
func (f fakeDB) Prepare(string) (driver.Stmt, error)          { return nil, errors.ErrUnsupported }
func (f fakeDB) Begin() (driver.Tx, error)                    { return nil, errors.ErrUnsupported }
func (f fakeDB) Close() error                                 { return nil }
func (f fakeDB) ExecContext(_ context.Context, _ string, args []driver.NamedValue) (driver.Result, error) {
	uri := args[0].Value.(string)
	path, err := url.PathUnescape(strings.TrimSuffix(strings.TrimPrefix(uri, "file:"), "?mode=rw"))
	if err != nil {
		return nil, err
	}
	return driver.RowsAffected(0), f(path, uri)
}

// midCopy writes a part of the copy and its journal, as SQLite does, and
// then calls the function: what is in the folder at that moment is what a
// killed server leaves.
func midCopy(then func()) *sql.DB {
	return sql.OpenDB(fakeDB(func(path, _ string) error {
		for _, f := range []string{path, path + "-journal"} {
			if err := os.WriteFile(f, []byte("cut off"), 0o600); err != nil {
				return err
			}
		}
		then()
		return errors.New("cut off")
	}))
}

func names(t *testing.T, dir, pattern string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range files {
		files[i] = filepath.Base(f)
	}
	return files
}

func TestInterruptedCopiesDoNotCountAsBackups(t *testing.T) {
	out := filepath.Join(t.TempDir(), "backups")
	db := liveDB(t)
	day := time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC)
	for i := range 3 {
		if _, err := Run(db, out, 3, day.AddDate(0, 0, i)); err != nil {
			t.Fatal(err)
		}
	}
	good := names(t, out, "*")

	// Killed in the middle of a copy: the finished ones are all there, and
	// nothing else has the name of one.
	left := map[string][]byte{}
	cut := midCopy(func() {
		if got := names(t, out, pattern); !slices.Equal(got, good) {
			t.Errorf("backups during a copy: %v, want %v", got, good)
		}
		for _, name := range names(t, out, "*") {
			if !slices.Contains(good, name) {
				left[name], _ = os.ReadFile(filepath.Join(out, name))
			}
		}
	})
	defer cut.Close()
	if path, err := Run(cut, out, 3, day.AddDate(0, 0, 3)); err == nil {
		t.Fatalf("a copy that was cut off: %q", path)
	}
	if len(left) != 2 {
		t.Fatalf("files of the copy: %v", left)
	}

	// The next start finds the leftovers. They take no place of a finished
	// copy and are gone before the new copy needs the space.
	for name, data := range left {
		if err := os.WriteFile(filepath.Join(out, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	again := midCopy(func() {
		if got := names(t, out, "*"); len(got) != len(good)+2 {
			t.Errorf("leftovers during the next copy: %v", got)
		}
	})
	defer again.Close()
	if _, err := Run(again, out, 3, day.AddDate(0, 0, 4)); err == nil {
		t.Fatal("a copy that was cut off is no error")
	}
	path, err := Run(db, out, 3, day.AddDate(0, 0, 5))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(t, out, "*"), append(good[1:], filepath.Base(path)); !slices.Equal(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	cp, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	var check, v string
	if err := cp.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check: %q %v", check, err)
	}
	if err := cp.QueryRow(`SELECT v FROM t`).Scan(&v); err != nil || v != "hello" {
		t.Fatalf("copy: %q %v", v, err)
	}
}

// Older versions left unfinished copies under final names. They push out no
// finished copy, also as the newest ones, and are not removed.
func TestUnfinishedCopiesOfOlderVersionsDoNotCount(t *testing.T) {
	out := t.TempDir()
	db := liveDB(t)
	day := time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC)
	for i := range 2 {
		if _, err := Run(db, out, 3, day.AddDate(0, 0, i)); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{
		"kallisti-20261003-030000.db":         "cut off",
		"kallisti-20261003-030000.db-journal": "journal",
		"kallisti-20261004-030000.db":         "cut off",
		"kallisti-20261004-030000.db-journal": "",
		"kallisti-20261005-030000.db":         "",
	} {
		if err := os.WriteFile(filepath.Join(out, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := names(t, out, "*")
	for i := range 2 {
		path, err := Run(db, out, 3, day.AddDate(0, 0, 10+i))
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, filepath.Base(path))
	}
	// Four finished copies, three places: only the oldest went.
	if got := names(t, out, "*"); !slices.Equal(got, want[1:]) {
		t.Fatalf("files %v, want %v", got, want[1:])
	}
}

// A copy that fails leaves nothing, and one from the same second does not
// replace a finished one.
func TestFailedCopyLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "backups")
	now := time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC)
	if _, err := FromFile(filepath.Join(dir, "gone.db"), out, 3, now); err == nil {
		t.Fatal("a copy of nothing")
	}
	if got := names(t, out, "*"); len(got) != 0 {
		t.Fatalf("files %v", got)
	}
	db := liveDB(t)
	path, err := Run(db, out, 3, now)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(db, out, 3, now); !errors.Is(err, os.ErrExist) {
		t.Fatalf("a second copy in the same second: %v", err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("the first copy was replaced: %v", err)
	}
	if got := names(t, out, "*"); len(got) != 1 {
		t.Fatalf("files %v", got)
	}
}

// Two servers finish a copy of the same second at the same moment: one gets
// the name, the other an error.
func TestCopiesOfTheSameSecondDoNotReplaceEachOther(t *testing.T) {
	for range 50 {
		out := t.TempDir()
		var both, done sync.WaitGroup
		both.Add(2)
		var errs [2]error
		for i := range errs {
			done.Go(func() {
				db := sql.OpenDB(fakeDB(func(path, _ string) error {
					both.Done()
					both.Wait()
					return os.WriteFile(path, []byte{byte(i)}, 0o600)
				}))
				defer db.Close()
				errs[i] = write(db, filepath.Join(out, "kallisti-20261001-030000.db"))
			})
		}
		done.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("%v, want one error", errs)
		}
		won := slices.Index(errs[:], nil)
		got, err := os.ReadFile(filepath.Join(out, "kallisti-20261001-030000.db"))
		if err != nil || !slices.Equal(got, []byte{byte(won)}) {
			t.Fatalf("copy %v %v, want %d", got, err, won)
		}
		if got := names(t, out, "*"); len(got) != 1 {
			t.Fatalf("files %v", got)
		}
	}
}

// SQLite reads the name as a URI: these must stay a part of it.
func TestBackupInAFolderWithURICharacters(t *testing.T) {
	out := filepath.Join(t.TempDir(), "a%41#b")
	path, err := Run(liveDB(t), out, 3, time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if got := names(t, out, "*"); !slices.Equal(got, []string{filepath.Base(path)}) {
		t.Fatalf("files %v", got)
	}
}

func liveDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE t (v TEXT); INSERT INTO t VALUES ('hello')`); err != nil {
		t.Fatal(err)
	}
	return db
}
