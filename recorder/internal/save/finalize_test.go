package save

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

const testTelemetryFixture = `{"v":1,"type":"start","t":0.0,"t0_ns":123456789,"clock":"CLOCK_MONOTONIC","capture":{"kind":"monitor","target":"monitor:DP-1","monitor":"DP-1","x":0,"y":0,"width":2560,"height":1440,"scale":1.5,"transform":0},"fps":60,"source":"evdev","error":null}
{"v":1,"type":"move","t":1.234,"x":100.5,"y":200.25}
{"v":1,"type":"button","t":1.5,"button":"left","state":"down","x":100.5,"y":200.25}
{"v":1,"type":"button","t":1.62,"button":"left","state":"up","x":101.0,"y":200.5}
{"v":1,"type":"sync","t":2.0,"x":100.0,"y":200.0,"source":"hyprctl"}
{"v":1,"type":"scroll","t":2.5,"x":100.0,"y":200.0,"delta":1.0}
{"v":1,"type":"stop","t":10.0,"reason":"stopped","error":null}
`

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestTelemetryForDoesNotBorrowTheLiveTakeForReplay(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	writeTestFile(t, paths.SessionTelemetry, testTelemetryFixture)
	if err := state.SaveState(paths, state.TakeState{
		Status:    state.StatusRecording,
		Telemetry: true,
	}); err != nil {
		t.Fatal(err)
	}
	svc := New(paths)

	snapshot := filepath.Join(t.TempDir(), "job.telemetry.jsonl")
	writeTestFile(t, snapshot, testTelemetryFixture)
	if got := svc.telemetryFor(FinalizeArgs{Telemetry: snapshot}); got != snapshot {
		t.Fatalf("explicit telemetry = %q, want %q", got, snapshot)
	}
	if got := svc.telemetryFor(FinalizeArgs{}); got != paths.SessionTelemetry {
		t.Fatalf("session telemetry = %q, want %q", got, paths.SessionTelemetry)
	}
	if got := svc.telemetryFor(FinalizeArgs{NoTelemetry: true, Telemetry: snapshot}); got != "" {
		t.Fatalf("replay telemetry = %q, want none", got)
	}
}
