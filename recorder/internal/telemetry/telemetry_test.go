package telemetry

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omacom/reel/internal/platform"
)

func testMonitorSpace() CaptureSpace {
	return CaptureSpace{
		kind:         "monitor",
		target:       "monitor:DP-1",
		monitor:      "DP-1",
		x:            0,
		y:            0,
		sourceWidth:  2560,
		sourceHeight: 1440,
		width:        2560,
		height:       1440,
		scale:        1.5,
		transform:    0,
	}
}

func TestSecondsRoundsToMicrosecondsAndNeverGoesNegative(t *testing.T) {
	cases := []struct {
		raw  float64
		want float64
	}{
		{-1, 0},
		{math.NaN(), 0},
		{0.0000004, 0},
		{1.2345678, 1.234568},
		{10, 10},
		{0.1 + 0.2, 0.3},
	}
	for _, test := range cases {
		if got := seconds(test.raw); got != test.want {
			t.Errorf("seconds(%v) = %v, want %v", test.raw, got, test.want)
		}
	}
}

func TestRoundPx(t *testing.T) {
	cases := []struct {
		raw  float64
		want float64
	}{
		{1.2345, 1.23},
		{1.235, 1.24},
		{-1.235, -1.24},
		{math.Inf(1), 0},
		{0, 0},
	}
	for _, test := range cases {
		if got := roundPx(test.raw); got != test.want {
			t.Errorf("roundPx(%v) = %v, want %v", test.raw, got, test.want)
		}
	}
}

func TestParseCaptureResolution(t *testing.T) {
	cases := []struct {
		raw           string
		width, height uint32
		ok            bool
	}{
		{"0x0", 0, 0, false},
		{"", 0, 0, false},
		{"1920x1080", 1920, 1080, true},
		{" 1280 x 720 ", 1280, 720, true},
		{"nonsense", 0, 0, false},
		{"0x1080", 0, 0, false},
		{"-1x10", 0, 0, false},
	}
	for _, test := range cases {
		width, height, ok := parseCaptureResolution(test.raw)
		if width != test.width || height != test.height || ok != test.ok {
			t.Errorf("parseCaptureResolution(%q) = (%d, %d, %t), want (%d, %d, %t)",
				test.raw, width, height, ok, test.width, test.height, test.ok)
		}
	}
}

func TestClassifySourceError(t *testing.T) {
	cases := []struct {
		name             string
		permissionDenied bool
		candidates       int
		openedAny        bool
		want             SourceError
	}{
		{"permission denied wins", true, 2, true, SourceErrorInputGroup},
		{"no candidates", false, 0, false, SourceErrorNoDevice},
		{"opened but not a pointer", false, 2, true, SourceErrorNoDevice},
		{"candidates all failed", false, 2, false, SourceErrorOpenFailed},
	}
	for _, test := range cases {
		if got := classifySourceError(test.permissionDenied, test.candidates, test.openedAny); got != test.want {
			t.Errorf("%s: got %q, want %q", test.name, got, test.want)
		}
	}
}

func TestSourceErrorCodesAndHints(t *testing.T) {
	expected := map[SourceError]string{
		SourceErrorInputGroup:        "input-group",
		SourceErrorNoDevice:          "no-device",
		SourceErrorOpenFailed:        "open-failed",
		SourceErrorNoMonitor:         "no-monitor",
		SourceErrorUnsupportedTarget: "unsupported-target",
	}
	for code, want := range expected {
		if got := code.Code(); got != want {
			t.Errorf("code() = %q, want %q", got, want)
		}
	}
	if hint, ok := SourceErrorInputGroup.Hint(); !ok || !strings.Contains(hint, "input group") {
		t.Errorf("input-group hint = %q, %t", hint, ok)
	}
	if _, ok := SourceErrorNoDevice.Hint(); ok {
		t.Error("no-device unexpectedly has a hint")
	}
}

func TestCaptureSpaceMapping(t *testing.T) {
	monitor := testMonitorSpace()
	region := testMonitorSpace()
	region.kind = "region"
	region.x = 100
	region.y = 50
	region.sourceWidth = 1200
	region.sourceHeight = 900
	region.width = 1200
	region.height = 900

	capped := testMonitorSpace()
	capped.width = 1920
	capped.height = 1080

	offset := testMonitorSpace()
	offset.x = 1920
	offset.scale = 1

	transformed := testMonitorSpace()
	transformed.transform = 1
	transformed.sourceWidth = 1440
	transformed.sourceHeight = 2560
	transformed.width = 1440
	transformed.height = 2560

	cases := []struct {
		name   string
		space  CaptureSpace
		lx, ly float64
		x, y   float64
	}{
		{"known monitor", monitor, 853.33, 480, 1280, 720},
		{"region", region, 500, 350, 600, 450},
		{"resolution cap", capped, 853.33, 480, 960, 540},
		{"offset monitor", offset, 2000, 300, 80, 300},
		{"transformed monitor", transformed, 100, 200, 150, 300},
		{"no source", CaptureSpace{}, 100, 200, 0, 0},
	}
	for _, test := range cases {
		x, y := test.space.toCapture(test.lx, test.ly)
		if math.Abs(x-test.x) > 2 || math.Abs(y-test.y) > 2 {
			t.Errorf("%s: toCapture = (%v, %v), want (%v, %v)", test.name, x, y, test.x, test.y)
		}
	}
}

func TestCaptureSpaceWithResolutionUsesTheBackendFrameSize(t *testing.T) {
	native := testMonitorSpace()
	native.scale = 1
	native.width, native.height = 2560, 1440

	gpu := native.WithResolution("1920x1080")
	if gpu.width != 1920 || gpu.height != 1080 {
		t.Fatalf("GPU frame = %dx%d, want 1920x1080", gpu.width, gpu.height)
	}
	if x, y := gpu.toCapture(1280, 720); x != 960 || y != 540 {
		t.Fatalf("GPU centre = (%v, %v), want (960, 540)", x, y)
	}
	cpu := native.WithResolution("0x0")
	if cpu.width != 2560 || cpu.height != 1440 {
		t.Fatalf("CPU frame = %dx%d, want 2560x1440", cpu.width, cpu.height)
	}
	if x, y := cpu.toCapture(1280, 720); x != 1280 || y != 720 {
		t.Fatalf("CPU centre = (%v, %v), want (1280, 720)", x, y)
	}

	region := testMonitorSpace()
	region.kind = "region"
	region.x, region.y = 100, 50
	region.sourceWidth, region.sourceHeight = 1200, 900
	nativeRegion := region.WithResolution("")
	if x, y := nativeRegion.toCapture(500, 350); x != 600 || y != 450 {
		t.Fatalf("native region centre = (%v, %v), want (600, 450)", x, y)
	}
	cappedRegion := region.WithResolution("1920x1080")
	if cappedRegion.width != 1440 || cappedRegion.height != 1080 {
		t.Fatalf("capped 4:3 region frame = %dx%d, want 1440x1080", cappedRegion.width, cappedRegion.height)
	}
	if x, y := cappedRegion.toCapture(500, 350); x != 720 || y != 540 {
		t.Fatalf("capped region centre = (%v, %v), want (720, 540)", x, y)
	}
}

func TestCaptureSpaceRefreshTracksAMovingPortalWindow(t *testing.T) {
	source := PortalSource{
		Monitor: "DP-1", X: 100, Y: 50,
		SourceWidth: 800, SourceHeight: 600, Scale: 2,
	}
	space, code := ResolvePortalCaptureSpace(source, "1920x1080")
	if code != "" {
		t.Fatalf("resolve portal = %s", code.Code())
	}
	if space.width != 1440 || space.height != 1080 {
		t.Fatalf("portal frame = %dx%d, want 1440x1080", space.width, space.height)
	}
	space.SetPortalSource(func() (PortalSource, bool) {
		return source, true
	})
	if x, y := space.toCapture(300, 200); x != 720 || y != 540 {
		t.Fatalf("initial pointer = (%v, %v), want (720, 540)", x, y)
	}
	source.X += 200
	if x, y := space.toCapture(500, 200); x != 720 || y != 540 {
		t.Fatalf("moved-window pointer = (%v, %v), want (720, 540)", x, y)
	}
}

func TestResolvePortalCaptureSpaceMapsAScaledSource(t *testing.T) {
	space, code := ResolvePortalCaptureSpace(PortalSource{
		Monitor:      "DP-2",
		X:            1920,
		Y:            100,
		SourceWidth:  3840,
		SourceHeight: 2160,
		Scale:        2,
	}, "1920x1080")
	if code != "" {
		t.Fatalf("resolve portal = %s", code.Code())
	}
	if space.kind != "portal" || space.target != "portal" || space.monitor != "DP-2" ||
		space.width != 1920 || space.height != 1080 || space.scale != 2 {
		t.Fatalf("portal space = %+v", space)
	}
	if x, y := space.toCapture(2880, 640); x != 960 || y != 540 {
		t.Errorf("portal centre = (%v, %v), want (960, 540)", x, y)
	}
	if x, y := space.toCapture(3840, 1180); x != 1920 || y != 1080 {
		t.Errorf("portal right/bottom = (%v, %v), want (1920, 1080)", x, y)
	}
	if _, code := ResolvePortalCaptureSpace(PortalSource{SourceWidth: 100, SourceHeight: 100, Scale: 0}, ""); code != SourceErrorUnsupportedTarget {
		t.Errorf("invalid portal scale = %q, want unsupported-target", code.Code())
	}
}

func TestCaptureSpaceCentersAResizedPortalWindow(t *testing.T) {
	source := PortalSource{
		Monitor: "DP-1", X: 0, Y: 0,
		SourceWidth: 1440, SourceHeight: 1080, Scale: 1,
	}
	space, code := ResolvePortalCaptureSpace(source, "1920x1080")
	if code != "" {
		t.Fatalf("resolve portal = %s", code.Code())
	}
	if space.width != 1440 || space.height != 1080 {
		t.Fatalf("portal frame = %dx%d, want 1440x1080", space.width, space.height)
	}
	space.SetPortalSource(func() (PortalSource, bool) {
		return PortalSource{
			Monitor: "DP-1", X: 240, Y: 0,
			SourceWidth: 960, SourceHeight: 1080, Scale: 1,
		}, true
	})
	if x, y := space.toCapture(480, 540); x != 480 || y != 540 {
		t.Fatalf("centred resize pointer = (%v, %v), want (480, 540)", x, y)
	}
	bounds := space.bounds()
	if bounds.X != 240 || bounds.Y != 0 || bounds.Width != 960 || bounds.Height != 1080 {
		t.Fatalf("centred resize bounds = %+v, want 240,0 960x1080", bounds)
	}
	// A pointer in the newly letterboxed area must leave through the side it
	// crossed, not jump to a corner or map into the frame.
	if x, y := space.toCapture(200, 540); x >= 0 || y != 540 {
		t.Fatalf("left letterbox pointer = (%v, %v), want negative x at y 540", x, y)
	}
	if x, y := space.toCapture(1400, 540); x <= 1440 || y != 540 {
		t.Fatalf("right letterbox pointer = (%v, %v), want outside right x at y 540", x, y)
	}
	if x, y := space.toCapture(720, -20); x != 720 || y >= 0 {
		t.Fatalf("upper letterbox pointer = (%v, %v), want x 720 with negative y", x, y)
	}
	// Without letterboxing, outside coordinates keep their real distance.
	plain := testFlatSpace()
	if x, y := plain.toCapture(2600, 100); x != 2600 || y != 100 {
		t.Fatalf("plain right exit = (%v, %v), want (2600, 100)", x, y)
	}
}

func TestTelemetryLinesMatchTheContract(t *testing.T) {
	space := testMonitorSpace()
	start := startValue(&space, 60, "evdev", "", 123456789)
	if start["v"] != 1 || start["type"] != "start" || start["t"] != 0.0 {
		t.Errorf("start header = %#v", start)
	}
	if start["t0_ns"] != uint64(123456789) || start["clock"] != "CLOCK_MONOTONIC" {
		t.Errorf("start clock = %#v", start)
	}
	if start["fps"] != int64(60) || start["source"] != "evdev" || start["error"] != nil {
		t.Errorf("start source = %#v", start)
	}
	capture, ok := start["capture"].(map[string]any)
	if !ok || capture["kind"] != "monitor" || capture["target"] != "monitor:DP-1" ||
		capture["source_width"] != 2560.0 || capture["source_height"] != 1440.0 ||
		capture["width"] != uint32(2560) || capture["height"] != uint32(1440) ||
		capture["scale"] != 1.5 || capture["transform"] != int64(0) {
		t.Errorf("start capture = %#v", start["capture"])
	}

	move := moveValue(1.2345678, 100.5, 200.25)
	if move["type"] != "move" || move["t"] != 1.234568 || move["x"] != 100.5 || move["y"] != 200.25 {
		t.Errorf("move = %#v", move)
	}

	zoom := 2.0
	button := buttonValue(1.5, "left", "down", 100.5, 200.25, &zoom)
	if button["type"] != "button" || button["button"] != "left" || button["state"] != "down" || button["zoom"] != 2.0 {
		t.Errorf("button = %#v", button)
	}
	plain := buttonValue(1.5, "left", "up", 100.5, 200.25, nil)
	if _, exists := plain["zoom"]; exists {
		t.Errorf("release unexpectedly carries zoom: %#v", plain)
	}

	sync := syncValue(2, 100, 200, "hyprctl", 1.5)
	if sync["type"] != "sync" || sync["source"] != "hyprctl" || sync["zoom"] != 1.5 {
		t.Errorf("sync = %#v", sync)
	}

	stop := stopValue(10, "stopped", "")
	if stop["type"] != "stop" || stop["reason"] != "stopped" || stop["error"] != nil {
		t.Errorf("stop = %#v", stop)
	}
	failed := stopValue(10, "error", SourceErrorInputGroup)
	if failed["error"] != "input-group" {
		t.Errorf("failed stop = %#v", failed)
	}

	video := videoStartValue(-1)
	if video["type"] != "video" || video["offset"] != 0.0 {
		t.Errorf("video = %#v", video)
	}

	cursor := cursorValue(1.2345678, false)
	if cursor["type"] != "cursor" || cursor["t"] != 1.234568 || cursor["visible"] != false || cursor["version"] != 2 {
		t.Errorf("cursor = %#v", cursor)
	}
}

func TestUnsupportedCaptureSpaceIsWellFormed(t *testing.T) {
	space := UnsupportedCaptureSpace("portal", "portal", "")
	value := startValue(&space, 60, "none", SourceErrorUnsupportedTarget, 1)
	capture := value["capture"].(map[string]any)
	if capture["kind"] != "portal" || capture["width"] != uint32(0) || capture["scale"] != 1.0 {
		t.Errorf("capture = %#v", capture)
	}
	if value["error"] != "unsupported-target" {
		t.Errorf("error = %#v", value["error"])
	}
}

func TestPreparedFailureWritesStartThenStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.telemetry.jsonl")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	prepared := &PreparedTelemetry{file: file}
	space := testMonitorSpace()
	prepared.RecordFailure(space, 60, SourceErrorInputGroup)

	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}
	if lines[0]["type"] != "start" || lines[0]["source"] != "none" || lines[0]["error"] != "input-group" {
		t.Errorf("start = %#v", lines[0])
	}
	if lines[1]["type"] != "stop" || lines[1]["reason"] != "error" {
		t.Errorf("stop = %#v", lines[1])
	}
}

func TestPersistTelemetryCopiesBesideTheTake(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.SessionTelemetry, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	take := filepath.Join(videos, "reel-1.mp4")
	legacy := platform.LegacyTelemetryPath(take)
	if err := os.WriteFile(legacy, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	saved, err := PersistTelemetry(paths, take, paths.SessionTelemetry)
	if err != nil {
		t.Fatalf("persist: %v", err)
	}
	want := filepath.Join(videos, ".reel", "reel-1.telemetry.jsonl")
	if saved != want {
		t.Errorf("saved at %q, want %q", saved, want)
	}
	if _, err := os.Stat(saved); err != nil {
		t.Errorf("saved telemetry missing: %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Error("legacy sidecar was not cleaned up")
	}
	if _, err := os.Stat(paths.SessionTelemetry); err != nil {
		t.Error("the runtime copy should stay for debugging")
	}

	if _, err := PersistTelemetry(paths, take, filepath.Join(root, "missing.jsonl")); err == nil ||
		!strings.Contains(err.Error(), "no telemetry was recorded") {
		t.Errorf("missing source error = %v", err)
	}
}

func TestClearTelemetryRemovesTheRuntimeFile(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	if err := os.WriteFile(paths.SessionTelemetry, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ClearTelemetry(paths)
	if _, err := os.Stat(paths.SessionTelemetry); !os.IsNotExist(err) {
		t.Error("runtime telemetry was not removed")
	}
}

func TestRecordingZoomMirror(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zoom-factor")
	if got := readTelemetryZoom(path); got != 1 {
		t.Errorf("missing zoom = %v, want 1", got)
	}
	writeTelemetryZoom(path, 2.5)
	if got := readTelemetryZoom(path); got != 2.5 {
		t.Errorf("zoom = %v, want 2.5", got)
	}
	writeTelemetryZoom(path, 9)
	if got := readTelemetryZoom(path); got != 4 {
		t.Errorf("clamped zoom = %v, want 4", got)
	}
	writeTelemetryZoom(path, math.NaN())
	if got := readTelemetryZoom(path); got != 1 {
		t.Errorf("NaN zoom = %v, want 1", got)
	}
}

func readTelemetryLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var lines []map[string]any
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("parse %q: %v", line, err)
		}
		lines = append(lines, record)
	}
	return lines
}
