package bundle

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFinalizeWritesEditorBundle(t *testing.T) {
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
		"-f", "lavfi", "-i", "color=c=black:s=64x64:d=0.2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", source)
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("cannot build the fixture video: %v %s", err, output)
	}

	telemetry := filepath.Join(root, "telemetry.jsonl")
	body := strings.Join([]string{
		`{"v":1,"type":"start","t":0,"t0_ns":1000000000,"fps":60,"capture":{"kind":"monitor","target":"monitor:DP-1","monitor":"DP-1","x":0,"y":0,"width":64,"height":64,"scale":1}}`,
		`{"v":1,"type":"move","t":0.6,"x":12.5,"y":7}`,
		`{"v":1,"type":"button","t":0.7,"button":"left","state":"down","x":12.5,"y":7}`,
		`{"v":1,"type":"button","t":0.75,"button":"left","state":"up","x":12.5,"y":7}`,
		`{"v":1,"type":"scroll","t":0.8,"x":12.5,"y":7,"delta":-1}`,
		`{"v":1,"type":"stop","t":1,"reason":"stopped"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(telemetry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	keys := filepath.Join(root, "keys.jsonl")
	keyBody := `{"type":"key","t_us":1600000,"state":"down","code":46,"name":"KEY_C","label":"C","mods":["ctrl"]}` + "\n" +
		`{"type":"key","t_us":1650000,"state":"up","code":46}` + "\n"
	if err := os.WriteFile(keys, []byte(keyBody), 0o600); err != nil {
		t.Fatal(err)
	}
	zoom := filepath.Join(root, "session.zoom.jsonl")
	zoomBody := strings.Join([]string{
		`{"t_us":1500000,"zoom":1,"x":0,"y":0}`,
		`{"t_us":1650000,"zoom":2,"x":32,"y":32}`,
		`{"t_us":1850000,"zoom":1,"x":32,"y":32}`,
	}, "\n") + "\n"
	if err := os.WriteFile(zoom, []byte(zoomBody), 0o600); err != nil {
		t.Fatal(err)
	}

	spec := Spec{
		Dir:             dir,
		Source:          source,
		Telemetry:       telemetry,
		Keys:            keys,
		Zoom:            zoom,
		EditableZoom:    true,
		ManualZoomRigid: true,
		Capture: Capture{
			Mode:          "monitor",
			Monitor:       "DP-1",
			X:             0,
			Y:             0,
			Width:         64,
			Height:        64,
			Scale:         1,
			FrameWidth:    64,
			FrameHeight:   64,
			FPS:           60,
			Backend:       "gsr",
			Quality:       "very_high",
			Resolution:    "2560x1440",
			ExportQuality: "studio",
		},
		Audio:        Audio{Desktop: true, Mic: false, Device: "default_input"},
		StartedUS:    1_000_000,
		StoppedUS:    2_000_000,
		FirstFrameUS: 1_500_000,
	}
	cursor := false
	spec.Cursor = &cursor
	if err := Finalize(context.Background(), spec); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"screen.mp4", "screen.mp4.ts", "capture.json", "input.jsonl", "project.json", "thumb.jpg"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was not written: %v", name, err)
		}
	}

	captureBody, err := os.ReadFile(filepath.Join(dir, "capture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var capture captureJSON
	if err := json.Unmarshal(captureBody, &capture); err != nil {
		t.Fatal(err)
	}
	if capture.FirstFrameUS != 1_500_000 {
		t.Errorf("first_frame_us = %d, want 1500000", capture.FirstFrameUS)
	}
	if capture.Width != 64 || capture.Height != 64 {
		t.Errorf("size = %dx%d", capture.Width, capture.Height)
	}
	if !capture.Audio.Desktop || capture.Audio.Mic {
		t.Errorf("audio = %+v", capture.Audio)
	}
	if capture.Backend != "gsr" || capture.Mode != "monitor" || capture.Monitor != "DP-1" {
		t.Errorf("capture = %+v", capture)
	}
	if capture.AutoZoom {
		t.Error("new bundles must not ask the editor for automatic click zooms")
	}
	if !capture.Raw {
		t.Error("new bundles must start raw: capture, manual zoom, and cursor only")
	}
	if !capture.ManualZoom {
		t.Error("manual_zoom = false, want the live zoom trace")
	}
	if capture.Quality != "very_high" || capture.Resolution != "2560x1440" || capture.ExportQuality != "studio" {
		t.Errorf("output preset = %q %q %q", capture.Quality, capture.Resolution, capture.ExportQuality)
	}
	if capture.Cursor == nil || *capture.Cursor {
		t.Errorf("capture.cursor = %v, want frozen false", capture.Cursor)
	}
	projectBody, err := os.ReadFile(filepath.Join(dir, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		ApplySharedStyle bool `json:"applySharedStyle"`
		ManualZoomRigid  bool `json:"manualZoomRigid"`
		Zooms            []struct {
			Baked  bool `json:"baked"`
			Manual bool `json:"manual"`
			Level  float64
		} `json:"zooms"`
		Export struct {
			FPS     int64  `json:"fps"`
			Height  int    `json:"height"`
			Quality string `json:"quality"`
		} `json:"export"`
	}
	if err := json.Unmarshal(projectBody, &project); err != nil {
		t.Fatal(err)
	}
	if !project.ApplySharedStyle {
		t.Error("the recorder project should apply the shared cursor defaults")
	}
	if !project.ManualZoomRigid {
		t.Error("the recorder project should use the rigid manual-zoom camera")
	}
	if project.Export.FPS != 60 || project.Export.Height != 1440 || project.Export.Quality != "studio" {
		t.Errorf("project export = %+v", project.Export)
	}
	if len(project.Zooms) != 1 || project.Zooms[0].Baked || !project.Zooms[0].Manual || project.Zooms[0].Level != 2 {
		t.Errorf("zooms = %+v, want one editable 2x manual interval", project.Zooms)
	}

	inputBody, err := os.ReadFile(filepath.Join(dir, "input.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(inputBody)), "\n")
	if len(lines) != 6 {
		t.Fatalf("input lines = %d, want 6: %q", len(lines), inputBody)
	}
	wantKinds := []string{"m", "kd", "ku", "d", "u", "s"}
	for index, line := range lines {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event["k"] != wantKinds[index] {
			t.Errorf("line %d kind = %v, want %s", index, event["k"], wantKinds[index])
		}
	}
}

func TestManualZoomProjectWritesEditableIntervals(t *testing.T) {
	samples := []zoomSample{
		{t: 1_500_000, zoom: 2, xNorm: 0.25, yNorm: 0.4},
		{t: 2_500_000, zoom: 2.5, xNorm: 0.75, yNorm: 0.6},
		{t: 3_000_000, zoom: 1, xNorm: 0.75, yNorm: 0.6},
	}
	zooms := buildManualZooms(samples, 1_000_000, 4)
	if len(zooms) != 1 {
		t.Fatalf("zooms = %+v, want one manual interval", zooms)
	}
	zoom := zooms[0]
	if zoom.Start != 0.5 || zoom.End != 2.0 || zoom.Level != 2.5 {
		t.Errorf("interval = %+v, want 0.5..2.0 at 2.5x", zoom)
	}
	if len(zoom.Keyframes) != 2 {
		t.Errorf("keyframes = %d, want 2", len(zoom.Keyframes))
	}

	dir := filepath.Join(t.TempDir(), "Take One.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := Spec{
		Dir:             dir,
		EditableZoom:    true,
		ManualZoomRigid: true,
		Capture: Capture{
			X: 10, Y: 20, Width: 100, Height: 50, Scale: 2,
			FrameWidth: 200, FrameHeight: 100,
		},
		Audio:  Audio{Desktop: true, Mic: true},
		Camera: &Camera{Shape: "round", Radius: 16},
	}
	path := filepath.Join(dir, "project.json")
	if err := writeProject(path, spec, 4, zooms); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		Version          int  `json:"version"`
		ApplySharedStyle bool `json:"applySharedStyle"`
		ManualZoomRigid  bool `json:"manualZoomRigid"`
		Name             string
		Aspect           any `json:"aspect"`
		Clips            []struct {
			In  float64 `json:"in"`
			Out float64 `json:"out"`
		} `json:"clips"`
		Zooms []struct {
			Start  float64 `json:"start"`
			End    float64 `json:"end"`
			Level  float64 `json:"level"`
			Baked  bool    `json:"baked"`
			Manual bool    `json:"manual"`
		} `json:"zooms"`
		Camera struct {
			Enabled bool `json:"enabled"`
		} `json:"camera"`
	}
	if err := json.Unmarshal(body, &project); err != nil {
		t.Fatal(err)
	}
	if project.Version != 1 || !project.ApplySharedStyle || project.Name != "Take One" {
		t.Errorf("project = %+v", project)
	}
	if !project.ManualZoomRigid {
		t.Error("manual zoom should record the rigid camera")
	}
	if project.Aspect != nil {
		t.Errorf("aspect = %v, want null", project.Aspect)
	}
	if len(project.Clips) != 1 || project.Clips[0].In != 0 || project.Clips[0].Out != 4 {
		t.Errorf("clips = %+v", project.Clips)
	}
	if len(project.Zooms) != 1 || project.Zooms[0].Baked || !project.Zooms[0].Manual {
		t.Errorf("zooms = %+v, want one editable manual interval", project.Zooms)
	}
	if !project.Camera.Enabled {
		t.Error("camera should be enabled for a take with a camera track")
	}
}

func TestManualZoomProjectStaysBakedForOlderPlugins(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Old Take.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := Spec{
		Dir: dir,
		Capture: Capture{
			X: 0, Y: 0, Width: 100, Height: 50, Scale: 2,
			FrameWidth: 200, FrameHeight: 100,
		},
	}
	zooms := []ManualZoom{{Start: 1, End: 2, Level: 2, X: 0.5, Y: 0.5}}
	path := filepath.Join(dir, "project.json")
	if err := writeProject(path, spec, 4, zooms); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		Zooms []struct {
			Baked  bool `json:"baked"`
			Manual bool `json:"manual"`
		} `json:"zooms"`
	}
	if err := json.Unmarshal(body, &project); err != nil {
		t.Fatal(err)
	}
	if len(project.Zooms) != 1 || !project.Zooms[0].Baked || !project.Zooms[0].Manual {
		t.Errorf("zooms = %+v, want one baked manual interval for an older plugin", project.Zooms)
	}
}

func TestManualZoomUsesLogicalPointerCoordinates(t *testing.T) {
	capture := Capture{X: 100, Y: 50, Width: 400, Height: 200, Scale: 2, FrameWidth: 800, FrameHeight: 400}
	samples := traceSamples(Spec{
		Capture: capture,
		Zoom: writeTrace(t, []traceSample{
			{TUS: 1_000_000, Zoom: 1, X: 300, Y: 150},
			{TUS: 1_500_000, Zoom: 2, X: 300, Y: 150},
			{TUS: 2_000_000, Zoom: 1, X: 300, Y: 150},
		}),
	})
	if len(samples) != 3 {
		t.Fatalf("samples = %+v", samples)
	}
	if samples[1].xNorm != 0.5 || samples[1].yNorm != 0.5 {
		t.Errorf("centre = (%v,%v), want (0.5,0.5)", samples[1].xNorm, samples[1].yNorm)
	}
}

func writeTrace(t *testing.T, samples []traceSample) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.zoom.jsonl")
	var body strings.Builder
	for _, sample := range samples {
		line, err := json.Marshal(sample)
		if err != nil {
			t.Fatal(err)
		}
		body.Write(line)
		body.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(body.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadCaptureParsesRegion(t *testing.T) {
	text := `{"type":"start","t":0,"t0_ns":1,"fps":30,"capture":{"kind":"region","target":"region:640x480+10+20","monitor":"eDP-1","x":10,"y":20,"width":1280,"height":960,"scale":2}}`
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	if err := os.WriteFile(path, []byte(text+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	capture := ReadCapture(path)
	if capture.Width != 640 || capture.Height != 480 || capture.X != 10 || capture.Y != 20 {
		t.Errorf("region = %+v", capture)
	}
	if capture.Scale != 2 || capture.FrameWidth != 1280 || capture.FrameHeight != 960 {
		t.Errorf("frame = %+v", capture)
	}
}

func TestReadCaptureKeepsPortalSourceGeometry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "telemetry.jsonl")
	text := `{"type":"start","t":0,"t0_ns":1,"fps":60,"capture":{"kind":"portal","target":"portal","monitor":"DP-2","x":1920,"y":100,"source_width":3840,"source_height":2160,"width":1920,"height":1080,"scale":2}}`
	if err := os.WriteFile(path, []byte(text+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	capture := ReadCapture(path)
	if !capture.GeometryKnown || capture.X != 1920 || capture.Y != 100 ||
		capture.Width != 1920 || capture.Height != 1080 {
		t.Fatalf("portal capture = %+v, want its logical source rectangle", capture)
	}
	unknown := ReadCapture(filepath.Join(t.TempDir(), "missing.jsonl"))
	if unknown.GeometryKnown || unknown.Width != 0 || unknown.Height != 0 {
		t.Fatalf("missing capture geometry = %+v", unknown)
	}
}

func TestPortalManualZoomUsesTheResolvedSource(t *testing.T) {
	capture := Capture{
		Mode: "portal", Target: "portal", X: 1920, Y: 100,
		Width: 1920, Height: 1080, Scale: 2, GeometryKnown: true,
	}
	samples := traceSamples(Spec{
		Capture: capture,
		Zoom: writeTrace(t, []traceSample{
			{TUS: 1_000_000, Zoom: 2, X: 2880, Y: 640},
		}),
	})
	if len(samples) != 1 || samples[0].xNorm != 0.5 || samples[0].yNorm != 0.5 {
		t.Fatalf("portal trace samples = %+v, want the pointer at frame centre", samples)
	}
	unknown := traceSamples(Spec{
		Capture: Capture{Mode: "portal", Target: "portal"},
		Zoom:    writeTrace(t, []traceSample{{TUS: 1_000_000, Zoom: 2, X: 2880, Y: 640}}),
	})
	if len(unknown) != 0 {
		t.Fatalf("unknown portal geometry produced samples: %+v", unknown)
	}
	moving := traceSamples(Spec{
		Capture: Capture{
			Mode: "portal", Target: "portal", X: 1920, Y: 100,
			Width: 1000, Height: 600, Scale: 1, GeometryKnown: true,
		},
		Zoom: writeTrace(t, []traceSample{
			{TUS: 1_000_000, Zoom: 2, X: 2420, Y: 400, Source: &traceSource{X: 1920, Y: 100, Width: 1000, Height: 600}},
			{TUS: 2_000_000, Zoom: 2, X: 2420, Y: 400, Source: &traceSource{X: 2220, Y: 100, Width: 1000, Height: 600}},
		}),
	})
	if len(moving) != 2 || moving[0].xNorm != 0.5 || moving[1].xNorm != 0.2 {
		t.Fatalf("moving window trace samples = %+v, want x 0.5 then 0.2", moving)
	}
	resized := traceSamples(Spec{
		Capture: Capture{
			Mode: "portal", Target: "portal", X: 0, Y: 0,
			Width: 1440, Height: 1080, Scale: 1,
			FrameWidth: 1440, FrameHeight: 1080, GeometryKnown: true,
		},
		Zoom: writeTrace(t, []traceSample{{
			TUS: 1_000_000, Zoom: 2, X: 480, Y: 540,
			Source: &traceSource{X: 240, Y: 0, Width: 960, Height: 1080, Scale: 1},
		}}),
	})
	if len(resized) != 1 || math.Abs(resized[0].xNorm-1.0/3.0) > 1e-6 || resized[0].yNorm != 0.5 {
		t.Fatalf("centred resize trace samples = %+v, want x 1/3 y 0.5", resized)
	}
}

func TestCameraSizeFraction(t *testing.T) {
	rows := map[string]float64{"small": 0.18, "medium": 0.25, "large": 0.3375, "": 0.25, "off": 0.25}
	for name, want := range rows {
		if got := CameraSizeFraction(name); got != want {
			t.Errorf("CameraSizeFraction(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestRecorderCameraMatchesTheEditorFixture(t *testing.T) {
	// editor/tests/fixtures/recorder/capture.json is read by
	// reel_core::editor::bundle::new_project as well: one contract, two sides.
	body, err := os.ReadFile(filepath.Join("..", "..", "..", "editor", "tests", "fixtures", "recorder", "capture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Camera map[string]any `json:"camera"`
	}
	if err := json.Unmarshal(body, &fixture); err != nil {
		t.Fatal(err)
	}
	camera := captureCamera(&Camera{
		Device:          "/dev/v4l/by-id/reel-camera",
		RequestedHeight: 1080,
		Width:           1280,
		Height:          720,
		FPS:             30,
		FirstFrameUS:    1_200_000,
		Backend:         "ffmpeg-pipe",
		Rotation:        90,
		FlipHorizontal:  true,
		Shape:           "square",
		Radius:          22,
		Size:            CameraSizeFraction("large"),
	})
	encoded, err := json.Marshal(camera)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fixture.Camera) {
		t.Fatalf("camera JSON = %s, want the editor fixture %v", encoded, fixture.Camera)
	}
	if captureCamera(nil) != nil {
		t.Error("captureCamera(nil) wrote a camera block")
	}
}

func TestEditorExportDefaults1080p60AndKeepsUserChoices(t *testing.T) {
	def := editorExportFor(Capture{FPS: 60, Resolution: "1920x1080", FrameHeight: 1620, Quality: "very_high"})
	if def.FPS != 60 || def.Height != 1080 {
		t.Fatalf("default export = %d fps %dp, want 60 fps 1080p", def.FPS, def.Height)
	}
	capped := editorExportFor(Capture{FPS: 120, Resolution: "2560x1440", FrameHeight: 1620})
	if capped.FPS != 120 || capped.Height != 1440 {
		t.Fatalf("user export preset = %d fps %dp, want 120 fps 1440p", capped.FPS, capped.Height)
	}
	native := editorExportFor(Capture{FPS: 30, Resolution: "0x0", FrameHeight: 1620})
	if native.FPS != 30 || native.Height != 1620 {
		t.Fatalf("native export preset = %d fps %dp, want 30 fps 1620p", native.FPS, native.Height)
	}
}
