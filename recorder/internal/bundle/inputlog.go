package bundle

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"sort"
	"strings"

	"github.com/omacom/reel/internal/platform"
)

// telemetryLine is the subset of Reel's session telemetry the bundle reader
// needs. Unknown fields are ignored.
type telemetryLine struct {
	Type    string        `json:"type"`
	T       float64       `json:"t"`
	T0NS    uint64        `json:"t0_ns"`
	X       float64       `json:"x"`
	Y       float64       `json:"y"`
	Zoom    float64       `json:"zoom"`
	Button  string        `json:"button"`
	State   string        `json:"state"`
	Delta   float64       `json:"delta"`
	Offset  float64       `json:"offset"`
	FPS     int64         `json:"fps"`
	Capture *captureSpace `json:"capture"`
	Visible *bool         `json:"visible"`
	Version int           `json:"version"`
}

type captureSpace struct {
	Kind         string  `json:"kind"`
	Target       string  `json:"target"`
	Monitor      string  `json:"monitor"`
	X            float64 `json:"x"`
	Y            float64 `json:"y"`
	SourceWidth  float64 `json:"source_width"`
	SourceHeight float64 `json:"source_height"`
	Width        uint32  `json:"width"`
	Height       uint32  `json:"height"`
	Scale        float64 `json:"scale"`
}

// keyLine is one keyboard event from the recorder's keyboard listener.
type keyLine struct {
	Type  string   `json:"type"`
	TUS   int64    `json:"t_us"`
	State string   `json:"state"`
	Code  int      `json:"code"`
	Name  string   `json:"name"`
	Label string   `json:"label"`
	Mods  []string `json:"mods"`
}

type inputEvent struct {
	t     int64
	value map[string]any
}

type visibilitySample struct {
	t       int64
	visible bool
}

// writeInputLog converts Reel's session telemetry and keyboard log into the
// editor's input.jsonl. Events are ordered by CLOCK_MONOTONIC microseconds and
// stay in capture pixels, which is the editor's coordinate space.
//
// Manual zoom magnifies the compositor, but the camera stays loose: the point
// under the pointer keeps its screen position, so input points stay in the same
// video-pixel space instead of being remapped. The result reports whether the
// source itself is zoomed, which tells the editor not to generate its own click
// zooms on top of it.
//
// firstFrameUS anchors the pointer-visibility timeline at the first captured
// frame, so a game that hides the pointer from the start never shows the
// synthetic cursor for the first frames.
func writeInputLog(target, telemetryPath, keysPath string, firstFrameUS int64, pauses []PauseSpan) (bool, error) {
	events := make([]inputEvent, 0, 1024)
	visibility := make([]visibilitySample, 0, 8)
	t0ns := uint64(0)
	bakedZoom := false

	if telemetryPath != "" && platform.IsRegularFile(telemetryPath) {
		text, err := os.ReadFile(telemetryPath)
		if err != nil {
			return false, err
		}
		entries := make([]telemetryLine, 0, 1024)
		for _, line := range strings.Split(string(text), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var entry telemetryLine
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				// A truncated tail is normal after a crash; keep what parses.
				continue
			}
			entries = append(entries, entry)
			if entry.Type == "start" && entry.T0NS > 0 {
				t0ns = entry.T0NS
			}
		}

		// Only sync and button-down lines carry the live zoom. Each pointer
		// event uses the last stamp at or before its time.
		type zoomSample struct {
			t    int64
			zoom float64
		}
		samples := make([]zoomSample, 0, len(entries)/4)
		for _, entry := range entries {
			if entry.Zoom >= 1 {
				t, _ := shiftPauseTime(rawTime(t0ns, entry.T), pauses)
				samples = append(samples, zoomSample{t: t, zoom: entry.Zoom})
				if entry.Zoom > 1.01 {
					bakedZoom = true
				}
			}
		}
		pressed := make(map[string]int)
		for _, entry := range entries {
			raw := rawTime(t0ns, entry.T)
			t, duringPause := shiftPauseTime(raw, pauses)
			switch entry.Type {
			case "move", "sync":
				events = append(events, inputEvent{t: t, value: map[string]any{
					"t": t, "k": "m", "x": roundPx(entry.X), "y": roundPx(entry.Y),
				}})
			case "button":
				button := buttonName(entry.Button)
				if entry.State == "down" {
					if duringPause {
						continue
					}
					pressed[button]++
					events = append(events, inputEvent{t: t, value: map[string]any{
						"t": t, "k": "d", "b": button,
						"x": roundPx(entry.X), "y": roundPx(entry.Y),
					}})
					continue
				}
				if entry.State != "up" {
					continue
				}
				if pressed[button] == 0 {
					// The press was dropped during a pause (or was outside
					// the capture); never attach its release to an older click.
					continue
				}
				pressed[button]--
				if duringPause {
					continue
				}
				events = append(events, inputEvent{t: t, value: map[string]any{
					"t": t, "k": "u", "b": button,
					"x": roundPx(entry.X), "y": roundPx(entry.Y),
				}})
			case "scroll":
				if duringPause {
					continue
				}
				events = append(events, inputEvent{t: t, value: map[string]any{
					"t": t, "k": "s", "dx": 0, "dy": -entry.Delta,
					"x": roundPx(entry.X), "y": roundPx(entry.Y),
				}})
			case "cursor":
				if entry.Visible == nil || entry.Version < 2 {
					continue
				}
				visibility = append(visibility, visibilitySample{t: t, visible: *entry.Visible})
			}
		}
		events = append(events, cursorVisibilityEvents(visibility, firstFrameUS)...)
	}

	if keysPath != "" && platform.IsRegularFile(keysPath) {
		text, err := os.ReadFile(keysPath)
		if err == nil {
			for _, line := range strings.Split(string(text), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				var entry keyLine
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					continue
				}
				t, duringPause := shiftPauseTime(entry.TUS, pauses)
				if duringPause {
					continue
				}
				switch entry.State {
				case "down":
					value := map[string]any{
						"t": t, "k": "kd", "code": entry.Code,
						"name": entry.Name,
					}
					if entry.Label != "" {
						value["label"] = entry.Label
					}
					if len(entry.Mods) > 0 {
						value["mods"] = entry.Mods
					}
					events = append(events, inputEvent{t: t, value: value})
				case "up":
					events = append(events, inputEvent{t: t, value: map[string]any{
						"t": t, "k": "ku", "code": entry.Code,
					}})
				}
			}
		}
	}

	sort.SliceStable(events, func(i, j int) bool { return events[i].t < events[j].t })

	var body bytes.Buffer
	for _, event := range events {
		line, err := json.Marshal(event.value)
		if err != nil {
			continue
		}
		body.Write(line)
		body.WriteByte('\n')
	}
	if err := platform.WriteAtomic(target, body.String()); err != nil {
		return bakedZoom, err
	}
	_ = os.Chmod(target, 0o600)
	return bakedZoom, nil
}

// cursorVisibilityEvents turns the recorder's visibility samples into
// input.jsonl `v` events. The state at the first captured frame is emitted
// first, and repeated states are folded away.
func cursorVisibilityEvents(samples []visibilitySample, firstFrameUS int64) []inputEvent {
	if len(samples) == 0 {
		return nil
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].t < samples[j].t })
	timeline := samples
	if firstFrameUS > 0 {
		initial := samples[0].visible
		for _, sample := range samples {
			if sample.t > firstFrameUS {
				break
			}
			initial = sample.visible
		}
		timeline = make([]visibilitySample, 0, len(samples)+1)
		timeline = append(timeline, visibilitySample{t: firstFrameUS, visible: initial})
		for _, sample := range samples {
			if sample.t > firstFrameUS {
				timeline = append(timeline, sample)
			}
		}
	}
	events := make([]inputEvent, 0, len(timeline))
	haveState := false
	visible := true
	for _, sample := range timeline {
		if haveState && sample.visible == visible {
			continue
		}
		haveState = true
		visible = sample.visible
		events = append(events, inputEvent{t: sample.t, value: map[string]any{
			"t": sample.t, "k": "v", "visible": sample.visible, "version": 2,
		}})
	}
	return events
}

// rawTime converts a telemetry event's take-relative seconds to the raw
// CLOCK_MONOTONIC microseconds the editor reads.
func rawTime(t0ns uint64, seconds float64) int64 {
	if t0ns == 0 {
		return int64(math.Round(seconds * 1_000_000))
	}
	return int64(t0ns/1000) + int64(math.Round(seconds*1_000_000))
}

func roundPx(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return math.Round(value*100) / 100
}

func buttonName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "left", "right", "middle":
		return strings.ToLower(strings.TrimSpace(name))
	case "":
		return "left"
	default:
		return name
	}
}
