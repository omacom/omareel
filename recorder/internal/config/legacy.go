package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/omacom/reel/internal/platform"
)

// legacyOmareelSettingsFile describes the settings files written before the
// recorder and editor were merged. The panel only needs the capture-side keys;
// the editor's Rust side reads outputDir from the same files.
type legacyOmareelSettingsFile struct {
	SystemAudio              *bool           `json:"systemAudio"`
	DesktopAudio             *bool           `json:"desktopAudio"`
	Microphone               *bool           `json:"microphone"`
	MicrophoneAudio          *bool           `json:"microphoneAudio"`
	MicrophoneDevice         *string         `json:"microphoneDevice"`
	DesktopDevice            *string         `json:"desktopDevice"`
	Countdown                *int64          `json:"countdown"`
	CountdownBeforeRecording *bool           `json:"countdownBeforeRecording"`
	FPS                      *int64          `json:"fps"`
	OutputDir                *string         `json:"outputDir"`
	FilenamePrefix           *string         `json:"filenamePrefix"`
	Webcam                   json.RawMessage `json:"webcam"`
}

type legacyOmareelWebcam struct {
	Enabled        *bool    `json:"enabled"`
	Device         *string  `json:"device"`
	CaptureHeight  *int64   `json:"captureHeight"`
	Rotation       *int64   `json:"rotation"`
	FlipHorizontal *bool    `json:"flipHorizontal"`
	Mirror         *bool    `json:"mirror"`
	Shape          *string  `json:"shape"`
	Radius         *float64 `json:"radius"`
}

// legacySettings reads omareel/settings.json or omarecord/settings.json as a
// fallback for the panel's settings when omarchy/reel.json has no value for a
// key. The newest legacy file wins. It returns ok=false when neither file has
// a readable JSON object.
func legacySettings(paths platform.Paths) (Settings, bool) {
	configHome := filepath.Dir(paths.ConfigDir)
	candidates := []string{
		filepath.Join(configHome, "omareel", "settings.json"),
		filepath.Join(configHome, "omarecord", "settings.json"),
	}
	for _, path := range candidates {
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var legacy legacyOmareelSettingsFile
		if json.Unmarshal(body, &legacy) != nil {
			continue
		}
		return settingsFromLegacy(legacy), true
	}
	return Settings{}, false
}

func settingsFromLegacy(legacy legacyOmareelSettingsFile) Settings {
	settings := DefaultSettings()
	if legacy.SystemAudio != nil {
		settings.DesktopAudio = *legacy.SystemAudio
	}
	if legacy.DesktopAudio != nil {
		settings.DesktopAudio = *legacy.DesktopAudio
	}
	if legacy.Microphone != nil {
		settings.MicrophoneAudio = *legacy.Microphone
	}
	if legacy.MicrophoneAudio != nil {
		settings.MicrophoneAudio = *legacy.MicrophoneAudio
	}
	if legacy.MicrophoneDevice != nil {
		settings.MicrophoneDevice = *legacy.MicrophoneDevice
	}
	if legacy.DesktopDevice != nil {
		settings.DesktopDevice = *legacy.DesktopDevice
	}
	if legacy.Countdown != nil {
		settings.Countdown = clampCountdown(*legacy.Countdown)
	} else if legacy.CountdownBeforeRecording != nil {
		if *legacy.CountdownBeforeRecording {
			settings.Countdown = 3
		} else {
			settings.Countdown = 0
		}
	}
	if legacy.FPS != nil && (*legacy.FPS == 30 || *legacy.FPS == 60 || *legacy.FPS == 120) {
		settings.FPS = *legacy.FPS
	}
	if legacy.OutputDir != nil {
		settings.OutputDir = *legacy.OutputDir
	}
	if legacy.FilenamePrefix != nil {
		settings.FilenamePrefix = *legacy.FilenamePrefix
	}
	if len(legacy.Webcam) == 0 || string(legacy.Webcam) == "null" {
		return settings
	}
	var asText string
	if json.Unmarshal(legacy.Webcam, &asText) == nil {
		settings.Webcam = normalizeLegacyWebcam(asText)
		return settings
	}
	var webcam legacyOmareelWebcam
	if json.Unmarshal(legacy.Webcam, &webcam) != nil {
		return settings
	}
	if webcam.Enabled != nil {
		if *webcam.Enabled {
			settings.Webcam = "medium"
		} else {
			settings.Webcam = "off"
		}
	}
	if webcam.Device != nil {
		settings.WebcamDevice = *webcam.Device
	}
	if webcam.CaptureHeight != nil && (*webcam.CaptureHeight == 720 || *webcam.CaptureHeight == 1080) {
		settings.WebcamHeight = *webcam.CaptureHeight
	}
	if webcam.Rotation != nil {
		switch *webcam.Rotation {
		case 0, 90, 180, 270:
			settings.WebcamRotation = *webcam.Rotation
		}
	}
	if webcam.FlipHorizontal != nil {
		settings.WebcamFlip = *webcam.FlipHorizontal
	} else if webcam.Mirror != nil {
		settings.WebcamFlip = *webcam.Mirror
	}
	if webcam.Shape != nil && *webcam.Shape != "" {
		settings.WebcamShape = *webcam.Shape
	}
	if webcam.Radius != nil && *webcam.Radius >= 0 && *webcam.Radius <= 64 {
		settings.WebcamRadius = *webcam.Radius
	}
	return settings
}

func normalizeLegacyWebcam(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on", "true", "yes", "1":
		return "medium"
	case "small", "medium", "large":
		return strings.ToLower(strings.TrimSpace(value))
	default:
		return "off"
	}
}

func clampCountdown(seconds int64) int64 {
	if seconds < 0 {
		return 0
	}
	if seconds > 60 {
		return 60
	}
	return seconds
}
