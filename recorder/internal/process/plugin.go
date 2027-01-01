package process

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// CapturePluginName is the Hyprland plugin that keeps the compositor's
// software cursor out of capture buffers while leaving it visible on screen.
const CapturePluginName = "reel-capture-exclude"

// legacyCapturePluginName is omareel's capture plugin. It hooks the same
// Hyprland functions but excludes the old `omareel-` layer namespace, so it
// must never be mistaken for the Reel plugin or left loaded beside it.
const legacyCapturePluginName = "omareel-capture-exclude"

// ErrCapturePluginMissing means no capture plugin build was found on disk.
var ErrCapturePluginMissing = errors.New("the Reel Hyprland capture plugin is not installed")

// ErrCapturePluginLoad means a capture plugin build exists, but Hyprland
// refused or failed to load it.
var ErrCapturePluginLoad = errors.New("the Reel Hyprland capture plugin failed to load")

// EnsureCapturePlugin loads the Hyprland capture plugin when it is available.
// Hyprland otherwise switches to a software cursor under zoom and bakes it
// into screen.mp4, so a manual-zoom take needs this plugin.
func EnsureCapturePlugin(paths platform.Paths) error {
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return nil
	}
	if capturePluginLoaded() {
		return nil
	}
	if legacyCapturePluginLoaded() && !unloadLegacyCapturePlugin(paths) {
		return fmt.Errorf(
			"the old %s plugin is still loaded; restart Hyprland, then record again",
			legacyCapturePluginName,
		)
	}
	failures := []string{}
	for _, candidate := range capturePluginCandidates() {
		if candidate == "" || !platform.IsRegularFile(candidate) {
			continue
		}
		output, err := platform.RunStdoutWithin(2*time.Second, "hyprctl", "plugin", "load", candidate)
		loaded := err == nil && strings.TrimSpace(output) == "ok" && capturePluginLoaded()
		if loaded {
			platform.Log(paths, "capture: loaded "+CapturePluginName+" from "+candidate)
			return nil
		}
		reason := capturePluginLoadFailure(output, err, loaded)
		platform.Log(paths, "capture: could not load the plugin at "+candidate+": "+reason)
		failures = append(failures, candidate+": "+reason)
	}
	if len(failures) > 0 {
		return fmt.Errorf(
			"%w: %s; restart Hyprland after an update or rebuild the plugin (scripts/install-capture-plugin)",
			ErrCapturePluginLoad, strings.Join(failures, "; "),
		)
	}
	return fmt.Errorf(
		"%w; build editor/plugin and install it in ~/.local/lib/reel",
		ErrCapturePluginMissing,
	)
}

// capturePluginLoadFailure explains why a plugin build Hyprland was asked to
// load is not running, keeping hyprctl's reply for the log.
func capturePluginLoadFailure(output string, err error, loaded bool) string {
	if err != nil {
		return err.Error()
	}
	output = strings.TrimSpace(output)
	if output != "" && output != "ok" {
		return output
	}
	if output == "ok" {
		if loaded {
			return "the plugin is not listed as loaded"
		}
		return "Hyprland did not list the plugin after loading it"
	}
	return "hyprctl plugin load returned no confirmation"
}

// capturePluginNames lists the loaded Hyprland plugins by exact name. The old
// omareel plugin's name contains "reel-capture-exclude", so a substring check
// would mistake it for the Reel plugin.
func capturePluginNames() map[string]bool {
	output, err := platform.RunStdoutWithin(2*time.Second, "hyprctl", "-j", "plugin", "list")
	if err != nil {
		return nil
	}
	return parsePluginNames(output)
}

func parsePluginNames(output string) map[string]bool {
	var plugins []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(output), &plugins) != nil {
		return nil
	}
	names := make(map[string]bool, len(plugins))
	for _, plugin := range plugins {
		if plugin.Name != "" {
			names[plugin.Name] = true
		}
	}
	return names
}

func capturePluginLoaded() bool {
	return capturePluginNames()[CapturePluginName]
}

func legacyCapturePluginLoaded() bool {
	return capturePluginNames()[legacyCapturePluginName]
}

// unloadLegacyCapturePlugin tries to unload omareel's capture plugin from the
// running compositor. The package replacement removes its file on disk, but a
// running Hyprland keeps the old module loaded until it is unloaded or
// restarted.
func unloadLegacyCapturePlugin(paths platform.Paths) bool {
	candidates := []string{}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "lib", "omareel", legacyCapturePluginName+".so"),
		)
		if matches, globErr := filepath.Glob(filepath.Join(home, ".local", "lib", "omareel", "*", legacyCapturePluginName+".so")); globErr == nil {
			candidates = append(candidates, matches...)
		}
	}
	candidates = append(candidates,
		"/usr/lib/omareel/"+legacyCapturePluginName+".so",
		"/usr/local/lib/omareel/"+legacyCapturePluginName+".so",
	)
	seen := map[string]bool{}
	tried := []string{}
	for _, candidate := range candidates {
		if candidate == "" || seen[candidate] {
			continue
		}
		seen[candidate] = true
		tried = append(tried, candidate)
		// Try the path even when the package upgrade already removed the file:
		// Hyprland keeps the loaded module under the path it was loaded from.
		if _, err := platform.RunStdoutWithin(2*time.Second, "hyprctl", "plugin", "unload", candidate); err == nil && !legacyCapturePluginLoaded() {
			platform.Log(paths, "capture: unloaded legacy "+legacyCapturePluginName+" from "+candidate)
			return true
		}
	}
	// Some Hyprland builds unload by plugin name rather than by file path.
	if _, err := platform.RunStdoutWithin(2*time.Second, "hyprctl", "plugin", "unload", legacyCapturePluginName); err == nil && !legacyCapturePluginLoaded() {
		platform.Log(paths, "capture: unloaded legacy "+legacyCapturePluginName)
		return true
	}
	platform.Log(paths, "capture: legacy "+legacyCapturePluginName+" is still loaded; restart Hyprland ("+strings.Join(tried, ", ")+")")
	return false
}

// CapturePluginStatus reports whether a capture plugin build is installed and
// whether Hyprland has it loaded. Manual zoom needs the plugin; without it the
// take records at 1x and the software cursor is hidden the slow way.
func CapturePluginStatus() (installed, loaded bool) {
	loaded = capturePluginLoaded()
	for _, candidate := range capturePluginCandidates() {
		if candidate != "" && platform.IsRegularFile(candidate) {
			installed = true
			break
		}
	}
	return installed, loaded
}

// capturePluginStatus is the loaded plugin's `reel-exclude status` reply.
type capturePluginStatus struct {
	UnzoomedCapture bool  `json:"unzoomed_capture"`
	CursorExclusion *bool `json:"cursor_exclusion"`
}

func parseCapturePluginStatus(output string) (capturePluginStatus, bool) {
	var status capturePluginStatus
	if json.Unmarshal([]byte(output), &status) != nil {
		return capturePluginStatus{}, false
	}
	return status, true
}

func (s capturePluginStatus) excludesCursor() bool {
	if s.CursorExclusion != nil {
		return *s.CursorExclusion
	}
	// Older 0.57 plugin builds reported only unzoomed_capture, which is set by
	// the same Hyprland >= 0.57 build that installs the software-cursor hook.
	return s.UnzoomedCapture
}

func readCapturePluginStatus() (capturePluginStatus, bool) {
	output, err := platform.RunStdoutWithin(2*time.Second, "hyprctl", "reel-exclude", "status")
	if err != nil {
		return capturePluginStatus{}, false
	}
	return parseCapturePluginStatus(output)
}

// CapturePluginUnzoomed reports whether the loaded capture plugin copies the
// scene at 1x while the display zooms. Older plugin builds bake the zoom into
// screen.mp4, so their project intervals must stay read-only in the editor.
func CapturePluginUnzoomed() bool {
	status, ok := readCapturePluginStatus()
	return ok && status.UnzoomedCapture
}

// CapturePluginExcludesCursor reports whether the loaded capture plugin keeps
// the compositor's software cursor out of capture buffers. The Hyprland 0.56
// build only excludes layers, so callers still hide the compositor cursor as
// the fallback on that build.
func CapturePluginExcludesCursor() bool {
	status, ok := readCapturePluginStatus()
	return ok && status.excludesCursor()
}

// CursorVisibility is the plugin's `reel-exclude cursor` reply.
type CursorVisibility struct {
	Visible      bool
	Surface      bool
	SurfaceKnown bool
}

// CapturePluginCursorVisibility reports the source pointer's visibility and,
// when the plugin reports it, whether the client supplies a cursor surface.
func CapturePluginCursorVisibility() (CursorVisibility, bool) {
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return CursorVisibility{}, false
	}
	output, err := platform.RunStdoutWithin(300*time.Millisecond, "hyprctl", "reel-exclude", "cursor")
	if err != nil {
		return CursorVisibility{}, false
	}
	return parseCursorVisibility(output)
}

// CapturePluginCursorVisible reports whether the source pointer is visible:
// there is a client cursor surface and it is not hidden by cursor:invisible or
// input capture. Hyprland's own hide conditions (hide_on_key_press,
// inactive_timeout, hide_on_touch/tablet) are ignored so the editor's Hide when
// idle setting controls idle hiding. ok is false when the plugin or its cursor
// command is unavailable, or when an older plugin replies without its version,
// so callers keep the pointer visible instead of recording a timeline that
// hid it on every key press or idle timeout.
func CapturePluginCursorVisible() (visible, ok bool) {
	status, ok := CapturePluginCursorVisibility()
	return status.Visible, ok
}

func parseCursorVisible(output string) (visible, ok bool) {
	status, ok := parseCursorVisibility(output)
	return status.Visible, ok
}

func parseCursorVisibility(output string) (CursorVisibility, bool) {
	var status struct {
		Version int   `json:"version"`
		Visible *bool `json:"visible"`
		Surface *bool `json:"surface"`
	}
	if json.Unmarshal([]byte(output), &status) != nil || status.Version < 2 || status.Visible == nil {
		return CursorVisibility{}, false
	}
	result := CursorVisibility{Visible: *status.Visible}
	if status.Surface != nil {
		result.Surface = *status.Surface
		result.SurfaceKnown = true
	}
	return result, true
}

func capturePluginCandidates() []string {
	var candidates []string
	if override := strings.TrimSpace(os.Getenv("REEL_PLUGIN_PATH")); override != "" {
		candidates = append(candidates, override)
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "lib", "reel", CapturePluginName+".so"),
			filepath.Join(home, ".local", "lib", "reel", "hyprland-0.57.2", CapturePluginName+".so"),
		)
	}
	candidates = append(candidates,
		"/usr/lib/reel/"+CapturePluginName+".so",
		"/usr/local/lib/reel/"+CapturePluginName+".so",
	)
	if executable, err := os.Executable(); err == nil {
		dir := filepath.Dir(executable)
		candidates = append(candidates,
			filepath.Join(dir, CapturePluginName+".so"),
			filepath.Join(dir, "..", "lib", "reel", CapturePluginName+".so"),
		)
	}
	return candidates
}
