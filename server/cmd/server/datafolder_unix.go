//go:build unix

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// explainUnwritable adds the reason to an error about the database if this
// user may not write its folder or files: SQLite only says "unable to open
// database file". It asks after the failure and changes nothing, so it
// never stops a start that would work.
func explainUnwritable(dbPath string, err error) error {
	const write, search = 2, 1
	folder := filepath.Dir(dbPath)
	for _, path := range []string{folder, dbPath, dbPath + "-wal", dbPath + "-shm"} {
		info, statErr := os.Stat(path)
		if statErr != nil || info.IsDir() != (path == folder) {
			continue
		}
		access := uint32(write)
		if info.IsDir() {
			access = write | search
		}
		// Not for a read-only mount: another owner does not help there.
		if !errors.Is(syscall.Access(path, access), fs.ErrPermission) {
			continue
		}
		if owner, ok := info.Sys().(*syscall.Stat_t); ok {
			return fmt.Errorf(`%w: %s belongs to %d:%d (mode %o), and Kallisti runs as %d:%d, which may not write to it (with Docker, see "Data" in docs/install-docker.md)`,
				err, path, owner.Uid, owner.Gid, info.Mode().Perm(), os.Getuid(), os.Getgid())
		}
	}
	return err
}
