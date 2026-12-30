//go:build !windows

package mediacache

import (
	"errors"

	"golang.org/x/sys/unix"
)

// lockBusy reports whether config.TryLockFile failed because somebody else has
// the lock, and not because this directory cannot be locked at all.
func lockBusy(err error) bool { return errors.Is(err, unix.EWOULDBLOCK) }
