//go:build unix

package backup

import (
	"database/sql"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A copy is for its owner only, whatever the umask (the container image
// sets none) and also in a folder that others can read.
func TestBackupIsReadableByItsOwnerOnly(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.Exec(`CREATE TABLE t (v TEXT); INSERT INTO t VALUES ('hello')`)
	out := filepath.Join(dir, "backups")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	path, err := Run(db, out, 3, time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode %o", mode)
	}
	copy, _ := sql.Open("sqlite", path)
	defer copy.Close()
	var v string
	if err := copy.QueryRow(`SELECT v FROM t`).Scan(&v); err != nil || v != "hello" {
		t.Fatalf("copy: %q %v", v, err)
	}
	// A second copy in the same second does not replace the first.
	if again, err := Run(db, out, 3, time.Date(2026, 10, 1, 3, 0, 0, 0, time.UTC)); err == nil {
		t.Fatalf("a copy over a copy: %q", again)
	}
	if err := copy.QueryRow(`SELECT v FROM t`).Scan(&v); err != nil || v != "hello" {
		t.Fatalf("the first copy after a second: %q %v", v, err)
	}
}
