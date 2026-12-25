package editor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/omacom/reel/internal/bundle"
	"golang.org/x/sys/unix"
)

func TestPathHonoursTheOverride(t *testing.T) {
	t.Setenv("REEL_EDITOR", "/opt/reel/reel-editor")
	got, err := Path()
	if err != nil {
		t.Fatalf("Path() error = %v", err)
	}
	if got != "/opt/reel/reel-editor" {
		t.Errorf("Path() = %q, want the REEL_EDITOR override", got)
	}
}

func TestPathFindsTheUserLocalEditor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("REEL_EDITOR", "")
	t.Setenv("PATH", t.TempDir())
	dir := filepath.Join(home, ".local", "lib", "reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, Binary)
	if err := os.WriteFile(want, []byte("editor"), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := Path()
	if err != nil {
		t.Fatalf("Path() error = %v", err)
	}
	if got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestBundleNeedsADirectoryWithScreen(t *testing.T) {
	dir := t.TempDir()
	if err := Bundle(dir); err == nil {
		t.Fatal("Bundle() accepted a directory without screen.mp4")
	}
	if err := os.WriteFile(filepath.Join(dir, "screen.mp4"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Bundle(dir); err != nil {
		t.Errorf("Bundle() rejected a bundle: %v", err)
	}
	if err := Bundle(filepath.Join(dir, "missing")); err == nil {
		t.Error("Bundle() accepted a path that does not exist")
	}
}

func TestBundleRefusesAnOpenBundle(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "screen.mp4"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, bundle.OpenLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := Bundle(dir); err == nil {
		t.Fatal("Bundle() accepted a bundle open in the editor")
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Bundle(dir); err != nil {
		t.Fatalf("Bundle() rejected a closed bundle: %v", err)
	}
}
