package telemetry

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/omacom/reel/internal/process"
)

func testFlatSpace() CaptureSpace {
	space := testMonitorSpace()
	space.scale = 1
	space.sourceWidth = 2560
	space.sourceHeight = 1440
	return space
}

func newTestTelemetryWriter(t *testing.T) (*telemetryWriter, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.telemetry.jsonl")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return &telemetryWriter{file: file, t0: time.Now(), t0ns: 1}, path
}

func testInputEvent(kind, code uint16, value int32) inputEvent {
	return inputEvent{Type: kind, Code: code, Value: value}
}

func applyTestEvents(
	t *testing.T,
	writer *telemetryWriter,
	space CaptureSpace,
	tracker *pointerTracker,
	tap *tapState,
	caps pointerCaps,
	tapsEnabled bool,
	cursor func() (float64, float64, bool),
	zoom func() float64,
	input *pendingInput,
	events []inputEvent,
) {
	t.Helper()
	sampler := newPointerSampler(cursor, 0)
	for _, event := range events {
		handleInputEvent(event, &space, tracker, tap, caps, tapsEnabled, writer, sampler, zoom, input)
	}
}

func mouseCaps() pointerCaps {
	return pointerCaps{relative: true}
}

func touchpadCaps() pointerCaps {
	return pointerCaps{absolute: true, touch: true}
}

func noCursor() (float64, float64, bool) {
	return 0, 0, false
}

func fixedCursor(x, y float64) func() (float64, float64, bool) {
	return func() (float64, float64, bool) { return x, y, true }
}

func oneZoom() float64 { return 1 }

func TestCursorVisibilityTrackerWritesOnlyChanges(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	var tracker cursorVisibilityTracker
	tracker.poll(writer, false, false)
	tracker.poll(writer, true, true)
	tracker.poll(writer, true, true)
	tracker.poll(writer, false, false)
	tracker.poll(writer, false, true)
	tracker.poll(writer, true, true)

	lines := readTelemetryLines(t, path)
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3: %#v", len(lines), lines)
	}
	for index, want := range []bool{true, false, true} {
		if lines[index]["type"] != "cursor" || lines[index]["visible"] != want || lines[index]["version"] != float64(2) {
			t.Errorf("line %d = %#v, want cursor visible=%t", index, lines[index], want)
		}
	}
}

func TestCursorVisibilityHidesOutsideCapture(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	var tracker cursorVisibilityTracker
	tracker.poll(writer, true, true)
	tracker.setInside(writer, false)
	tracker.setInside(writer, false)
	tracker.setInside(writer, true)
	tracker.poll(writer, false, true)
	tracker.setInside(writer, false)
	tracker.setInside(writer, true)

	lines := readTelemetryLines(t, path)
	if len(lines) != 4 {
		t.Fatalf("got %d visibility lines, want 4: %#v", len(lines), lines)
	}
	for index, want := range []bool{true, false, true, false} {
		if lines[index]["type"] != "cursor" || lines[index]["visible"] != want {
			t.Errorf("line %d = %#v, want cursor visible=%t", index, lines[index], want)
		}
	}
}

func TestOutsidePointerHidesCursorAndLogsNoMove(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(100, 200)
	cursorX := 2500.0
	sampler := newPointerSampler(func() (float64, float64, bool) { return cursorX, 700, true }, moveSampleInterval)
	var visibility cursorVisibilityTracker
	visibility.setInside(writer, true)
	input := pendingInput{visibility: &visibility}

	flush := func(x float64) {
		cursorX = x
		input.moved = true
		input.dx = 1
		input.flushMove(tracker, &space, sampler, writer, true)
	}
	flush(2500)
	flush(3000)
	flush(2500)

	lines := readTelemetryLines(t, path)
	if len(lines) != 5 {
		t.Fatalf("got %d lines, want cursor/move/cursor/cursor/move: %#v", len(lines), lines)
	}
	if lines[0]["type"] != "cursor" || lines[0]["visible"] != true ||
		lines[1]["type"] != "move" || lines[1]["x"] != 2500.0 ||
		lines[2]["type"] != "cursor" || lines[2]["visible"] != false ||
		lines[3]["type"] != "cursor" || lines[3]["visible"] != true ||
		lines[4]["type"] != "move" || lines[4]["x"] != 2500.0 {
		t.Fatalf("outside pointer lines = %#v", lines)
	}
}

func TestRecorderHiddenCursorKeepsSyntheticPointerVisible(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	marker := filepath.Join(t.TempDir(), "cursor-invisible")
	if err := os.WriteFile(marker, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")

	var tracker cursorVisibilityTracker
	pollCursorVisibility(marker, &tracker, writer)
	pollCursorVisibility(marker, &tracker, writer)
	lines := readTelemetryLines(t, path)
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want one visible timeline event: %#v", len(lines), lines)
	}
	if lines[0]["type"] != "cursor" || lines[0]["visible"] != true || lines[0]["version"] != float64(2) {
		t.Errorf("visibility event = %#v, want visible cursor", lines[0])
	}

	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	pollCursorVisibility(marker, &tracker, writer)
	if lines := readTelemetryLines(t, path); len(lines) != 1 {
		t.Errorf("poll without the marker changed an unavailable timeline: %#v", lines)
	}
}

func TestRecorderHideKeepsClientCursorPresenceSeparate(t *testing.T) {
	cases := []struct {
		name    string
		status  process.CursorVisibility
		hidden  bool
		visible bool
	}{
		{"normal visible", process.CursorVisibility{Visible: true}, false, true},
		{"normal game hidden", process.CursorVisibility{Visible: false, Surface: false, SurfaceKnown: true}, false, false},
		{"recorder hidden, client surface", process.CursorVisibility{Visible: false, Surface: true, SurfaceKnown: true}, true, true},
		{"recorder hidden, game surface", process.CursorVisibility{Visible: false, Surface: false, SurfaceKnown: true}, true, false},
		{"recorder hidden, older plugin reply", process.CursorVisibility{Visible: false}, true, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := cursorVisibleWithRecorderHide(test.status, test.hidden); got != test.visible {
				t.Errorf("cursorVisibleWithRecorderHide(%+v, %t) = %t, want %t", test.status, test.hidden, got, test.visible)
			}
		})
	}
}

func TestWheelReportBecomesNormalizedScrollLines(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(100, 200)
	input := pendingInput{}
	tap := tapState{}

	applyTestEvents(t, writer, space, tracker, &tap, mouseCaps(), true, noCursor, oneZoom, &input, []inputEvent{
		testInputEvent(evRel, relWheelHi, 120),
		testInputEvent(evSyn, synReport, 0),
		testInputEvent(evRel, relWheelHi, -240),
		testInputEvent(evSyn, synReport, 0),
	})

	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %#v", len(lines), lines)
	}
	if lines[0]["type"] != "scroll" || lines[0]["delta"] != 1.0 || lines[0]["x"] != 100.0 {
		t.Errorf("first scroll = %#v", lines[0])
	}
	if lines[1]["delta"] != -2.0 {
		t.Errorf("second scroll = %#v", lines[1])
	}
}

func TestRelativeMovementAndClickBecomeLines(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(100, 200)
	input := pendingInput{}
	tap := tapState{}

	applyTestEvents(t, writer, space, tracker, &tap, mouseCaps(), true, noCursor, oneZoom, &input, []inputEvent{
		testInputEvent(evRel, relX, 10),
		testInputEvent(evRel, relY, 5),
		testInputEvent(evSyn, synReport, 0),
		testInputEvent(evKey, btnLeft, 1),
	})

	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %#v", len(lines), lines)
	}
	if lines[0]["type"] != "move" || lines[0]["x"] != 110.0 || lines[0]["y"] != 205.0 {
		t.Errorf("move = %#v", lines[0])
	}
	if lines[1]["type"] != "button" || lines[1]["state"] != "down" ||
		lines[1]["x"] != 110.0 || lines[1]["y"] != 205.0 {
		t.Errorf("button = %#v", lines[1])
	}
}

func TestMovementSamplesAreRateLimited(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(100, 200)
	clock := time.Unix(0, 0)
	queries := 0
	sampler := newPointerSampler(func() (float64, float64, bool) {
		queries++
		return 300, 150, true
	}, moveSampleInterval)
	sampler.clock = func() time.Time { return clock }
	input := pendingInput{dx: 10, dy: 5, moved: true}

	input.flushMove(tracker, &space, sampler, writer, false)
	if queries != 1 || input.dx != 0 || input.dy != 0 || input.moved {
		t.Fatalf("first flush: queries=%d pending=(%v, %v, %t)", queries, input.dx, input.dy, input.moved)
	}

	clock = clock.Add(moveSampleInterval / 2)
	input.dx, input.dy, input.moved = 10, 5, true
	input.flushMove(tracker, &space, sampler, writer, false)
	if queries != 1 {
		t.Fatalf("mid-interval flush queried %d times, want 1", queries)
	}
	if input.dx != 10 || input.dy != 5 || !input.moved {
		t.Fatalf("throttled movement was dropped: pending=(%v, %v, %t)", input.dx, input.dy, input.moved)
	}

	clock = clock.Add(moveSampleInterval / 2)
	input.flushMove(tracker, &space, sampler, writer, false)
	if queries != 2 || input.dx != 0 || input.dy != 0 || input.moved {
		t.Fatalf("due flush: queries=%d pending=(%v, %v, %t)", queries, input.dx, input.dy, input.moved)
	}

	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("got %d move lines, want 2: %#v", len(lines), lines)
	}
	for index, line := range lines {
		if line["type"] != "move" || line["x"] != 300.0 || line["y"] != 150.0 {
			t.Errorf("line %d = %#v, want compositor move (300, 150)", index, line)
		}
	}
}

func TestQuickPointerReversalsStillTakeASample(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(100, 200)
	clock := time.Unix(0, 0)
	queries := 0
	sampler := newPointerSampler(func() (float64, float64, bool) {
		queries++
		return 300 + float64(queries), 150, true
	}, moveSampleInterval)
	sampler.clock = func() time.Time { return clock }
	input := pendingInput{}
	tap := tapState{}

	// First movement establishes the throttle interval.
	apply := func(events ...inputEvent) {
		for _, event := range events {
			handleInputEvent(event, &space, tracker, &tap, mouseCaps(), true, writer, sampler, oneZoom, &input)
		}
	}
	apply(testInputEvent(evRel, relX, 10), testInputEvent(evSyn, synReport, 0))

	// Within the interval an equal outward/inward pair cancels dx, but the
	// compositor can still have moved the pointer (for example at an edge).
	clock = clock.Add(moveSampleInterval / 2)
	apply(
		testInputEvent(evRel, relX, 10),
		testInputEvent(evRel, relX, -10),
		testInputEvent(evSyn, synReport, 0),
	)
	if queries != 1 || input.dx != 0 || !input.moved {
		t.Fatalf("mid-interval reversal: queries=%d pending=(%v, %v, %t)", queries, input.dx, input.dy, input.moved)
	}

	clock = clock.Add(moveSampleInterval / 2)
	input.flushMove(tracker, &space, sampler, writer, false)
	if queries != 2 || input.moved {
		t.Fatalf("due reversal: queries=%d moved=%t, want 2 and false", queries, input.moved)
	}
	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("got %d move lines, want 2: %#v", len(lines), lines)
	}
	if lines[1]["type"] != "move" || lines[1]["x"] != 302.0 || lines[1]["y"] != 150.0 {
		t.Errorf("reversal move = %#v, want compositor (302, 150)", lines[1])
	}
}

func TestFailedPointerQueryDoesNotRestoreOldCache(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(300, 150)
	clock := time.Unix(0, 0)
	calls := 0
	sampler := newPointerSampler(func() (float64, float64, bool) {
		calls++
		if calls == 1 {
			return 300, 150, true
		}
		return 0, 0, false
	}, moveSampleInterval)
	sampler.clock = func() time.Time { return clock }
	sampler.sample(true)
	clock = clock.Add(moveSampleInterval)
	input := pendingInput{}
	tap := tapState{}

	for _, event := range []inputEvent{
		testInputEvent(evRel, relX, 10),
		testInputEvent(evRel, relY, 5),
		testInputEvent(evRel, relWheel, 1),
		testInputEvent(evSyn, synReport, 0),
	} {
		handleInputEvent(event, &space, tracker, &tap, mouseCaps(), true, writer, sampler, oneZoom, &input)
	}

	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want move + scroll: %#v", len(lines), lines)
	}
	for index, line := range lines {
		if line["type"] != "move" && line["type"] != "scroll" {
			t.Fatalf("line %d type = %v, want move/scroll", index, line["type"])
		}
		if line["x"] != 310.0 || line["y"] != 155.0 {
			t.Errorf("line %d position = (%v, %v), want fallback (310, 155)", index, line["x"], line["y"])
		}
	}
	if x, y := tracker.position(); x != 310 || y != 155 {
		t.Errorf("tracker = (%v, %v), want fallback (310, 155)", x, y)
	}
}

func TestButtonForcesAFreshPointerSample(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(100, 200)
	clock := time.Unix(0, 0)
	calls := 0
	sampler := newPointerSampler(func() (float64, float64, bool) {
		calls++
		return 300 + float64(calls), 150, true
	}, moveSampleInterval)
	sampler.clock = func() time.Time { return clock }
	input := pendingInput{}
	tap := tapState{}

	sampler.sample(true)
	clock = clock.Add(time.Millisecond)
	handleInputEvent(testInputEvent(evRel, relX, 10), &space, tracker, &tap, mouseCaps(), true, writer, sampler, oneZoom, &input)
	handleInputEvent(testInputEvent(evSyn, synReport, 0), &space, tracker, &tap, mouseCaps(), true, writer, sampler, oneZoom, &input)
	handleInputEvent(testInputEvent(evKey, btnLeft, 1), &space, tracker, &tap, mouseCaps(), true, writer, sampler, oneZoom, &input)

	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want throttled move + click: %#v", len(lines), lines)
	}
	if lines[1]["type"] != "button" || lines[1]["state"] != "down" || lines[1]["x"] != 302.0 {
		t.Errorf("click = %#v, want fresh compositor position (302, 150)", lines[1])
	}
	if calls != 2 {
		t.Errorf("compositor queries = %d, want 2 (initial and clicked move)", calls)
	}
}

func TestCompositorPositionsDriveMoveClickAndScroll(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(100, 200)
	input := pendingInput{}
	tap := tapState{}

	applyTestEvents(t, writer, space, tracker, &tap, mouseCaps(), true, fixedCursor(300, 150), oneZoom, &input, []inputEvent{
		testInputEvent(evRel, relX, 10),
		testInputEvent(evRel, relY, 5),
		testInputEvent(evSyn, synReport, 0),
		testInputEvent(evKey, btnLeft, 1),
		testInputEvent(evKey, btnLeft, 0),
		testInputEvent(evRel, relWheel, 1),
		testInputEvent(evSyn, synReport, 0),
	})

	lines := readTelemetryLines(t, path)
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4: %#v", len(lines), lines)
	}
	wantTypes := []string{"move", "button", "button", "scroll"}
	for index, wantType := range wantTypes {
		if lines[index]["type"] != wantType {
			t.Errorf("line %d type = %v, want %s", index, lines[index]["type"], wantType)
		}
		if lines[index]["x"] != 300.0 || lines[index]["y"] != 150.0 {
			t.Errorf(
				"line %d position = (%v, %v), want compositor (300, 150)",
				index, lines[index]["x"], lines[index]["y"],
			)
		}
	}
	if x, y := tracker.position(); x != 300 || y != 150 {
		t.Errorf("tracker = (%v, %v), want resynced to compositor (300, 150)", x, y)
	}
}

func TestPressInsideReportsReleaseOutside(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	space.width, space.height = 640, 360
	space.sourceWidth, space.sourceHeight = 640, 360
	tracker := knownTracker(600, 300)
	input := pendingInput{}
	tap := tapState{}

	applyTestEvents(t, writer, space, tracker, &tap, mouseCaps(), true, noCursor, oneZoom, &input, []inputEvent{
		testInputEvent(evKey, btnLeft, 1),
		testInputEvent(evRel, relX, 200),
		testInputEvent(evSyn, synReport, 0),
		testInputEvent(evKey, btnLeft, 0),
	})

	var states []string
	for _, line := range readTelemetryLines(t, path) {
		if line["type"] == "button" {
			state, _ := line["state"].(string)
			states = append(states, state)
		}
	}
	if len(states) != 2 || states[0] != "down" || states[1] != "up" {
		t.Errorf("button states = %v, want [down up]", states)
	}
}

func TestClickOutsideCaptureIsNotRecorded(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	space.width, space.height = 640, 360
	space.sourceWidth, space.sourceHeight = 640, 360
	tracker := knownTracker(900, 500)
	input := pendingInput{}
	tap := tapState{}

	applyTestEvents(t, writer, space, tracker, &tap, mouseCaps(), true, noCursor, oneZoom, &input, []inputEvent{
		testInputEvent(evKey, btnLeft, 1),
		testInputEvent(evKey, btnLeft, 0),
	})

	if lines := readTelemetryLines(t, path); len(lines) != 0 {
		t.Errorf("outside click recorded: %#v", lines)
	}
}

func TestTouchpadTapBecomesALeftClickAtTheCursor(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(0, 0)
	input := pendingInput{}
	tap := tapState{}

	applyTestEvents(t, writer, space, tracker, &tap, touchpadCaps(), true, fixedCursor(640, 480), oneZoom, &input, []inputEvent{
		testInputEvent(evAbs, absX, 1200),
		testInputEvent(evAbs, absY, 800),
		testInputEvent(evKey, btnTouch, 1),
		testInputEvent(evSyn, synReport, 0),
		testInputEvent(evAbs, absX, 1201),
		testInputEvent(evKey, btnTouch, 0),
	})

	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("a tap is a press and a release, got %d: %#v", len(lines), lines)
	}
	if lines[0]["type"] != "button" || lines[0]["button"] != "left" ||
		lines[0]["state"] != "down" || lines[0]["x"] != 640.0 || lines[0]["y"] != 480.0 {
		t.Errorf("tap down = %#v", lines[0])
	}
	if lines[1]["state"] != "up" {
		t.Errorf("tap up = %#v", lines[1])
	}
}

func TestDragOrSecondFingerIsNotATap(t *testing.T) {
	cases := map[string][]inputEvent{
		"drag": {
			testInputEvent(evAbs, absX, 1200),
			testInputEvent(evAbs, absX, 1800),
		},
		"two fingers": {
			testInputEvent(evKey, btnToolTwo, 1),
		},
	}
	for name, middle := range cases {
		writer, path := newTestTelemetryWriter(t)
		space := testFlatSpace()
		tracker := knownTracker(0, 0)
		input := pendingInput{}
		tap := tapState{}
		events := []inputEvent{testInputEvent(evKey, btnTouch, 1)}
		events = append(events, middle...)
		events = append(events, testInputEvent(evKey, btnTouch, 0))

		applyTestEvents(t, writer, space, tracker, &tap, touchpadCaps(), true, fixedCursor(640, 480), oneZoom, &input, events)
		if lines := readTelemetryLines(t, path); len(lines) != 0 {
			t.Errorf("%s became a click: %#v", name, lines)
		}
	}
}

func TestPhysicalClickDoesNotAlsoEmitATap(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(0, 0)
	input := pendingInput{}
	tap := tapState{}

	applyTestEvents(t, writer, space, tracker, &tap, touchpadCaps(), true, fixedCursor(640, 480), oneZoom, &input, []inputEvent{
		testInputEvent(evKey, btnTouch, 1),
		testInputEvent(evKey, btnLeft, 1),
		testInputEvent(evKey, btnLeft, 0),
		testInputEvent(evKey, btnTouch, 0),
	})

	lines := readTelemetryLines(t, path)
	if len(lines) != 2 {
		t.Fatalf("press and release expected, got %d: %#v", len(lines), lines)
	}
	if lines[0]["state"] != "down" || lines[1]["state"] != "up" {
		t.Errorf("states = %#v %#v", lines[0], lines[1])
	}
}

func TestTapsStaySilentWhenTapToClickIsOff(t *testing.T) {
	writer, path := newTestTelemetryWriter(t)
	space := testFlatSpace()
	tracker := knownTracker(0, 0)
	input := pendingInput{}
	tap := tapState{}

	applyTestEvents(t, writer, space, tracker, &tap, touchpadCaps(), false, fixedCursor(640, 480), oneZoom, &input, []inputEvent{
		testInputEvent(evKey, btnTouch, 1),
		testInputEvent(evKey, btnTouch, 0),
	})
	if lines := readTelemetryLines(t, path); len(lines) != 0 {
		t.Errorf("tap recorded while tap-to-click is off: %#v", lines)
	}
}

func TestSocketCursorPositionQueriesCompositor(t *testing.T) {
	// Keep the socket path short: Linux limits Unix socket paths to ~108 bytes
	// and t.TempDir() includes the test name under the inherited TMPDIR.
	runtimeDir, err := os.MkdirTemp("/tmp", "reel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(runtimeDir) })
	signature := "test-signature"
	dir := filepath.Join(runtimeDir, "hypr", signature)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(dir, ".socket.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", signature)

	requests := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buffer := make([]byte, len("cursorpos"))
		n, _ := io.ReadFull(conn, buffer)
		requests <- string(buffer[:n])
		_, _ = conn.Write([]byte("640, 480\n"))
	}()

	x, y, ok := socketCursorPosition()
	if !ok || x != 640 || y != 480 {
		t.Fatalf("socketCursorPosition() = (%v, %v, %t), want (640, 480, true)", x, y, ok)
	}
	if got := <-requests; got != "cursorpos" {
		t.Errorf("request = %q, want cursorpos", got)
	}
}

func TestParseCursorPosition(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		wantX  float64
		wantY  float64
		wantOK bool
	}{
		{"pair", " 575, 414\n", 575, 414, true},
		{"negative coordinates", "-10, -20", -10, -20, true},
		{"missing separator", "575", 0, 0, false},
		{"bad x", "left, 414", 0, 0, false},
		{"not finite", "NaN, 414", 0, 0, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			x, y, ok := parseCursorPosition(test.raw)
			if x != test.wantX || y != test.wantY || ok != test.wantOK {
				t.Errorf(
					"parseCursorPosition(%q) = (%v, %v, %t), want (%v, %v, %t)",
					test.raw, x, y, ok, test.wantX, test.wantY, test.wantOK,
				)
			}
		})
	}
}

func TestSysfsCapabilityWordsKeepKernelOrder(t *testing.T) {
	root := t.TempDir()
	keyPath := filepath.Join(root, "key")
	relPath := filepath.Join(root, "rel")
	absPath := filepath.Join(root, "abs")

	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(keyPath, "ff0000 0 0 0 0\n")
	write(relPath, "1943\n")
	write(absPath, "0\n")

	keys, ok := readCapabilityBits(keyPath)
	if !ok {
		t.Fatal("cannot read key bits")
	}
	if !bitmapHas(keys, btnLeft) || bitmapHas(keys, btnTouch) {
		t.Errorf("mouse key bits = %v", keys)
	}
	relative, ok := readCapabilityBits(relPath)
	if !ok {
		t.Fatal("cannot read rel bits")
	}
	if !bitmapHas(relative, relX) || !bitmapHas(relative, relY) || !bitmapHas(relative, relWheel) {
		t.Errorf("rel bits = %v", relative)
	}
	absolute, ok := readCapabilityBits(absPath)
	if !ok {
		t.Fatal("cannot read abs bits")
	}
	if bitmapHas(absolute, absX) {
		t.Errorf("abs bits = %v", absolute)
	}

	write(keyPath, "e520 10000 0 0 0 0\n")
	write(absPath, "2e0800000000003\n")
	keys, _ = readCapabilityBits(keyPath)
	if !bitmapHas(keys, btnLeft) || !bitmapHas(keys, btnTouch) {
		t.Errorf("touchpad key bits = %v", keys)
	}
	absolute, _ = readCapabilityBits(absPath)
	if !bitmapHas(absolute, absX) || !bitmapHas(absolute, absY) ||
		!bitmapHas(absolute, absMTPosX) || !bitmapHas(absolute, absMTPosY) {
		t.Errorf("touchpad abs bits = %v", absolute)
	}

	write(keyPath, "0\n")
	keys, _ = readCapabilityBits(keyPath)
	if bitmapHas(keys, btnLeft) {
		t.Errorf("empty key bits = %v", keys)
	}
}
