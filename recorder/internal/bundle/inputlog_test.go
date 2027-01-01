package bundle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Manual zoom uses the attached rigid camera: the point under the pointer is
// pinned to the crop centre, and the input log stays in the same video-pixel
// coordinates. The bundle still tells the editor its source is already zoomed.
func TestInputLogKeepsManualZoomPointsOnScreen(t *testing.T) {
	root := t.TempDir()
	telemetry := filepath.Join(root, "telemetry.jsonl")
	body := strings.Join([]string{
		`{"v":1,"type":"start","t":0,"t0_ns":1000000000,"fps":60,"capture":{"kind":"monitor","target":"monitor:DP-1","monitor":"DP-1","x":0,"y":0,"width":100,"height":100,"scale":1}}`,
		`{"v":1,"type":"sync","t":0.1,"x":25,"y":25,"source":"hyprctl","zoom":2}`,
		`{"v":1,"type":"move","t":0.2,"x":25,"y":25}`,
		`{"v":1,"type":"sync","t":0.3,"x":75,"y":75,"source":"hyprctl","zoom":1}`,
		`{"v":1,"type":"move","t":0.4,"x":75,"y":75}`,
		`{"v":1,"type":"stop","t":0.5,"reason":"stopped"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(telemetry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "input.jsonl")
	baked, err := writeInputLog(target, telemetry, "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !baked {
		t.Fatal("a take recorded at 2x must report manual_zoom")
	}
	text, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	if len(lines) != 4 {
		t.Fatalf("input lines = %d, want 4: %q", len(lines), text)
	}
	points := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		points = append(points, event)
	}
	// The pointer keeps its screen position while the camera zooms around it.
	if x, y := points[0]["x"], points[0]["y"]; x != 25.0 || y != 25.0 {
		t.Errorf("zoomed point = (%v,%v), want (25,25)", x, y)
	}
	if x, y := points[1]["x"], points[1]["y"]; x != 25.0 || y != 25.0 {
		t.Errorf("zoomed move = (%v,%v), want (25,25)", x, y)
	}
	// Back at 1x the same desktop point stays where it was.
	if x, y := points[2]["x"], points[2]["y"]; x != 75.0 || y != 75.0 {
		t.Errorf("unzoomed point = (%v,%v), want (75,75)", x, y)
	}
	if x, y := points[3]["x"], points[3]["y"]; x != 75.0 || y != 75.0 {
		t.Errorf("unzoomed move = (%v,%v), want (75,75)", x, y)
	}
}

func TestInputLogKeepsManualZoomPointsForRegionTakes(t *testing.T) {
	root := t.TempDir()
	telemetry := filepath.Join(root, "telemetry.jsonl")
	body := strings.Join([]string{
		`{"v":1,"type":"start","t":0,"t0_ns":1000000000,"fps":60,"capture":{"kind":"region","target":"region:100x100+10+20","x":10,"y":20,"width":100,"height":100,"scale":1}}`,
		`{"v":1,"type":"sync","t":0.1,"x":25,"y":25,"source":"hyprctl","zoom":2}`,
		`{"v":1,"type":"move","t":0.2,"x":25,"y":25}`,
	}, "\n") + "\n"
	if err := os.WriteFile(telemetry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "input.jsonl")
	if _, err := writeInputLog(target, telemetry, "", 0, nil); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	if len(lines) != 2 {
		t.Fatalf("input lines = %d, want 2: %q", len(lines), text)
	}
	var event map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &event); err != nil {
		t.Fatal(err)
	}
	// The loose region camera also keeps the pointer at its screen position.
	if event["x"] != 25.0 || event["y"] != 25.0 {
		t.Errorf("zoomed region point = (%v,%v), want (25,25)", event["x"], event["y"])
	}
}

func TestInputLogCarriesCursorVisibilityFromFirstFrame(t *testing.T) {
	root := t.TempDir()
	telemetry := filepath.Join(root, "telemetry.jsonl")
	body := strings.Join([]string{
		`{"v":1,"type":"start","t":0,"t0_ns":1000000000,"fps":60,"capture":{"kind":"monitor","width":100,"height":100}}`,
		`{"v":1,"type":"cursor","t":0.55,"visible":false,"version":2}`,
		`{"v":1,"type":"move","t":0.6,"x":10,"y":20}`,
		`{"v":1,"type":"cursor","t":0.8,"visible":true,"version":2}`,
		`{"v":1,"type":"cursor","t":0.9,"visible":true,"version":2}`,
	}, "\n") + "\n"
	if err := os.WriteFile(telemetry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "input.jsonl")
	// First frame at 1_500_000 us; the first sample lands 50 ms later.
	if _, err := writeInputLog(target, telemetry, "", 1_500_000, nil); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	if len(lines) != 3 {
		t.Fatalf("input lines = %d, want 3: %q", len(lines), text)
	}
	events := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if events[0]["k"] != "v" || events[0]["t"] != 1500000.0 || events[0]["visible"] != false || events[0]["version"] != 2.0 {
		t.Errorf("anchored visibility = %#v", events[0])
	}
	if events[1]["k"] != "m" || events[1]["x"] != 10.0 || events[1]["y"] != 20.0 {
		t.Errorf("move = %#v", events[1])
	}
	if events[2]["k"] != "v" || events[2]["t"] != 1800000.0 || events[2]["visible"] != true || events[2]["version"] != 2.0 {
		t.Errorf("shown visibility = %#v", events[2])
	}
}

func TestInputLogWithoutCursorSamplesDoesNotWriteVisibility(t *testing.T) {
	root := t.TempDir()
	telemetry := filepath.Join(root, "telemetry.jsonl")
	body := `{"v":1,"type":"start","t":0,"t0_ns":1000000000,"fps":60,"capture":{"kind":"monitor","width":100,"height":100}}` + "\n" +
		`{"v":1,"type":"move","t":0.6,"x":10,"y":20}` + "\n"
	if err := os.WriteFile(telemetry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "input.jsonl")
	if _, err := writeInputLog(target, telemetry, "", 1_500_000, nil); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(text), `"k":"v"`) {
		t.Fatalf("unexpected visibility event: %q", text)
	}
}

func TestInputLogWithoutZoomLeavesPoints(t *testing.T) {
	root := t.TempDir()
	telemetry := filepath.Join(root, "telemetry.jsonl")
	body := `{"v":1,"type":"start","t":0,"t0_ns":1000000000,"fps":60,"capture":{"kind":"monitor","width":100,"height":100}}` + "\n" +
		`{"v":1,"type":"move","t":0.2,"x":25,"y":25}` + "\n"
	if err := os.WriteFile(telemetry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	baked, err := writeInputLog(filepath.Join(root, "input.jsonl"), telemetry, "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if baked {
		t.Fatal("a take recorded at 1x is not pre-zoomed")
	}
}
