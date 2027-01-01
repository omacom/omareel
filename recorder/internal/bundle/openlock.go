package bundle

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// OpenLockName is the file a live Reel reader or editor holds an advisory
// flock on. Destructive changes take it exclusively; readers share it.
const OpenLockName = ".open.lock"

// ErrBundleBusy reports that another live reader or editor holds the bundle's
// open lock.
var ErrBundleBusy = errors.New("the recording is in use")

// OpenLock is a held flock on a bundle's OpenLockName. Closing it releases the
// lock; moving or removing the bundle while it is held keeps the lock on the
// moved lock file until Close.
type OpenLock struct {
	file *os.File
}

func (l *OpenLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func openBundleLock(dir string, how int) (*OpenLock, error) {
	path := filepath.Join(dir, OpenLockName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		// A read-only bundle without a lock file still opens in the editor and
		// can be read; there is nothing to lock.
		return nil, nil
	}
	if err := unix.Flock(int(file.Fd()), how|unix.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrBundleBusy
		}
		return nil, nil
	}
	return &OpenLock{file: file}, nil
}

// LockShared takes a shared open lock for a live reader such as a background
// render or export. Multiple readers may hold it together, but it excludes an
// editor and destructive changes.
func LockShared(dir string) (*OpenLock, error) {
	return openBundleLock(dir, unix.LOCK_SH)
}

// LockExclusive takes the exclusive open lock for a destructive change such as
// rename or trash. It fails with ErrBundleBusy while an editor or reader holds
// the bundle.
func LockExclusive(dir string) (*OpenLock, error) {
	return openBundleLock(dir, unix.LOCK_EX)
}

// Locked reports whether another Reel process currently has this bundle open
// or is reading it. A bundle without the lock file has never been opened.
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
