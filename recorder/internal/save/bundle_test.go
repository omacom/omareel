package save

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

func TestFinalizeBundleTakeWritesBundle(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	root := t.TempDir()
	paths := platform.ForTest(root)
	platform.Prepare(paths)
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
		`{"v":1,"type":"stop","t":1,"reason":"stopped"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(telemetry, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// Keep the background render from finding an installed editor in a test
	// that only checks the bundle save pass.
	t.Setenv("PATH", "/usr/bin:/bin")
	service := New(paths)
	err := service.finalizeBundleTake(context.Background(), FinalizeArgs{
		File:         source,
		Output:       dir,
		Telemetry:    telemetry,
		Target:       "monitor:DP-1",
		TargetKind:   "monitor",
		TargetLabel:  "DP-1",
		Monitor:      "DP-1",
		StartedUS:    1_000_000,
		StoppedUS:    2_000_000,
		FirstFrameUS: 1_500_000,
		AudioDesktop: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"screen.mp4", "capture.json", "input.jsonl", "thumb.jpg"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was not written: %v", name, err)
		}
	}
	last, ok := state.LoadLast(paths)
	if !ok {
		t.Fatal("no last-take record")
	}
	if last.Path != dir {
		t.Errorf("last path = %q, want %q", last.Path, dir)
	}
}

func TestFinalizeReplayKeepsItsFrameRate(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	root := t.TempDir()
	paths := platform.ForTest(root)
	platform.Prepare(paths)
	dir := filepath.Join(root, "replay.reel")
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
	t.Setenv("PATH", "/usr/bin:/bin")
	service := New(paths)
	err := service.finalizeBundleTake(context.Background(), FinalizeArgs{
		File:         source,
		Output:       dir,
		Target:       "monitor:DP-1",
		TargetKind:   "monitor",
		TargetLabel:  "DP-1",
		Monitor:      "DP-1",
		NoTelemetry:  true,
		FPS:          120,
		StartedUS:    1_000_000,
		StoppedUS:    2_000_000,
		FirstFrameUS: 1_500_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "capture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var capture struct {
		FPS int64 `json:"fps"`
	}
	if err := json.Unmarshal(body, &capture); err != nil {
		t.Fatal(err)
	}
	if capture.FPS != 120 {
		t.Fatalf("capture fps = %d, want 120", capture.FPS)
	}
}

func TestTailBufferKeepsTheOriginalEncoderError(t *testing.T) {
	buffer := &tailBuffer{}
	var lines []string
	for i := 0; i < 10; i++ {
		lines = append(lines, "detail line")
	}
	lines = append(lines, "[vost#0:0/h264_nvenc] Could not open encoder before EOF")
	_, _ = buffer.Write([]byte(strings.Join(lines, "\n") + "\n"))
	text := buffer.text()
	if !strings.Contains(text, "Could not open encoder before EOF") {
		t.Fatalf("tail lost the final error: %q", text)
	}
	if len(strings.Split(text, " | ")) != 11 {
		t.Fatalf("tail should keep all %d lines, got %q", len(lines), text)
	}
}

func TestBackgroundRenderRefusesABundleHeldByAnEditor(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	dir := filepath.Join(root, "take.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := bundle.LockExclusive(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	service := New(paths)
	if err := service.RenderBundle(context.Background(), dir, filepath.Join(root, "take.mp4"), ""); err == nil {
		t.Fatal("RenderBundle started while the bundle was held exclusively")
	}
}

func TestFinalizeWithoutRenderAfterTakeSkipsBackgroundRender(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	root := t.TempDir()
	paths := platform.ForTest(root)
	platform.Prepare(paths)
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
	editorScript := filepath.Join(root, "reel-editor")
	if err := os.WriteFile(editorScript, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REEL_EDITOR", editorScript)
	service := New(paths)
	err := service.finalizeBundleTake(context.Background(), FinalizeArgs{
		File:         source,
		Output:       dir,
		Target:       "monitor:DP-1",
		TargetKind:   "monitor",
		TargetLabel:  "DP-1",
		Monitor:      "DP-1",
		StartedUS:    1_000_000,
		StoppedUS:    2_000_000,
		FirstFrameUS: 1_500_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(paths.Saves)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("finalize started %d background render job(s) with renderAfterTake off", len(entries))
	}
}

func TestFinalizeWithOpenEditorSkipsBackgroundRender(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	root := t.TempDir()
	paths := platform.ForTest(root)
	platform.Prepare(paths)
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
	editorScript := filepath.Join(root, "reel-editor")
	if err := os.WriteFile(editorScript, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REEL_EDITOR", editorScript)
	service := New(paths)
	err := service.finalizeBundleTake(context.Background(), FinalizeArgs{
		File:         source,
		Output:       dir,
		Target:       "monitor:DP-1",
		TargetKind:   "monitor",
		TargetLabel:  "DP-1",
		Monitor:      "DP-1",
		StartedUS:    1_000_000,
		StoppedUS:    2_000_000,
		FirstFrameUS: 1_500_000,
		OpenEditor:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(paths.Saves)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("open-editor finalize started %d background render job(s)", len(entries))
	}
}

func TestOldFinalizeFailureDoesNotHideANewerTake(t *testing.T) {
	t.Setenv("REEL_NO_NOTIFY", "1")
	root := t.TempDir()
	paths := platform.ForTest(root)
	platform.Prepare(paths)
	newTake := state.TakeState{
		Status: state.StatusRecording,
		File:   filepath.Join(root, "new.reel", "screen.capture.mp4"),
		Output: filepath.Join(root, "new.reel"),
	}
	if err := state.SaveState(paths, newTake); err != nil {
		t.Fatal(err)
	}
	service := New(paths)

	t.Run("missing capture", func(t *testing.T) {
		err := service.finalizeBundleTake(context.Background(), FinalizeArgs{
			File:   filepath.Join(root, "old.reel", "screen.capture.mp4"),
			Output: filepath.Join(root, "old.reel"),
		})
		if err == nil {
			t.Fatal("missing capture succeeded")
		}
		assertState := state.LoadStateOrIdle(paths)
		if assertState.Status != state.StatusRecording || assertState.File != newTake.File ||
			assertState.Output != newTake.Output || assertState.Error != "" {
			t.Fatalf("missing-capture failure clobbered newer take: %+v", assertState)
		}
	})

	t.Run("bundle write failure", func(t *testing.T) {
		source := filepath.Join(root, "old.capture.mp4")
		output := filepath.Join(root, "old-output")
		if err := os.WriteFile(source, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(output, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := service.finalizeBundleTake(context.Background(), FinalizeArgs{
			File:   source,
			Output: output,
		})
		if err == nil {
			t.Fatal("bundle write into a file succeeded")
		}
		assertState := state.LoadStateOrIdle(paths)
		if assertState.Status != state.StatusRecording || assertState.File != newTake.File ||
			assertState.Output != newTake.Output || assertState.Error != "" {
			t.Fatalf("bundle-write failure clobbered newer take: %+v", assertState)
		}
	})
}

func TestFinalizeFailureStillUpdatesItsOwnTake(t *testing.T) {
	t.Setenv("REEL_NO_NOTIFY", "1")
	root := t.TempDir()
	paths := platform.ForTest(root)
	platform.Prepare(paths)
	file := filepath.Join(root, "old.reel", "screen.capture.mp4")
	output := filepath.Join(root, "old.reel")
	if err := state.SaveState(paths, state.TakeState{
		Status: state.StatusFinalizing,
		File:   file,
		Output: output,
	}); err != nil {
		t.Fatal(err)
	}
	service := New(paths)
	if err := service.finalizeBundleTake(context.Background(), FinalizeArgs{
		File:   file,
		Output: output,
	}); err == nil {
		t.Fatal("missing capture succeeded")
	}
	saved := state.LoadStateOrIdle(paths)
	if saved.Status != state.StatusIdle || saved.Error == "" {
		t.Fatalf("own failure state = %+v, want idle with an error", saved)
	}
}

func TestRenderOutputUsesTheBundleFolder(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	global := filepath.Join(root, "global")
	custom := filepath.Join(root, "custom")
	for _, dir := range []string{global, custom} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	settings, err := json.Marshal(map[string]any{"outputDir": global})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Config, settings, 0o644); err != nil {
		t.Fatal(err)
	}
	bundleDir := filepath.Join(custom, "take.reel")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	output, ok := New(paths).renderOutput(bundleDir)
	if !ok || output != filepath.Join(custom, "take.mp4") {
		t.Fatalf("renderOutput = %q, %t; want %q in the take's folder", output, ok, filepath.Join(custom, "take.mp4"))
	}
}
