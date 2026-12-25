//go:build !linux && !darwin && !freebsd

package logfile

import (
	"errors"
	"os"
)

var errLocked = errors.New("locked")

// tryLock always succeeds: without flock, replicas must not share a data directory.
func tryLock(*os.File) error { return nil }

// volume cannot be asked here, so nothing is ever removed to make room.
func volume(string) (free, size uint64, err error) { return 0, 0, errors.ErrUnsupported }
