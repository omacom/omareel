package process

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// ScreenCapture is one active compositor screencast source. X and Y are global
// logical coordinates; SourceWidth and SourceHeight are the physical capture
// size, and Scale converts logical coordinates into those pixels.
type ScreenCapture struct {
	ID           string  `json:"id"`
	Kind         string  `json:"kind"`
	Monitor      string  `json:"monitor"`
	X            float64 `json:"x"`
	Y            float64 `json:"y"`
	SourceWidth  float64 `json:"source_width"`
	SourceHeight float64 `json:"source_height"`
	Scale        float64 `json:"scale"`
}

type screenCaptureReply struct {
	Version  int             `json:"version"`
	Sessions []ScreenCapture `json:"sessions"`
}

func parseScreenCaptures(output string) ([]ScreenCapture, bool) {
	var reply screenCaptureReply
	if err := json.Unmarshal([]byte(output), &reply); err != nil || reply.Version != 1 {
		return nil, false
	}
	captures := make([]ScreenCapture, 0, len(reply.Sessions))
	for _, capture := range reply.Sessions {
		if capture.Kind == "" || capture.SourceWidth <= 0 || capture.SourceHeight <= 0 ||
			!platform.Finite(capture.X) || !platform.Finite(capture.Y) ||
			!platform.Finite(capture.SourceWidth) || !platform.Finite(capture.SourceHeight) ||
			!platform.Finite(capture.Scale) || capture.Scale <= 0 {
			continue
		}
		captures = append(captures, capture)
	}
	return captures, true
}

// ScreenCaptures reads the compositor's active screencast sources from the
// capture plugin. ok=false means the loaded plugin predates the query.
func ScreenCaptures() ([]ScreenCapture, bool) {
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return nil, false
	}
	// Pointer telemetry refreshes a moving window's rectangle at event rate.
	// Ask the compositor's command socket directly instead of spawning
	// hyprctl for each sample.
	if output, ok := hyprlandCommand("reel-exclude capture", 100*time.Millisecond); ok {
		if captures, ok := parseScreenCaptures(output); ok {
			return captures, true
		}
	}
	output, err := platform.RunStdoutWithin(300*time.Millisecond, "hyprctl", "reel-exclude", "capture")
	if err != nil {
		return nil, false
	}
	return parseScreenCaptures(output)
}

// ScreenCaptureByID reads one active source's current rectangle.
func ScreenCaptureByID(id string) (ScreenCapture, bool) {
	if id == "" {
		return ScreenCapture{}, false
	}
	captures, ok := ScreenCaptures()
	if !ok {
		return ScreenCapture{}, false
	}
	for _, capture := range captures {
		if capture.ID == id {
			return capture, true
		}
	}
	return ScreenCapture{}, false
}

func hyprlandCommand(command string, timeout time.Duration) (string, bool) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	signature := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if runtimeDir == "" || signature == "" {
		return "", false
	}
	path := filepath.Join(runtimeDir, "hypr", signature, ".socket.sock")
	conn, err := net.DialTimeout("unix", path, timeout)
	if err != nil {
		return "", false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write([]byte(command)); err != nil {
		return "", false
	}
	reply, err := io.ReadAll(conn)
	if err != nil {
		return "", false
	}
	return string(reply), true
}

// NewScreenCapture returns the active source that was not in the baseline
// snapshot. The portal picker creates its source after the encoder launches,
// so its ID is absent from the baseline.
func NewScreenCapture(before, after []ScreenCapture) (ScreenCapture, bool) {
	seen := make(map[string]bool, len(before))
	for _, capture := range before {
		if capture.ID != "" {
			seen[capture.ID] = true
		}
	}
	for _, capture := range after {
		if capture.ID == "" || !seen[capture.ID] {
			return capture, true
		}
	}
	return ScreenCapture{}, false
}
