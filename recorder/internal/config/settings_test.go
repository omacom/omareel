package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/omacom/reel/internal/platform"
)

func TestLoadSettingsCoercesShellText(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	body := `{"fps":"30","cursor":"off","renderAfterTake":"on","zoomFollow":"push","countdown":"5","quality":8000}`
	if err := os.WriteFile(paths.Config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	settings := LoadSettings(paths)
	if settings.FPS != 30 {
		t.Errorf("fps = %d, want 30", settings.FPS)
	}
	if settings.Cursor {
		t.Error("cursor = true, want false")
	}
	if _, ok := settings.Extra["renderAfterTake"]; !ok {
		t.Error("retired renderAfterTake key was dropped")
	}
	if settings.FollowPointer {
		t.Error("zoomFollow = follow, want push")
	}
	if settings.Countdown != 5 {
		t.Errorf("countdown = %d, want 5", settings.Countdown)
	}
	if settings.Quality != "8000" {
		t.Errorf("quality = %q, want the legacy numeric word", settings.Quality)
	}
}

func TestSharedEditorDefaultsCoerceAndRoundTrip(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	body := `{"defaultsVersion":3,"cursorSize":"2.25","cursorSmoothing":"off","cursorSpringMass":"1.5",
		"cursorHideIdleMs":"1500","keystrokesEnabled":"on","keystrokesHoldMs":"1200",
		"cursorRingColor":"#ff0000"}`
	if err := os.WriteFile(paths.Config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := LoadSettings(paths)
	if settings.CursorSize != 2.25 {
		t.Errorf("cursorSize = %v, want 2.25", settings.CursorSize)
	}
	if settings.CursorSmoothing {
		t.Error("cursorSmoothing = true, want false")
	}
	if settings.CursorSpringMass != 1.5 {
		t.Errorf("cursorSpringMass = %v, want 1.5", settings.CursorSpringMass)
	}
	if settings.CursorHideIdleMs != 1500 {
		t.Errorf("cursorHideIdleMs = %d, want 1500", settings.CursorHideIdleMs)
	}
	if !settings.KeystrokesEnabled {
		t.Error("keystrokesEnabled = false, want true")
	}
	if settings.KeystrokesHoldMs != 1200 {
		t.Errorf("keystrokesHoldMs = %d, want 1200", settings.KeystrokesHoldMs)
	}
	if err := SaveSettings(paths, settings); err != nil {
		t.Fatal(err)
	}
	reloaded := LoadSettings(paths)
	if reloaded.CursorRingColor != "#ff0000" || reloaded.CursorHideIdleMs != 1500 {
		t.Fatalf("round trip lost the shared cursor defaults: %#v", reloaded)
	}
}

func TestSharedEditorDefaultsStartFromTheEditorValues(t *testing.T) {
	settings := DefaultSettings()
	if settings.CursorSize != 1.5 || settings.CursorStyle != "light-arrow" {
		t.Fatalf("cursor defaults = %v/%q", settings.CursorSize, settings.CursorStyle)
	}
	if settings.CursorHideIdleMs != -1 {
		t.Fatalf("cursorHideIdleMs = %d, want -1 (off by default)", settings.CursorHideIdleMs)
	}
	if settings.KeystrokesEnabled || settings.KeystrokesPosition != "bottom-center" {
		t.Fatalf("keystroke defaults = %v/%q", settings.KeystrokesEnabled, settings.KeystrokesPosition)
	}
}

func TestReplayLengthPresetsAndCustomClamp(t *testing.T) {
	settings := DefaultSettings()
	settings.ReplayLength = "120"
	if got := settings.ReplayLengthSeconds(); got != 120 {
		t.Fatalf("preset seconds = %d, want 120", got)
	}
	settings.ReplayLength = "custom"
	settings.ReplaySeconds = 1
	if got := settings.ReplayLengthSeconds(); got != 2 {
		t.Fatalf("custom low clamp = %d, want 2", got)
	}
	settings.ReplaySeconds = 9000
	if got := settings.ReplayLengthSeconds(); got != 3600 {
		t.Fatalf("custom high clamp = %d, want 3600", got)
	}
	settings.ReplayLength = "stale"
	if got := settings.ReplayLengthSeconds(); got != 30 {
		t.Fatalf("unknown preset = %d, want 30", got)
	}
}

func TestReplayStorageAndSwitchCoercion(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	body := `{"replayBuffer":"on","replayStorage":"DISK","replaySeconds":"45","replayFps":"60"}`
	if err := os.WriteFile(paths.Config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := LoadSettings(paths)
	if !settings.ReplayBuffer {
		t.Fatal("replayBuffer = false, want true")
	}
	if settings.ReplaySeconds != 45 {
		t.Fatalf("replaySeconds = %d, want 45", settings.ReplaySeconds)
	}
	if got := settings.ReplayStorageValue(); got != "disk" {
		t.Fatalf("storage = %q, want disk", got)
	}
	if settings.ReplayLength != "30" {
		t.Fatalf("default length = %q, want 30", settings.ReplayLength)
	}
	if got, err := settings.ReplayFrames(); err != nil || got != 60 {
		t.Fatalf("replay fps = %d, err = %v, want 60", got, err)
	}
}

func TestReplayFramesFollowRecordingByDefault(t *testing.T) {
	settings := DefaultSettings()
	if got, err := settings.ReplayFrames(); err != nil || got != 60 {
		t.Fatalf("default buffer fps = %d, err = %v, want the recording rate 60", got, err)
	}
	settings.FPS = 120
	if got, err := settings.ReplayFrames(); err != nil || got != 120 {
		t.Fatalf("matching buffer fps = %d, err = %v, want 120", got, err)
	}
	settings.ReplayFPS = 30
	if got, err := settings.ReplayFrames(); err != nil || got != 30 {
		t.Fatalf("pinned buffer fps = %d, err = %v, want 30", got, err)
	}
}

func TestReplayFramesRejectsUnsupportedRates(t *testing.T) {
	settings := DefaultSettings()
	settings.ReplayFPS = 24
	if _, err := settings.ReplayFrames(); err == nil {
		t.Fatal("an unsupported buffer frame rate was accepted")
	}
}

func TestApplySettingsOverlaysThePatch(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	if err := SaveSettings(paths, Settings{FPS: 60, OutputDir: "/videos"}); err != nil {
		t.Fatal(err)
	}
	settings, err := ApplySettings(paths, map[string]any{"fps": 30, "cursor": false})
	if err != nil {
		t.Fatal(err)
	}
	if settings.FPS != 30 {
		t.Fatalf("fps = %d, want 30", settings.FPS)
	}
	if settings.OutputDir != "/videos" {
		t.Fatalf("outputDir = %q, want /videos", settings.OutputDir)
	}
	if settings.Cursor {
		t.Fatal("cursor = true, want false")
	}
}

func TestSettingsKeepUnknownKeys(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	body := `{"fps":30,"futureOption":{"enabled":true}}`
	if err := os.WriteFile(paths.Config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	settings := LoadSettings(paths)
	if err := SaveSettings(paths, settings); err != nil {
		t.Fatal(err)
	}
	reloaded := LoadSettings(paths)
	if _, ok := reloaded.Extra["futureOption"]; !ok {
		t.Fatalf("unknown key was dropped: %#v", reloaded.Extra)
	}
}

// The panel renders its defaults from manifest.json. The engine must start from
// the same values, or a row that shows Off can record On.
func TestIdleCursorHidingIsOffByDefaultAndMigratesOldDefault(t *testing.T) {
	if got := DefaultSettings().CursorHideIdleMs; got != -1 {
		t.Fatalf("default cursorHideIdleMs = %d, want -1", got)
	}
	cases := []struct {
		name string
		body string
		want int64
	}{
		{"old untouched 1500 moves to off", `{"cursorHideIdleMs":1500}`, -1},
		{"version 2 default 1500 moves to off", `{"defaultsVersion":2,"cursorHideIdleMs":1500}`, -1},
		{"old explicit other delay stays", `{"cursorHideIdleMs":3000}`, 3000},
		{"new explicit 1500 stays", `{"defaultsVersion":3,"cursorHideIdleMs":1500}`, 1500},
		{"new off stays", `{"defaultsVersion":3,"cursorHideIdleMs":-1}`, -1},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			paths := platform.ForTest(t.TempDir())
			if err := os.WriteFile(paths.Config, []byte(test.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := LoadSettings(paths).CursorHideIdleMs; got != test.want {
				t.Fatalf("cursorHideIdleMs = %d, want %d", got, test.want)
			}
		})
	}
}

func TestManifestDefaultsMatchEngineDefaults(t *testing.T) {
	raw, err := os.ReadFile("../../../manifest.json")
	if err != nil {
		t.Skipf("manifest is not available: %v", err)
	}
	var manifest struct {
		BarWidget struct {
			Defaults map[string]any `json:"defaults"`
		} `json:"barWidget"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	engineJSON, err := json.Marshal(DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	var engine map[string]any
	if err := json.Unmarshal(engineJSON, &engine); err != nil {
		t.Fatal(err)
	}
	normalize := func(value any) any {
		text, ok := value.(string)
		if !ok {
			return value
		}
		switch text {
		case "on":
			return true
		case "off":
			return false
		default:
			return text
		}
	}
	for key, want := range manifest.BarWidget.Defaults {
		got, ok := engine[key]
		if !ok {
			t.Errorf("manifest key %q has no engine default", key)
			continue
		}
		if normalize(got) != normalize(want) {
			t.Errorf("%s default = %v, manifest says %v", key, got, want)
		}
	}
}

func TestShowShortcutsMigratesToTheSharedOverlay(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	if err := os.MkdirAll(paths.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Config, []byte(`{"showShortcuts":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadSettings(paths); !got.KeystrokesEnabled {
		t.Error("showShortcuts on should enable the shared overlay")
	}
	if err := os.WriteFile(paths.Config, []byte(`{"showShortcuts":true,"keystrokesEnabled":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadSettings(paths); got.KeystrokesEnabled {
		t.Error("an explicit keystrokesEnabled false must win")
	}
}

func TestExportQualityMapsTheCaptureLevel(t *testing.T) {
	cases := map[string]string{
		"very_low":  "web",
		"low":       "web",
		"medium":    "web",
		"high":      "social",
		"very_high": "social",
		"ultra":     "studio",
		"":          "social",
	}
	for capture, want := range cases {
		if got := NormalizeExportQuality("", capture); got != want {
			t.Errorf("NormalizeExportQuality(\"\", %q) = %q, want %q", capture, got, want)
		}
	}
	for _, preset := range []string{"web", "social", "studio"} {
		if got := NormalizeExportQuality(preset, "ultra"); got != preset {
			t.Errorf("explicit %q became %q", preset, got)
		}
	}
	if got := NormalizeExportQuality("web-high", "ultra"); got != "web" {
		t.Errorf("legacy web-high became %q", got)
	}
}

func TestDefaultSettingsRoundTrip(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	if err := SaveSettings(paths, DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if got := LoadSettings(paths); got.FPS != 60 || got.Quality != "very_high" {
		t.Fatalf("round trip lost defaults: %+v", got)
	}
}

func TestUpdateSettingsPreservesEditorKeys(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	body := `{"preservedEditorKey":true,"cursorSize":2.25,"fps":60}`
	if err := os.WriteFile(paths.Config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateSettings(paths, map[string]any{"fps": 30}); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(text, &document); err != nil {
		t.Fatal(err)
	}
	if document["preservedEditorKey"] != true || document["cursorSize"] != 2.25 {
		t.Fatalf("editor-only keys were dropped: %s", text)
	}
	if document["fps"] != 30.0 {
		t.Fatalf("fps = %#v, want 30", document["fps"])
	}
}

func TestUpdateSettingsWaitsForTheLock(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	unlock, err := lockSettings(paths)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := UpdateSettings(paths, map[string]any{"fps": 30})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("update finished while the lock was held: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("update: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("update did not finish after the lock was released")
	}
	if got := LoadSettings(paths).FPS; got != 30 {
		t.Errorf("fps = %d, want 30", got)
	}
}

func TestClearOutputDirIfKeepsConcurrentSettingsChanges(t *testing.T) {
	t.Run("unrelated change survives", func(t *testing.T) {
		paths := platform.ForTest(t.TempDir())
		settings := DefaultSettings()
		settings.OutputDir = "/legacy/takes"
		settings.FPS = 60
		if err := SaveSettings(paths, settings); err != nil {
			t.Fatal(err)
		}
		unlock, err := lockSettings(paths)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			changed, err := ClearOutputDirIf(paths, "/legacy/takes")
			if err == nil && !changed {
				err = errors.New("clear skipped despite matching outputDir")
			}
			done <- err
		}()
		select {
		case err := <-done:
			unlock()
			t.Fatalf("clear finished while the lock was held: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		settings.FPS = 30
		if err := SaveSettings(paths, settings); err != nil {
			unlock()
			t.Fatal(err)
		}
		unlock()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("clear: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("clear did not finish after the lock was released")
		}
		got := LoadSettings(paths)
		if got.OutputDir != "" || got.FPS != 30 {
			t.Fatalf("settings = %+v, want empty outputDir and preserved fps 30", got)
		}
	})

	t.Run("changed outputDir is preserved", func(t *testing.T) {
		paths := platform.ForTest(t.TempDir())
		settings := DefaultSettings()
		settings.OutputDir = "/legacy/takes"
		if err := SaveSettings(paths, settings); err != nil {
			t.Fatal(err)
		}
		settings.OutputDir = "/custom/takes"
		if err := SaveSettings(paths, settings); err != nil {
			t.Fatal(err)
		}
		changed, err := ClearOutputDirIf(paths, "/legacy/takes")
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			t.Fatal("clear changed a custom outputDir")
		}
		if got := LoadSettings(paths).OutputDir; got != "/custom/takes" {
			t.Fatalf("outputDir = %q, want /custom/takes", got)
		}
	})
}

func TestOpenEditorIsOnByDefaultAndMigratesTheOldOff(t *testing.T) {
	if !DefaultSettings().OpenEditor {
		t.Fatal("openEditor default = false, want true")
	}
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"missing key is on", `{}`, true},
		{"old off moves to on", `{"openEditor":false}`, true},
		{"version 3 off moves to on", `{"defaultsVersion":3,"openEditor":false}`, true},
		{"version 3 on stays", `{"defaultsVersion":3,"openEditor":true}`, true},
		{"explicit off after the new default stays", `{"defaultsVersion":4,"openEditor":false}`, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			paths := platform.ForTest(t.TempDir())
			if err := os.WriteFile(paths.Config, []byte(test.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := LoadSettings(paths).OpenEditor; got != test.want {
				t.Fatalf("openEditor = %v, want %v", got, test.want)
			}
		})
	}
}

func TestDefaultSettingsAre1080p60(t *testing.T) {
	settings := DefaultSettings()
	if settings.FPS != 60 {
		t.Errorf("fps = %d, want 60", settings.FPS)
	}
	if DefaultResolution != "1920x1080" || settings.Resolution != DefaultResolution {
		t.Errorf("resolution = %q (constant %q), want 1920x1080", settings.Resolution, DefaultResolution)
	}
	if settings.DefaultsVersion != CurrentSettingsDefaultsVersion {
		t.Errorf("defaultsVersion = %d, want %d", settings.DefaultsVersion, CurrentSettingsDefaultsVersion)
	}
}

func TestSettingsDefaultsMigrationKeepsUserChoices(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"old untouched native default moves to 1080p", `{"fps":60,"resolution":"0x0"}`, "1920x1080"},
		{"user capped resolution stays", `{"resolution":"2560x1440"}`, "2560x1440"},
		{"user native choice after the new default stays", `{"defaultsVersion":2,"resolution":"0x0"}`, "0x0"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			paths := platform.ForTest(t.TempDir())
			if err := os.WriteFile(paths.Config, []byte(test.body), 0o600); err != nil {
				t.Fatal(err)
			}
			settings := LoadSettings(paths)
			if settings.Resolution != test.want {
				t.Fatalf("resolution = %q, want %q", settings.Resolution, test.want)
			}
			if settings.DefaultsVersion != CurrentSettingsDefaultsVersion {
				t.Fatalf("defaultsVersion = %d, want %d", settings.DefaultsVersion, CurrentSettingsDefaultsVersion)
			}
		})
	}
}

func TestChangingResolutionAfterMigrationKeepsNative(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	if err := os.WriteFile(paths.Config, []byte(`{"fps":120,"resolution":"1920x1080"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateSettings(paths, map[string]any{"resolution": "0x0"}); err != nil {
		t.Fatal(err)
	}
	settings := LoadSettings(paths)
	if settings.Resolution != "0x0" || settings.FPS != 120 {
		t.Fatalf("stored choices changed: resolution=%q fps=%d", settings.Resolution, settings.FPS)
	}
}

func TestLegacyOmareelSettingsFillMissingKeys(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	legacy := filepath.Join(root, "omareel", "settings.json")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{
		"systemAudio": true,
		"microphone": false,
		"microphoneDevice": "usb-mic",
		"countdownBeforeRecording": true,
		"webcam": {
			"enabled": true,
			"device": "/dev/video4",
			"captureHeight": 720,
			"rotation": 90,
			"flipHorizontal": true,
			"shape": "square",
			"radius": 24
		}
	}`
	if err := os.WriteFile(legacy, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	settings := LoadSettings(paths)
	if !settings.DesktopAudio {
		t.Error("desktop audio was not migrated from systemAudio")
	}
	if settings.MicrophoneAudio {
		t.Error("microphone=true, want false")
	}
	if settings.MicrophoneDevice != "usb-mic" {
		t.Errorf("microphoneDevice = %q, want usb-mic", settings.MicrophoneDevice)
	}
	if settings.Countdown != 3 {
		t.Errorf("countdown = %d, want 3", settings.Countdown)
	}
	if settings.Webcam != "medium" || settings.WebcamDevice != "/dev/video4" {
		t.Errorf("webcam = %q device = %q", settings.Webcam, settings.WebcamDevice)
	}
	if settings.WebcamHeight != 720 || settings.WebcamRotation != 90 || !settings.WebcamFlip {
		t.Errorf("webcam style = height %d rotation %d flip %t", settings.WebcamHeight, settings.WebcamRotation, settings.WebcamFlip)
	}
	if settings.WebcamShape != "square" || settings.WebcamRadius != 24 {
		t.Errorf("webcam shape = %q radius %v", settings.WebcamShape, settings.WebcamRadius)
	}

	// A value the panel already stored in reel.json wins over the legacy file.
	if err := os.WriteFile(paths.Config, []byte(`{"desktopAudio":false,"fps":30}`), 0o600); err != nil {
		t.Fatal(err)
	}
	settings = LoadSettings(paths)
	if settings.DesktopAudio {
		t.Error("reel.json desktopAudio was overridden by legacy settings")
	}
	if settings.FPS != 30 {
		t.Errorf("fps = %d, want 30", settings.FPS)
	}
	if settings.WebcamDevice != "/dev/video4" {
		t.Error("missing webcam key was not filled from legacy settings")
	}
}

func TestLegacyOmarecordSettingsAreAYoungerFallback(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	older := filepath.Join(root, "omarecord", "settings.json")
	if err := os.MkdirAll(filepath.Dir(older), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(older, []byte(`{"systemAudio":true,"microphone":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := LoadSettings(paths)
	if !settings.DesktopAudio || !settings.MicrophoneAudio {
		t.Errorf("omarecord settings not migrated: desktop=%t mic=%t", settings.DesktopAudio, settings.MicrophoneAudio)
	}
}
