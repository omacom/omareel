package bundle

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLockedReportsAnOpenBundle(t *testing.T) {
	dir := t.TempDir()
	if Locked(dir) {
		t.Fatal("an unopened bundle reported as open")
	}
	path := filepath.Join(dir, OpenLockName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if !Locked(dir) {
		t.Error("a held lock was not reported")
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if Locked(dir) {
		t.Error("a released lock still reported as open")
	}
}
