//go:build linux || darwin || freebsd

package logfile

import (
	"os"
	"syscall"
)

// errLocked is tryLock's answer for a file another process, or another open of it here, has locked.
var errLocked error = syscall.EWOULDBLOCK

// tryLock marks f as being written, for every replica sharing the volume, until f is
// closed or the process ends.
func tryLock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a descriptor fits an int
}

// volume is how much of dir's volume this process may still fill, and the volume's size.
func volume(dir string) (free, size uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	block := uint64(st.Bsize)                                        //nolint:gosec // never negative
	return uint64(st.Bavail) * block, uint64(st.Blocks) * block, nil //nolint:unconvert // signed on FreeBSD
}
