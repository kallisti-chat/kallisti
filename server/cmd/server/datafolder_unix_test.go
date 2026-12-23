//go:build unix

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"kallisti.chat/server/internal/store"
)

// A start that fails because the data folder or a file in it is not
// writable names it, its owner and the user of the app. Other failures say
// nothing about owners.
func TestStartNamesTheOwnerOfUnwritableData(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere: run this test as another user")
	}
	wantOwner := func(t *testing.T, got error, path string) {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		owner := info.Sys().(*syscall.Stat_t)
		want := fmt.Sprintf(": %s belongs to %d:%d (mode %o), and Kallisti runs as %d:%d, which",
			path, owner.Uid, owner.Gid, info.Mode().Perm(), os.Getuid(), os.Getgid())
		if !strings.Contains(got.Error(), want) {
			t.Errorf("got  %v\nwant %s", got, want)
		}
	}
	for _, c := range []struct {
		name         string
		folder, file os.FileMode // file 0: no database yet
		db, names    string      // names: what the message is about, if any
	}{
		{"new database", 0o555, 0, "k.db", "."},
		{"existing database, folder", 0o555, 0o644, "k.db", "."},
		{"existing database, file", 0o755, 0o444, "k.db", "k.db"},
		{"no such folder", 0o755, 0, "missing/k.db", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			db := filepath.Join(dir, c.db)
			if c.file != 0 {
				s, err := store.Open(db)
				if err != nil {
					t.Fatal(err)
				}
				s.Close()
				if err := os.Chmod(db, c.file); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(dir, c.folder); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(dir, 0o755) })
			t.Setenv("ALLOWED_ORIGINS", "http://localhost")
			t.Setenv("DB_PATH", db)
			t.Setenv("BACKUP_DIR", filepath.Join(dir, "backups"))
			err := run()
			if err == nil {
				t.Fatal("started")
			}
			if c.names != "" {
				wantOwner(t, err, filepath.Join(dir, c.names))
			} else if !strings.HasSuffix(err.Error(), "unable to open database file (14)") {
				t.Errorf("got %v", err)
			}
		})
	}
	// Which id is whose shows only where they differ: root's folder.
	wantOwner(t, explainUnwritable("/etc/k.db", errors.New("no")), "/etc")
}
