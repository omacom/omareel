package bundle

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// OpenLockName is the file an open editor holds an advisory lock on.
const OpenLockName = ".open.lock"

// Locked reports whether an editor currently has this bundle open. The editor
// holds an exclusive flock on OpenLockName for as long as the window lives; a
// failed non-blocking lock means another process holds it. A bundle without the
// file has never been opened in the editor.
func Locked(dir string) bool {
	file, err := os.Open(filepath.Join(dir, OpenLockName))
	if err != nil {
		return false
	}
	defer file.Close()
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN)
	}
	_ = unix.Flock(int(file.Fd()), unix.LOCK_UN)
	return false
}
