package save

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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
