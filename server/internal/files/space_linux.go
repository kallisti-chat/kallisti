package files

import "syscall"

// FreeSpace is what the server's user can still write on dir's volume, and
// the volume's size, in bytes.
func FreeSpace(dir string) (free, total int64, err error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return 0, 0, err
	}
	// Blocks are counted in Frsize; Bsize can be larger (FUSE).
	return blockBytes(s.Bavail, uint64(s.Frsize)), blockBytes(s.Blocks, uint64(s.Frsize)), nil
}
