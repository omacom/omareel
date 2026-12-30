package bundle

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// ReadCapture reads the start record of a session telemetry file and turns it
// into the geometry the bundle needs. A missing or unreadable file gives a
// zero Capture.
func ReadCapture(telemetryPath string) Capture {
	text, err := os.ReadFile(telemetryPath)
	if err != nil {
		return Capture{}
	}
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry telemetryLine
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry.Type != "start" || entry.Capture == nil {
			continue
		}
		source := entry.Capture
		result := Capture{
			Mode:        source.Kind,
			Monitor:     source.Monitor,
			Target:      source.Target,
			X:           source.X,
			Y:           source.Y,
			Scale:       source.Scale,
			FrameWidth:  int(source.Width),
			FrameHeight: int(source.Height),
			FPS:         entry.FPS,
		}
		if result.Scale <= 0 {
			result.Scale = 1
		}
		if width, height, x, y, ok := parseRegion(source.Target); ok {
			result.X, result.Y = x, y
			result.Width, result.Height = width, height
			result.GeometryKnown = true
		} else if source.SourceWidth > 0 && source.SourceHeight > 0 && result.Scale > 0 {
			result.Width = source.SourceWidth / result.Scale
			result.Height = source.SourceHeight / result.Scale
			result.GeometryKnown = true
		} else if result.FrameWidth > 0 && result.FrameHeight > 0 {
			result.Width = float64(result.FrameWidth) / result.Scale
			result.Height = float64(result.FrameHeight) / result.Scale
			result.GeometryKnown = true
		}
		return result
	}
	return Capture{}
}

// parseRegion reads the logical rectangle from a `region:WxH+X+Y` target.
func parseRegion(target string) (width, height, x, y float64, ok bool) {
	body, found := strings.CutPrefix(target, "region:")
	if !found {
		return 0, 0, 0, 0, false
	}
	size, offset, found := strings.Cut(body, "+")
	if !found {
		return 0, 0, 0, 0, false
	}
	widthText, heightText, found := strings.Cut(size, "x")
	if !found {
		return 0, 0, 0, 0, false
	}
	xText, yText, found := strings.Cut(offset, "+")
	if !found {
		return 0, 0, 0, 0, false
	}
	parse := func(value string) (float64, bool) {
		number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		return number, err == nil
	}
	width, ok = parse(widthText)
	if !ok {
		return 0, 0, 0, 0, false
	}
	height, ok = parse(heightText)
	if !ok {
		return 0, 0, 0, 0, false
	}
	x, ok = parse(xText)
	if !ok {
		return 0, 0, 0, 0, false
	}
	y, ok = parse(yText)
	return width, height, x, y, ok
}

// ProbeSize reads the encoded video size when telemetry has no dimensions.
func ProbeSize(screen string) (int, int) {
	out, err := platform.RunStdoutWithin(20*time.Second, "ffprobe",
		"-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=width,height", "-of", "csv=p=0", screen,
	)
	if err != nil {
		return 0, 0
	}
	fields := strings.FieldsFunc(out, func(r rune) bool {
		return r == ',' || r == 'x' || r == ' ' || r == '\n'
	})
	if len(fields) < 2 {
		return 0, 0
	}
	width, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0
	}
	height, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0
	}
	return width, height
}
