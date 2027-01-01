package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveOutputDirFollowsTheDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_VIDEOS_DIR", "")
	videos := filepath.Join(home, "Videos")
	legacy := filepath.Join(videos, "Reel")
	current := filepath.Join(videos, "reel")

	if got := DefaultOutputDir(); got != current {
		t.Fatalf("DefaultOutputDir() = %q, want %q", got, current)
	}
	if got := LegacyOutputDir(); got != legacy {
		t.Fatalf("LegacyOutputDir() = %q, want %q", got, legacy)
	}

	// Nothing on disk: the current default wins.
	if got := ResolveOutputDir(""); got != current {
		t.Fatalf("empty setting = %q, want %q", got, current)
	}

	// The old folder still holds the history while the rename is pending.
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := ResolveOutputDir(""); got != legacy {
		t.Fatalf("pending empty setting = %q, want %q", got, legacy)
	}
	if got := ResolveOutputDir(legacy); got != legacy {
		t.Fatalf("pending old default = %q, want %q", got, legacy)
	}
	if got := ResolveOutputDir("~/Videos/Reel"); got != legacy {
		t.Fatalf("pending ~ default = %q, want %q", got, legacy)
	}

	// Once the current folder exists too, the history reads it.
	if err := os.MkdirAll(current, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := ResolveOutputDir(""); got != current {
		t.Fatalf("migrated empty setting = %q, want %q", got, current)
	}
	if got := ResolveOutputDir(legacy); got != current {
		t.Fatalf("migrated old default = %q, want %q", got, current)
	}

	// A custom folder is the user's choice.
	custom := filepath.Join(home, "Takes")
	if got := ResolveOutputDir(custom); got != custom {
		t.Fatalf("custom setting = %q, want %q", got, custom)
	}
}

func TestUserVideosDirReadsUserDirsFromXDGConfigHome(t *testing.T) {
	home := t.TempDir()
	configHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv("XDG_VIDEOS_DIR", "")

	// A stale file under ~/.config must not win over XDG_CONFIG_HOME.
	decoy := filepath.Join(home, ".config")
	if err := os.MkdirAll(decoy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoy, "user-dirs.dirs"), []byte(
		`XDG_VIDEOS_DIR="$HOME/Wrong"`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configHome, "user-dirs.dirs"), []byte(
		`XDG_VIDEOS_DIR="$HOME/CustomVideos"`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	want := filepath.Join(home, "CustomVideos")
	if got := UserVideosDir(); got != want {
		t.Fatalf("UserVideosDir() = %q, want %q from XDG_CONFIG_HOME", got, want)
	}
	if got := DefaultOutputDir(); got != filepath.Join(want, "reel") {
		t.Fatalf("DefaultOutputDir() = %q, want %q", got, filepath.Join(want, "reel"))
	}
	paths := Discover()
	if wantConfig := filepath.Join(configHome, "omarchy", "reel.json"); paths.Config != wantConfig {
		t.Fatalf("Discover config = %q, want the same XDG config home %q", paths.Config, wantConfig)
	}
}
