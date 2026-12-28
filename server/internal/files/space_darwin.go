package files

import "syscall"

// FreeSpace is what the server's user can still write on dir's volume, and
// the volume's size, in bytes.
func FreeSpace(dir string) (free, total int64, err error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return 0, 0, err
	}
	return blockBytes(s.Bavail, uint64(s.Bsize)), blockBytes(s.Blocks, uint64(s.Bsize)), nil
}
