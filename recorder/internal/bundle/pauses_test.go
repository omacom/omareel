package bundle

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/omacom/reel/internal/platform"
)

func TestShiftPauseTimeCompactsPausedIntervals(t *testing.T) {
	pauses := []PauseSpan{
		{StartUS: 5_000_000, EndUS: 6_000_000},
		{StartUS: 1_000_000, EndUS: 3_000_000},
	}
	// Duplicate/overlap input is merged by normalizePauses.
	pauses = normalizePauses(append(pauses, PauseSpan{StartUS: 2_000_000, EndUS: 2_500_000}))
	cases := []struct {
		in      int64
		want    int64
		inPause bool
	}{
		{500_000, 500_000, false},
		{1_000_000, 1_000_000, false},
		{2_000_000, 1_000_000, true},
		{3_000_000, 1_000_000, false},
		{4_000_000, 2_000_000, false},
		{5_500_000, 3_000_000, true},
		{6_000_000, 3_000_000, false},
	}
	for _, test := range cases {
		got, inPause := shiftPauseTime(test.in, pauses)
		if got != test.want || inPause != test.inPause {
			t.Errorf("shiftPauseTime(%d) = (%d, %t), want (%d, %t)",
				test.in, got, inPause, test.want, test.inPause)
		}
	}
}

func TestFinalizeRemovesCameraPreRollAndPauses(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "take.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	makeVideo := func(path, color string, seconds int) {
		t.Helper()
		command := exec.Command("ffmpeg", "-y", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c="+color+":s=64x64:d="+strconv.Itoa(seconds)+":r=30",
			"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", path)
		if output, err := command.CombinedOutput(); err != nil {
			t.Skipf("cannot build the %s fixture: %v %s", color, err, output)
		}
	}
	source := filepath.Join(dir, "screen.capture.mp4")
	makeVideo(source, "black", 2)
	camera := filepath.Join(dir, "camera.mp4")
	makeVideo(camera, "blue", 4)
	if err := os.WriteFile(camera+".ts", []byte(
		"monotonic_microsec\trealtime_microsec\n1000000\t11000000\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	metaBody, err := json.Marshal(cameraMeta{
		Device:          "/dev/video0",
		RequestedHeight: 1080,
		Width:           64,
		Height:          64,
		FPS:             30,
		FirstFrameUS:    1_000_000,
		Backend:         "ffmpeg-pipe",
		Shape:           "round",
		Radius:          16,
		Size:            0.25,
		Position:        "bottom-right",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "camera.meta.json"), metaBody, 0o600); err != nil {
		t.Fatal(err)
	}

	spec := Spec{
		Dir:          dir,
		Source:       source,
		Pauses:       []PauseSpan{{StartUS: 3_500_000, EndUS: 4_000_000}},
		Capture:      Capture{Mode: "monitor", Monitor: "DP-1", Width: 64, Height: 64, Scale: 1, FrameWidth: 64, FrameHeight: 64, FPS: 30, Backend: "gsr"},
		StartedUS:    3_000_000,
		StoppedUS:    5_000_000,
		FirstFrameUS: 3_000_000,
	}
	if err := Finalize(context.Background(), spec); err != nil {
		t.Fatal(err)
	}

	// Camera started 2 s before the screen; its 4 s capture also carries a
	// 0.5 s pause during the take, leaving 1.5 s aligned with the screen.
	duration := platform.DurationOf(camera)
	if duration < 1.35 || duration > 1.65 {
		t.Fatalf("trimmed camera duration = %.3fs, want about 1.5s", duration)
	}
	if first, ok := readFirstFrame(camera + ".ts"); !ok || first != 3_000_000 {
		t.Fatalf("camera marker = (%d, %t), want 3000000", first, ok)
	}
	metaAfter, ok := readCameraMeta(dir)
	if !ok || metaAfter.FirstFrameUS != 3_000_000 {
		t.Fatalf("camera meta = (%+v, %t), want first frame 3000000", metaAfter, ok)
	}
	captureBody, err := os.ReadFile(filepath.Join(dir, "capture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var capture captureJSON
	if err := json.Unmarshal(captureBody, &capture); err != nil {
		t.Fatal(err)
	}
	if capture.FirstFrameUS != 3_000_000 || capture.Camera == nil || capture.Camera.FirstFrameUS != 3_000_000 {
		t.Fatalf("capture first frame = %d, camera = %+v; want both 3000000", capture.FirstFrameUS, capture.Camera)
	}
}

func TestFinalizeRemovesCameraTailAfterStop(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "take.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	makeVideo := func(path, color string, seconds int) {
		t.Helper()
		command := exec.Command("ffmpeg", "-y", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c="+color+":s=64x64:d="+strconv.Itoa(seconds)+":r=30",
			"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", path)
		if output, err := command.CombinedOutput(); err != nil {
			t.Skipf("cannot build the %s fixture: %v %s", color, err, output)
		}
	}
	source := filepath.Join(dir, "screen.capture.mp4")
	makeVideo(source, "black", 2)
	camera := filepath.Join(dir, "camera.mp4")
	// The camera keeps recording two seconds after the user pressed Stop.
	makeVideo(camera, "blue", 4)
	if err := os.WriteFile(camera+".ts", []byte(
		"monotonic_microsec\trealtime_microsec\n1000000\t11000000\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	metaBody, err := json.Marshal(cameraMeta{
		Device:          "/dev/video0",
		RequestedHeight: 1080,
		Width:           64,
		Height:          64,
		FPS:             30,
		FirstFrameUS:    1_000_000,
		Backend:         "ffmpeg-pipe",
		Shape:           "round",
		Radius:          16,
		Size:            0.25,
		Position:        "bottom-right",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "camera.meta.json"), metaBody, 0o600); err != nil {
		t.Fatal(err)
	}
	spec := Spec{
		Dir:    dir,
		Source: source,
		Capture: Capture{
			Mode:        "monitor",
			Monitor:     "DP-1",
			Width:       64,
			Height:      64,
			Scale:       1,
			FrameWidth:  64,
			FrameHeight: 64,
			FPS:         30,
			Backend:     "gsr",
		},
		StartedUS:    1_000_000,
		StoppedUS:    3_000_000,
		FirstFrameUS: 1_000_000,
	}
	if err := Finalize(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	duration := platform.DurationOf(camera)
	if duration < 1.8 || duration > 2.2 {
		t.Fatalf("trimmed camera duration = %.3fs, want about 2s (camera started at 1s, stopped at 3s)", duration)
	}
	if first, ok := readFirstFrame(camera + ".ts"); !ok || first != 1_000_000 {
		t.Fatalf("camera marker = (%d, %t), want 1000000", first, ok)
	}
	metaAfter, ok := readCameraMeta(dir)
	if !ok || metaAfter.FirstFrameUS != 1_000_000 {
		t.Fatalf("camera meta = (%+v, %t), want first frame 1000000", metaAfter, ok)
	}
}

func TestFinalizeRemovesPausesFromInputsAndCamera(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "take.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "screen.capture.mp4")
	command := exec.Command("ffmpeg", "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=black:s=64x64:d=2:r=30",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", source)
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("cannot build the screen fixture: %v %s", err, output)
	}
	camera := filepath.Join(dir, "camera.mp4")
	command = exec.Command("ffmpeg", "-y", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=blue:s=64x64:d=2:r=30",
		"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", camera)
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("cannot build the camera fixture: %v %s", err, output)
	}
	telemetry := filepath.Join(root, "telemetry.jsonl")
	lines := []string{
		`{"v":1,"type":"start","t":0,"t0_ns":1000000000,"fps":60,"capture":{"kind":"monitor","target":"monitor:DP-1","monitor":"DP-1","x":0,"y":0,"width":64,"height":64,"scale":1}}`,
		`{"v":1,"type":"move","t":0.25,"x":10,"y":10}`,
		`{"v":1,"type":"move","t":1.0,"x":20,"y":20}`,
		`{"v":1,"type":"button","t":1.0,"button":"left","state":"down","x":20,"y":20}`,
		`{"v":1,"type":"button","t":1.0,"button":"right","state":"down","x":20,"y":20}`,
		`{"v":1,"type":"button","t":1.75,"button":"right","state":"up","x":30,"y":30}`,
		`{"v":1,"type":"button","t":1.75,"button":"left","state":"down","x":30,"y":30}`,
		`{"v":1,"type":"scroll","t":1.0,"x":20,"y":20,"delta":-1}`,
		`{"v":1,"type":"stop","t":2.0,"reason":"stopped"}`,
	}
	if err := os.WriteFile(telemetry, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(root, "keys.jsonl")
	keyBody := `{"type":"key","t_us":1250000,"state":"down","code":30,"name":"KEY_A"}` + "\n" +
		`{"type":"key","t_us":2000000,"state":"down","code":31,"name":"KEY_S"}` + "\n" +
		`{"type":"key","t_us":2750000,"state":"up","code":30}` + "\n"
	if err := os.WriteFile(keys, []byte(keyBody), 0o600); err != nil {
		t.Fatal(err)
	}
	zoom := filepath.Join(root, "session.zoom.jsonl")
	zoomBody := `{"t_us":1000000,"zoom":1,"x":0,"y":0}` + "\n" +
		`{"t_us":1600000,"zoom":2,"x":32,"y":32}` + "\n" +
		`{"t_us":2750000,"zoom":1,"x":32,"y":32}` + "\n"
	if err := os.WriteFile(zoom, []byte(zoomBody), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := Spec{
		Dir:          dir,
		Source:       source,
		Telemetry:    telemetry,
		Keys:         keys,
		Zoom:         zoom,
		EditableZoom: true,
		Pauses:       []PauseSpan{{StartUS: 1_500_000, EndUS: 2_500_000}},
		Capture: Capture{
			Mode: "monitor", Monitor: "DP-1", Width: 64, Height: 64, Scale: 1,
			FrameWidth: 64, FrameHeight: 64, FPS: 30, Backend: "gsr",
		},
		Camera:       &Camera{FirstFrameUS: 1_000_000, FPS: 30, Width: 64, Height: 64},
		StartedUS:    1_000_000,
		StoppedUS:    3_000_000,
		FirstFrameUS: 1_000_000,
	}
	if err := Finalize(context.Background(), spec); err != nil {
		t.Fatal(err)
	}

	inputBody, err := os.ReadFile(filepath.Join(dir, "input.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(inputBody)), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if len(events) != 5 {
		t.Fatalf("input events = %v, want five compacted events", events)
	}
	for _, event := range events {
		timestamp := int64(event["t"].(float64))
		if timestamp >= 2_000_000 {
			t.Fatalf("paused event was not shifted back: %v", event)
		}
		if event["k"] == "d" && timestamp == 1_500_000 {
			t.Fatalf("click during pause was kept: %v", event)
		}
	}
	foundShiftedMove := false
	for _, event := range events {
		if event["k"] == "m" && int64(event["t"].(float64)) == 1_500_000 && event["x"].(float64) == 20 {
			foundShiftedMove = true
		}
		if event["b"] == "right" {
			t.Fatalf("release of a paused press was kept: %v", event)
		}
	}
	if !foundShiftedMove {
		t.Fatalf("paused move did not collapse onto the pause boundary: %v", events)
	}

	projectBody, err := os.ReadFile(filepath.Join(dir, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		Zooms []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
		} `json:"zooms"`
	}
	if err := json.Unmarshal(projectBody, &project); err != nil {
		t.Fatal(err)
	}
	if len(project.Zooms) != 1 || project.Zooms[0].Start != 0.5 || project.Zooms[0].End != 0.75 {
		t.Fatalf("manual zoom after pause = %+v, want 0.5..0.75", project.Zooms)
	}

	cameraDuration := platform.DurationOf(camera)
	if cameraDuration < 0.8 || cameraDuration > 1.2 {
		t.Fatalf("trimmed camera duration = %.3fs, want about 1s", cameraDuration)
	}
}
