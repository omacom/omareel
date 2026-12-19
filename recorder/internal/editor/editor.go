// Package editor locates the separate Reel editor application and checks a
// bundle before launching it. The recorder is this repository's static Go
// engine; the editor is the Qt application installed by its own Arch package.
package editor

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/platform"
)

// Binary is the editor package's internal Qt executable.
const Binary = "reel-editor"

// Path finds the Qt editor binary. The editor package installs it under
// lib/reel; the PATH fallback keeps older installs and development layouts
// working without making `reel-editor` a public command.
func Path() (string, error) {
	if override := os.Getenv("REEL_EDITOR"); override != "" {
		return override, nil
	}
	if self, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(self), Binary)
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	candidates := []string{"/usr/lib/reel/" + Binary, "/usr/local/lib/reel/" + Binary}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append([]string{filepath.Join(home, ".local", "lib", "reel", Binary)}, candidates...)
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	if found, err := exec.LookPath(Binary); err == nil {
		return found, nil
	}
	return "", fmt.Errorf("cannot find the Reel editor; install it with `omarchy-pkg-add reel`")
}

// BundleInput reports why a path is not a recording bundle before a spawned
// launch hides the editor's own error. The editor checks the same files.
func BundleInput(path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a recording bundle", path)
	}
	if !platform.IsRegularFile(filepath.Join(path, "screen.mp4")) {
		return fmt.Errorf("%s has no screen.mp4; it is not a Reel recording", path)
	}
	return nil
}

// Bundle reports why a path cannot be opened for editing before a detached
// launch hides the editor's own error.
func Bundle(path string) error {
	if err := BundleInput(path); err != nil {
		return err
	}
	if bundle.Locked(path) {
		return fmt.Errorf("%s is already open in the Reel editor", path)
	}
	return nil
}
