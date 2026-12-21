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

func TestSharedAndExclusiveLocksExcludeEachOther(t *testing.T) {
	dir := t.TempDir()
	reader, err := LockShared(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LockShared(dir)
	if err != nil {
		t.Fatalf("a second shared reader was refused: %v", err)
	}
	if !Locked(dir) {
		t.Error("a shared reader was not reported by Locked")
	}
	if _, err := LockExclusive(dir); err != ErrBundleBusy {
		t.Fatalf("exclusive lock while shared = %v, want ErrBundleBusy", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	change, err := LockExclusive(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockShared(dir); err != ErrBundleBusy {
		t.Fatalf("shared lock while exclusive = %v, want ErrBundleBusy", err)
	}
	if err := change.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err = LockShared(dir)
	if err != nil {
		t.Fatalf("shared lock after exclusive close: %v", err)
	}
	_ = reader.Close()
}
