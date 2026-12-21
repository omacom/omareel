package recorder

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/omacom/reel/internal/platform"
	"golang.org/x/sys/unix"
)

// takeOwnerLockName is the runtime lock held by the process running Start for
// the whole take. Releasing it after runTake's cleanup tells a separate `reel
// stop` process that the listeners and shared paths are safe to touch.
const takeOwnerLockName = "take-owner.lock"

func takeOwnerLockPath(paths platform.Paths) string {
	return filepath.Join(paths.Runtime, takeOwnerLockName)
}

type takeOwnerLock struct {
	file *os.File
}

func acquireTakeOwner(paths platform.Paths) (*takeOwnerLock, error) {
	if err := os.MkdirAll(paths.Runtime, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(takeOwnerLockPath(paths), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, errors.New("cannot open the take owner lock")
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, errors.New("Reel is already busy. Stop the current take first.")
	}
	return &takeOwnerLock{file: file}, nil
}

func (l *takeOwnerLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

// waitForTakeOwner blocks until the take owner has released its runtime lock
// (after closing listeners and cleaning shared paths) or the timeout passes.
func waitForTakeOwner(paths platform.Paths, timeout time.Duration) bool {
	path := takeOwnerLockPath(paths)
	if _, err := os.Stat(path); err != nil {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if err == nil {
			if flockErr := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); flockErr == nil {
				_ = unix.Flock(int(file.Fd()), unix.LOCK_UN)
				_ = file.Close()
				return true
			}
			_ = file.Close()
		} else if os.IsNotExist(err) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}
