package backup

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLast(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "backups")
	for _, d := range []string{"", out} {
		if at, ok := Last(d); ok {
			t.Fatalf("%q: %v", d, at)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE t (v)`); err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 10, 1, 3, 4, 5, 6e8, time.FixedZone("", 2*60*60))
	var paths []string
	for i := range 2 {
		path, err := Run(db, out, 5, day.AddDate(0, 0, i))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	want := time.Date(2026, 10, 2, 1, 4, 5, 0, time.UTC)
	check := func(after string) {
		t.Helper()
		if at, ok := Last(out); !ok || at != want {
			t.Errorf("after %s: %v %v, want %v", after, at, ok, want)
		}
	}
	check("two copies")
	for _, f := range []struct{ name, data string }{
		{"kallisti-20261003-000000.db", ""},
		{"kallisti-20261004-000000.db-journal", "j"},
		{"kallisti-20261004-000000.db", "cut off"},
		{"kallisti-x.db", "stray"},
		{"notes.txt", "unrelated"},
	} {
		if err := os.WriteFile(filepath.Join(out, f.name), []byte(f.data), 0o600); err != nil {
			t.Fatal(err)
		}
		check(f.name)
	}
	if err := os.Mkdir(filepath.Join(out, "kallisti-20261005-000000.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	check("a folder")
	// A journal that cannot be looked up (a link to itself) may be there.
	cut := filepath.Join(out, "kallisti-20261006-000000.db")
	if os.Symlink(cut+"-journal", cut+"-journal") == nil {
		if err := os.WriteFile(cut, []byte("cut off"), 0o600); err != nil {
			t.Fatal(err)
		}
		check("an unreadable journal")
	}
	// The older copy gets the newer file time.
	for i, at := range []time.Time{day.AddDate(1, 0, 0), day.AddDate(-1, 0, 0)} {
		if err := os.Chtimes(paths[i], at, at); err != nil {
			t.Fatal(err)
		}
	}
	check("other file times")
}
