package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFinished(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const good = "kallisti-20261001-030000.db"
	write(good, "copy")
	write("kallisti-20261002-030000.db", "") // cut off by an older version
	write("kallisti-20261003-030000.db", "cut off")
	write("kallisti-20261003-030000.db-journal", "journal")
	write("kallisti-20261004-030000.db", "cut off")
	write("kallisti-20261004-030000.db-journal", "")
	write("kallisti-20261005-030000.db.tmp123", "cut off")
	write("kallisti-20261005-030000.db.tmp123-journal", "journal")
	write("kallisti-old.db", "someone's own copy")
	write("kallisti-20261301-030000.db", "no such month")
	write("notes.txt", "unrelated")
	if err := os.Mkdir(filepath.Join(dir, "kallisti-20261006-030000.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Not on every Windows. The second one is a journal that cannot be
	// looked up, and so may be there.
	if os.Symlink(good, filepath.Join(dir, "kallisti-20261007-030000.db")) == nil {
		write("kallisti-20261008-030000.db", "cut off")
		loop := "kallisti-20261008-030000.db-journal"
		if err := os.Symlink(loop, filepath.Join(dir, loop)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range append(names(t, dir, "*"), "kallisti-20261009-030000.db") { // the last: no such file
		at, ok := finished(filepath.Join(dir, name))
		if ok != (name == good) {
			t.Errorf("%s: finished %v", name, ok)
		}
		if want := time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC); ok && at != want {
			t.Errorf("%s: %v, want %v", name, at, want)
		}
	}
}

// A file with another name sorts after all copies. It must not take the
// place of one, or Run removes the copy that it just made.
func TestFilesWithOtherNamesTakeNoPlace(t *testing.T) {
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "kallisti-old.db"), []byte("someone's own copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	db := liveDB(t)
	day := time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC)
	for i := range 2 {
		path, err := Run(db, out, 1, day.AddDate(0, 0, i))
		if err != nil {
			t.Fatal(err)
		}
		if got := names(t, out, "*"); len(got) != 2 || got[0] != filepath.Base(path) || got[1] != "kallisti-old.db" {
			t.Fatalf("files %v, want %s and kallisti-old.db", got, filepath.Base(path))
		}
	}
}
