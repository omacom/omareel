package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/omacom/reel/internal/platform"
	"golang.org/x/sys/unix"
)

// maxConfigBytes bounds the settings file. A larger file is corrupt or planted;
// it is ignored rather than turned into the shell's status output.
const maxConfigBytes = 256 * 1024

// CurrentSettingsDefaultsVersion is bumped when a default changes, so an old
// settings file can move values that still equal the old default without
// overriding a choice the user made.
const CurrentSettingsDefaultsVersion = 4

// DefaultResolution is the capture and export cap a fresh install starts from.
const DefaultResolution = "1920x1080"

// Settings is the user's settings document. Unknown keys are preserved so a
// hand-edited or newer file survives a load and save.
type Settings struct {
	DesktopAudio     bool    `json:"desktopAudio"`
	MicrophoneAudio  bool    `json:"microphoneAudio"`
	DesktopDevice    string  `json:"desktopDevice"`
	MicrophoneDevice string  `json:"microphoneDevice"`
	Cursor           bool    `json:"cursor"`
	Webcam           string  `json:"webcam"`
	WebcamDevice     string  `json:"webcamDevice"`
	WebcamHeight     int64   `json:"webcamHeight"`
	WebcamRotation   int64   `json:"webcamRotation"`
	WebcamFlip       bool    `json:"webcamFlipHorizontal"`
	WebcamShape      string  `json:"webcamShape"`
	WebcamRadius     float64 `json:"webcamRadius"`
	OpenEditor       bool    `json:"openEditor"`
	Countdown        int64   `json:"countdown"`
	FPS              int64   `json:"fps"`
	DefaultsVersion  int     `json:"defaultsVersion,omitempty"`
	// ShellSettingsMigrated records the one-time import of the old panel widget
	// settings from Omarchy's shell.json into reel.json.
	ShellSettingsMigrated bool    `json:"shellSettingsMigrated,omitempty"`
	Quality               string  `json:"quality"`
	ExportQuality         string  `json:"exportQuality"`
	Codec                 string  `json:"codec"`
	Resolution            string  `json:"resolution"`
	OutputDir             string  `json:"outputDir"`
	FilenamePrefix        string  `json:"filenamePrefix"`
	Notifications         bool    `json:"notifications"`
	ManualZoom            bool    `json:"manualZoom"`
	ZoomMax               float64 `json:"zoomMax"`
	FollowPointer         bool    `json:"zoomFollow"`
	PanStep               int64   `json:"panStep"`
	ShowShortcuts         bool    `json:"showShortcuts"`

	// The editor's cursor and keystroke defaults. The editor applies them to a
	// new project and writes back the values the user changes while editing.
	CursorSize                  float64 `json:"cursorSize"`
	CursorStyle                 string  `json:"cursorStyle"`
	CursorSmoothing             bool    `json:"cursorSmoothing"`
	CursorSpringMass            float64 `json:"cursorSpringMass"`
	CursorSpringStiffness       float64 `json:"cursorSpringStiffness"`
	CursorSpringDamping         float64 `json:"cursorSpringDamping"`
	CursorClickShrink           float64 `json:"cursorClickShrink"`
	CursorHideIdleMs            int64   `json:"cursorHideIdleMs"`
	CursorRingColor             string  `json:"cursorRingColor"`
	CursorClickSound            string  `json:"cursorClickSound"`
	CursorRotateOnXMovementRate float64 `json:"cursorRotateOnXMovementRatio"`
	KeystrokesEnabled           bool    `json:"keystrokesEnabled"`
	KeystrokesPosition          string  `json:"keystrokesPosition"`
	KeystrokesSize              float64 `json:"keystrokesSize"`
	KeystrokesHoldMs            int64   `json:"keystrokesHoldMs"`
	ReplayBuffer                bool    `json:"replayBuffer"`
	ReplayLength                string  `json:"replayLength"`
	ReplaySeconds               int64   `json:"replaySeconds"`
	ReplayStorage               string  `json:"replayStorage"`
	ReplayFPS                   int64   `json:"replayFps"`

	Extra map[string]any `json:"-"`
}

// DefaultSettings is the settings object a fresh install starts from.
func DefaultSettings() Settings {
	// Omarchy's own screen recording is silent unless audio is asked for;
	// Reel starts from the same place so a fresh install matches it.
	return Settings{
		DesktopAudio:    false,
		MicrophoneAudio: false,
		Cursor:          true,
		Webcam:          "off",
		WebcamHeight:    1080,
		WebcamShape:     "round",
		WebcamRadius:    16,
		OpenEditor:      true,
		Countdown:       0,
		FPS:             60,
		DefaultsVersion: CurrentSettingsDefaultsVersion,
		Quality:         "very_high",
		// Empty means "derive from Quality"; the panel shows the resolved
		// value and the recorder freezes it into the take.
		ExportQuality: "",
		Codec:         "auto",
		Resolution:    DefaultResolution,
		ManualZoom:    true,
		ZoomMax:       2,
		FollowPointer: true,
		PanStep:       60,
		ShowShortcuts: false,

		CursorSize:                  1.5,
		CursorStyle:                 "light-arrow",
		CursorSmoothing:             true,
		CursorSpringMass:            3,
		CursorSpringStiffness:       470,
		CursorSpringDamping:         70,
		CursorClickShrink:           0.8,
		CursorHideIdleMs:            -1,
		CursorRingColor:             "#7aa2f7",
		CursorClickSound:            "none",
		CursorRotateOnXMovementRate: 0.5,
		KeystrokesEnabled:           false,
		KeystrokesPosition:          "bottom-center",
		KeystrokesSize:              1,
		KeystrokesHoldMs:            900,
		ReplayLength:                "30",
		ReplaySeconds:               30,
		ReplayStorage:               "ram",
		ReplayFPS:                   0,
	}
}

// ExportQualityForCapture maps the panel's capture level onto the editor's
// export presets. The panel keeps its six encoder levels; the editor only
// needs the three sizes a finished video is shared at.
func ExportQualityForCapture(quality string) string {
	switch strings.ToLower(strings.TrimSpace(quality)) {
	case "very_low", "low", "medium":
		return "web"
	case "ultra":
		return "studio"
	default:
		return "social"
	}
}

// NormalizeExportQuality resolves the stored export preset, accepting the old
// editor names and falling back to the capture level when nothing is set.
func NormalizeExportQuality(raw, captureQuality string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "web", "web-low", "web-high":
		return "web"
	case "social", "high":
		return "social"
	case "studio", "best", "very_high":
		return "studio"
	default:
		return ExportQualityForCapture(captureQuality)
	}
}

// LoadSettings reads the settings file. A missing or malformed file yields the
// defaults (filled from a legacy omareel/omarecord settings file when one
// exists), because a recorder must still start on a damaged config.
func LoadSettings(paths platform.Paths) Settings {
	settings := DefaultSettings()
	if legacy, ok := legacySettings(paths); ok {
		settings = legacy
	}
	text, ok := platform.ReadBounded(paths.Config, maxConfigBytes)
	if !ok {
		return settings
	}
	if err := settings.decode(text); err != nil {
		if legacy, ok := legacySettings(paths); ok {
			return legacy
		}
		return DefaultSettings()
	}
	// Older configs kept the live-only shortcut switch under showShortcuts;
	// keep that choice as the editor's keystrokesEnabled default until it is
	// written.
	var keys map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &keys) == nil {
		if _, ok := keys["keystrokesEnabled"]; !ok && settings.ShowShortcuts {
			settings.KeystrokesEnabled = true
		}
	}
	return settings
}

func SaveSettings(paths platform.Paths, settings Settings) error {
	if err := os.MkdirAll(paths.ConfigDir, 0o700); err != nil {
		return err
	}
	settings.DefaultsVersion = CurrentSettingsDefaultsVersion
	body, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return platform.WriteAtomic(paths.Config, string(body))
}

// ApplySettings overlays a JSON object onto the stored settings. Unknown keys
// in either document are kept.
func ApplySettings(paths platform.Paths, patch map[string]any) (Settings, error) {
	base, err := json.Marshal(LoadSettings(paths))
	if err != nil {
		return Settings{}, err
	}
	var document map[string]any
	if err := json.Unmarshal(base, &document); err != nil {
		return Settings{}, err
	}
	for key, value := range patch {
		document[key] = value
	}
	merged, err := json.Marshal(document)
	if err != nil {
		return Settings{}, err
	}
	settings := DefaultSettings()
	if err := settings.decode(merged); err != nil {
		return Settings{}, err
	}
	return settings, nil
}

// lockSettings serializes a settings read-modify-write between this engine and
// the editor, which takes the same advisory lock on `<settings>.lock`.
func lockSettings(paths platform.Paths) (func(), error) {
	if err := os.MkdirAll(paths.ConfigDir, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(paths.Config+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX); err != nil {
		_ = file.Close()
		return nil, err
	}
	return func() {
		_ = unix.Flock(int(file.Fd()), unix.LOCK_UN)
		_ = file.Close()
	}, nil
}

// UpdateSettings merges a patch and writes the result under the settings lock,
// preserving every key the patch does not name.
func UpdateSettings(paths platform.Paths, patch map[string]any) (Settings, error) {
	unlock, err := lockSettings(paths)
	if err != nil {
		return Settings{}, err
	}
	defer unlock()
	settings, err := ApplySettings(paths, patch)
	if err != nil {
		return Settings{}, err
	}
	if err := SaveSettings(paths, settings); err != nil {
		return Settings{}, err
	}
	return settings, nil
}

// SetSettingsKey stores one key as a JSON value, keeping the rest of the file.
func SetSettingsKey(paths platform.Paths, key string, value any) error {
	_, err := UpdateSettings(paths, map[string]any{key: value})
	return err
}

// ClearOutputDirIf clears outputDir only while it still equals expected. The
// comparison and write happen under the shared settings lock against the
// current document, so a concurrent panel or editor change is preserved.
func ClearOutputDirIf(paths platform.Paths, expected string) (bool, error) {
	if expected == "" {
		return false, nil
	}
	unlock, err := lockSettings(paths)
	if err != nil {
		return false, err
	}
	defer unlock()
	settings := LoadSettings(paths)
	if settings.OutputDir != expected {
		return false, nil
	}
	settings.OutputDir = ""
	if err := SaveSettings(paths, settings); err != nil {
		return false, err
	}
	return true, nil
}

// decode unmarshals a settings document over the defaults. Scalar values the
// shell may have written as text are coerced to the field's type first, so a
// hand-edited file keeps working.
func (s *Settings) decode(data []byte) error {
	coerced, err := coerceSettings(data)
	if err != nil {
		return err
	}
	storedVersion := 0
	var raw map[string]json.RawMessage
	if json.Unmarshal(coerced, &raw) == nil {
		if value, ok := raw["defaultsVersion"]; ok {
			_ = json.Unmarshal(value, &storedVersion)
		}
	}
	type plain Settings
	if err := json.Unmarshal(coerced, (*plain)(s)); err != nil {
		return err
	}
	// Version 1 made 1080p the default; 0x0 was the old default (Native), so
	// only an untouched file moves to the new cap. A choice made since carries
	// defaultsVersion 1 and stays as the user set it.
	if storedVersion < 1 && s.Resolution == "0x0" {
		s.Resolution = DefaultResolution
	}
	// Version 3 turns off hiding the idle pointer by default; 1500 was the
	// previous default.
	if storedVersion < 3 && s.CursorHideIdleMs == 1500 {
		s.CursorHideIdleMs = -1
	}
	// Version 4 opens the editor after a take. Off was the old default, so an
	// untouched file moves. A choice made since carries defaultsVersion 4.
	if storedVersion < 4 && !s.OpenEditor {
		s.OpenEditor = true
	}
	s.DefaultsVersion = CurrentSettingsDefaultsVersion
	s.Extra = platform.UnknownFields(data, Settings{})
	return nil
}

// MarshalJSON merges the settings' unknown fields back in.
func (s Settings) MarshalJSON() ([]byte, error) {
	type plain Settings
	return platform.MarshalExtra(plain(s), s.Extra)
}

// UnmarshalJSON reads a settings document over the defaults.
func (s *Settings) UnmarshalJSON(data []byte) error {
	*s = DefaultSettings()
	return s.decode(data)
}

// RecordingsDir is the configured recordings folder.
func (s Settings) RecordingsDir() string {
	return platform.ResolveOutputDir(s.OutputDir)
}

// NotificationsOn reports whether the user asked for desktop notifications.
func (s Settings) NotificationsOn() bool {
	return s.Notifications
}

// ManualZoomMax is the manual zoom ceiling, clamped to the 1.1x–4x scale.
func (s Settings) ManualZoomMax() float64 {
	if s.ZoomMax < 1.1 {
		return 1.1
	}
	if s.ZoomMax > 4 {
		return 4
	}
	return s.ZoomMax
}

// EffectiveDesktopDevice is the desktop-audio source, defaulting to the
// monitor source.
func (s Settings) EffectiveDesktopDevice() string {
	if s.DesktopDevice == "" {
		return "default_output"
	}
	return s.DesktopDevice
}

// EffectiveMicrophoneDevice is the microphone source, defaulting to the
// default input.
func (s Settings) EffectiveMicrophoneDevice() string {
	if s.MicrophoneDevice == "" {
		return "default_input"
	}
	return s.MicrophoneDevice
}

// ReplayLengthSeconds is the rolling window the buffer keeps. The panel stores
// a preset word or "custom"; the custom value is clamped to the range
// gpu-screen-recorder accepts while staying useful for a desktop buffer.
func (s Settings) ReplayLengthSeconds() int64 {
	switch strings.ToLower(strings.TrimSpace(s.ReplayLength)) {
	case "15":
		return 15
	case "60":
		return 60
	case "120":
		return 120
	case "300":
		return 300
	case "custom":
		return clampReplaySeconds(s.ReplaySeconds)
	default:
		return 30
	}
}

// clampReplaySeconds keeps a hand-edited custom value inside the range Reel
// advertises. gpu-screen-recorder itself accepts 2–86400 seconds.
func clampReplaySeconds(seconds int64) int64 {
	if seconds < 2 {
		return 2
	}
	if seconds > 3600 {
		return 3600
	}
	return seconds
}

// ReplayStorageValue is the buffer's storage backend.
func (s Settings) ReplayStorageValue() string {
	if strings.ToLower(strings.TrimSpace(s.ReplayStorage)) == "disk" {
		return "disk"
	}
	return "ram"
}

// RecordingFrames is the take frame rate the rest of the engine records at.
// The panel only offers 30, 60, and 120; a hand-edited value outside that set
// falls back to the default rather than reaching an encoder.
func (s Settings) RecordingFrames() int64 {
	switch s.FPS {
	case 30, 60, 120:
		return s.FPS
	default:
		return 60
	}
}

// ReplayFrames is the buffer's resolved frame rate. Zero is the default and
// follows the recording frame rate; the rolling buffer is not a separate
// capture, so it should not diverge from the user's choice unless they pin it.
// An unsupported value is an error rather than a silent rewrite of the user's
// setting.
func (s Settings) ReplayFrames() (int64, error) {
	switch s.ReplayFPS {
	case 0:
		return s.RecordingFrames(), nil
	case 30, 60, 120:
		return s.ReplayFPS, nil
	default:
		return 0, fmt.Errorf(
			"Buffer frame rate %d is not supported; choose default, 30, 60, or 120 fps.",
			s.ReplayFPS,
		)
	}
}

// ReplayEnabled reports whether the buffer should be armed when Reel's service
// starts.
func (s Settings) ReplayEnabled() bool {
	return s.ReplayBuffer
}

// scalarKind is the JSON type a settings field expects.
type scalarKind int

const (
	kindString scalarKind = iota
	kindBool
	kindInt
	kindFloat
)

// settingsKinds keeps the tolerant decoding table in one place. It only needs
// the keys whose JSON type a shell or hand edit may spell as text.
var settingsKinds = map[string]scalarKind{
	"desktopAudio":                 kindBool,
	"shellSettingsMigrated":        kindBool,
	"microphoneAudio":              kindBool,
	"cursor":                       kindBool,
	"notifications":                kindBool,
	"manualZoom":                   kindBool,
	"showShortcuts":                kindBool,
	"countdown":                    kindInt,
	"fps":                          kindInt,
	"panStep":                      kindInt,
	"zoomMax":                      kindFloat,
	"quality":                      kindString,
	"exportQuality":                kindString,
	"codec":                        kindString,
	"resolution":                   kindString,
	"outputDir":                    kindString,
	"filenamePrefix":               kindString,
	"webcam":                       kindString,
	"webcamDevice":                 kindString,
	"webcamHeight":                 kindInt,
	"webcamRotation":               kindInt,
	"webcamFlipHorizontal":         kindBool,
	"webcamShape":                  kindString,
	"webcamRadius":                 kindFloat,
	"openEditor":                   kindBool,
	"desktopDevice":                kindString,
	"microphoneDevice":             kindString,
	"manualZoomMode":               kindString,
	"zoomFollow":                   kindBool,
	"cursorSize":                   kindFloat,
	"cursorStyle":                  kindString,
	"cursorSmoothing":              kindBool,
	"cursorSpringMass":             kindFloat,
	"cursorSpringStiffness":        kindFloat,
	"cursorSpringDamping":          kindFloat,
	"cursorClickShrink":            kindFloat,
	"cursorHideIdleMs":             kindInt,
	"cursorRingColor":              kindString,
	"cursorClickSound":             kindString,
	"cursorRotateOnXMovementRatio": kindFloat,
	"keystrokesEnabled":            kindBool,
	"keystrokesPosition":           kindString,
	"keystrokesSize":               kindFloat,
	"keystrokesHoldMs":             kindInt,
	"replayBuffer":                 kindBool,
	"replayLength":                 kindString,
	"replaySeconds":                kindInt,
	"replayStorage":                kindString,
	"replayFps":                    kindInt,
}

// coerceSettings rewrites scalar values the shell may have written as text into
// the type the field expects.
func coerceSettings(data []byte) ([]byte, error) {
	var document map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	for key, kind := range settingsKinds {
		raw, ok := document[key]
		if !ok {
			continue
		}
		if coerced, ok := coerceScalar(raw, kind); ok {
			document[key] = coerced
		}
	}
	return json.Marshal(document)
}

func coerceScalar(raw json.RawMessage, kind scalarKind) (json.RawMessage, bool) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	switch kind {
	case kindBool:
		if on, ok := platform.ParseSwitch(value); ok {
			return json.RawMessage(strconv.FormatBool(on)), true
		}
	case kindInt:
		if number, ok := platform.ParseNumber(value); ok {
			return json.RawMessage(strconv.FormatInt(int64(number), 10)), true
		}
	case kindFloat:
		if number, ok := platform.ParseNumber(value); ok {
			return json.RawMessage(strconv.FormatFloat(number, 'f', -1, 64)), true
		}
	case kindString:
		switch typed := value.(type) {
		case string:
			return raw, true
		case bool:
			return json.RawMessage(strconv.Quote(strconv.FormatBool(typed))), true
		case json.Number:
			return json.RawMessage(strconv.Quote(typed.String())), true
		}
	}
	return nil, false
}
