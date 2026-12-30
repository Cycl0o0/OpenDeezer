package config

import (
	"os"

	"golang.org/x/sys/windows"
)

// TryLockFile takes an exclusive, nonblocking lock until the file is closed.
func TryLockFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// HoldFile has nothing to do here: Windows does not delete a file that a program has
// open, and a lock would keep the file itself from being written.
func HoldFile(*os.File) {}

// FileHeld is always false here: deleting a file in use fails by itself.
func FileHeld(string) bool { return false }
