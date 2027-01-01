package recorder

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

func TestReplayCaptureArgsUsesCBRAndTheMonitor(t *testing.T) {
	t.Setenv("REEL_PCI_DEVICES_PATH", t.TempDir())
	settings := config.DefaultSettings()
	settings.FPS = 30
	settings.Quality = "very_high"
	settings.Codec = "h264"
	settings.Resolution = "1920x1080"
	settings.Cursor = false
	settings.DesktopAudio = true
	settings.MicrophoneAudio = true

	args, err := replayCaptureArgs(&settings, "monitor:DP-1", "/videos/.reel-replay", "/run/reel/replay.sock", 30, "disk", 30)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"-w", "DP-1"},
		{"-c", "mp4"},
		{"-f", "30"},
		{"-k", "h264"},
		{"-q", "20000"},
		{"-bm", "cbr"},
		{"-cursor", "yes"},
		{"-r", "30"},
		{"-replay-storage", "disk"},
		{"-restart-replay-on-save", "no"},
		{"-ipc", "/run/reel/replay.sock"},
		{"-o", "/videos/.reel-replay"},
		{"-s", "1920x1080"},
		{"-a", "default_output|default_input"},
	} {
		if !containsArgPair(args, pair[0], pair[1]) {
			t.Fatalf("replay args missing %s %s: %#v", pair[0], pair[1], args)
		}
	}
	if !containsArg(args, "aac") {
		t.Fatalf("replay args missing the audio codec: %#v", args)
	}
}

func TestReplayCaptureArgsRejectsNonMonitors(t *testing.T) {
	settings := config.DefaultSettings()
	for _, target := range []string{"portal", "region:640x480+0+0", "monitor:"} {
		if _, err := replayCaptureArgs(&settings, target, "/tmp", "/tmp/r.sock", 30, "ram", 30); err == nil {
			t.Fatalf("target %q was accepted", target)
		}
	}
}

func TestReplayBitrateFollowsQuality(t *testing.T) {
	cases := map[string]int64{
		"very_low":  4000,
		"low":       6000,
		"medium":    10000,
		"high":      14000,
		"very_high": 20000,
		"ultra":     30000,
		"stale":     20000,
	}
	for quality, want := range cases {
		if got := replayBitrate(quality); got != want {
			t.Errorf("replayBitrate(%q) = %d, want %d", quality, got, want)
		}
	}
}

func TestReplayFramesDefaultFollowsRecordingUnlessPinned(t *testing.T) {
	settings := config.DefaultSettings()
	if got, err := replayFrames(&settings, nil); err != nil || got != 60 {
		t.Fatalf("default buffer fps = %d, err = %v, want the recording rate 60", got, err)
	}
	settings.FPS = 120
	if got, err := replayFrames(&settings, nil); err != nil || got != 120 {
		t.Fatalf("default buffer fps = %d, err = %v, want 120", got, err)
	}
	settings.ReplayFPS = 30
	if got, err := replayFrames(&settings, nil); err != nil || got != 30 {
		t.Fatalf("pinned buffer fps = %d, err = %v, want 30", got, err)
	}
	override := int64(60)
	if got, err := replayFrames(&settings, &override); err != nil || got != 60 {
		t.Fatalf("overridden buffer fps = %d, err = %v, want 60", got, err)
	}
	bad := int64(24)
	if _, err := replayFrames(&settings, &bad); err == nil {
		t.Fatal("an unsupported buffer frame rate was accepted")
	}
}

func TestReplayViewReportsTheResolvedFrameRate(t *testing.T) {
	view := replayView(state.ReplayState{Armed: true, Seconds: 30, Storage: "ram", FPS: 60})
	if got, ok := view["fps"].(int64); !ok || got != 60 {
		t.Fatalf("replay view fps = %#v, want 60", view["fps"])
	}
}

func TestReplayOutputDirResolvesTheDefault(t *testing.T) {
	settings := config.DefaultSettings()
	if got := replayOutputDir(&settings); got == "" {
		t.Fatal("the default recordings folder resolved to empty")
	}
	settings.OutputDir = "/videos/takes"
	if got := replayOutputDir(&settings); got != "/videos/takes" {
		t.Fatalf("output dir = %q, want /videos/takes", got)
	}
}

func TestReplaySignatureChangesWithCaptureOptions(t *testing.T) {
	settings := config.DefaultSettings()
	base := replaySignature(&settings, 30)
	if replaySignature(&settings, 60) == base {
		t.Fatal("buffer fps change did not change the signature")
	}
	settings = config.DefaultSettings()
	settings.Cursor = false
	if replaySignature(&settings, 30) != base {
		t.Fatal("replays always keep the captured pointer, so cursor does not change the signature")
	}
}

func TestRequestReplaySaveReadsTheSavedPath(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "replay.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	requests := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		requests <- line
		_, _ = conn.Write([]byte(`{"id":1,"result":"ok","data":"/videos/Replay_2026-01-02.mp4"}` + "\n"))
	}()

	got, err := requestReplaySave(socket, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got != "/videos/Replay_2026-01-02.mp4" {
		t.Fatalf("saved path = %q", got)
	}
	if line := <-requests; !strings.Contains(line, `"save-replay"`) {
		t.Fatalf("request = %q", line)
	}
}

func TestRequestReplaySaveSurfacesAnEncoderError(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "replay.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = conn.Write([]byte(`{"id":1,"result":"error","data":"a replay is already being saved"}` + "\n"))
	}()

	if _, err := requestReplaySave(socket, 2*time.Second); err == nil ||
		!strings.Contains(err.Error(), "already being saved") {
		t.Fatalf("error = %v", err)
	}
}

func TestCleanReplayStagingRemovesCrashedLeftovers(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "Replay_2026-01-02_10-00-00.mp4")
	keep := filepath.Join(dir, "notes.txt")
	disk := filepath.Join(dir, "gsr-replay-2026-01-02_10-00-00.gsr")
	for _, path := range []string{stale, keep} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(disk, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(disk, "Replay_0.gsr"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	cleanReplayStaging(dir)

	if platform.IsRegularFile(stale) {
		t.Fatalf("stale replay %s survived the cleanup", stale)
	}
	if _, err := os.Stat(disk); !os.IsNotExist(err) {
		t.Fatalf("disk buffer %s survived the cleanup: %v", disk, err)
	}
	if !platform.IsRegularFile(keep) {
		t.Fatalf("unrelated file %s was removed", keep)
	}
}

func TestReplayStatusReleasesADeadBuffer(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	if err := state.SaveReplay(paths, state.ReplayState{
		Armed:   true,
		PID:     1 << 30,
		Seconds: 30,
	}); err != nil {
		t.Fatal(err)
	}
	NewReplay(paths, nil, nil).Status(true)

	replay, ok := state.LoadReplay(paths)
	if !ok {
		t.Fatal("replay state was removed instead of kept with an error")
	}
	if replay.Armed {
		t.Fatal("a dead replay buffer is still armed")
	}
	if !strings.Contains(replay.Error, "stopped unexpectedly") {
		t.Fatalf("error = %q", replay.Error)
	}
}

func TestReplayConcurrentStartAndEnsureArmOneBuffer(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	platform.Prepare(paths)
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "gsr.log")
	gsr := `#!/bin/sh
printf '%s\n' "$*" >> "$REEL_GSR_LOG"
if [ "$1" = "--list-capture-options" ]; then
  printf 'DP-1|1920x1080\n'
  exit 0
fi
sleep "${REEL_GSR_DELAY:-0}"
prev=""
ipc=""
out=""
for arg in "$@"; do
  if [ "$prev" = "-ipc" ]; then ipc="$arg"; fi
  if [ "$prev" = "-o" ]; then out="$arg"; fi
  prev="$arg"
done
[ -n "$out" ] && mkdir -p "$out"
[ -n "$ipc" ] && : > "$ipc"
exec sleep 3600
`
	hyprctl := `#!/bin/sh
case "$1" in
  monitors)
    printf '[{"name":"DP-1","x":0,"y":0,"width":1920,"height":1080,"scale":1,"transform":0,"focused":true}]\n'
    ;;
esac
exit 0
`
	for name, body := range map[string]string{"gpu-screen-recorder": gsr, "hyprctl": hyprctl} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("REEL_GSR_LOG", logPath)
	t.Setenv("REEL_GSR_DELAY", "0.15")
	settings := config.DefaultSettings()
	settings.ReplayBuffer = true
	settings.OutputDir = filepath.Join(root, "recordings")
	if err := config.SaveSettings(paths, settings); err != nil {
		t.Fatal(err)
	}
	service := NewReplay(paths, newRecorderService(paths), nil)
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		errs <- service.Ensure(context.Background())
	}()
	go func() {
		defer wg.Done()
		<-start
		_, err := service.Start(context.Background(), ReplayArgs{})
		errs <- err
	}()
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("replay start/ensure error: %v", err)
		}
	}
	body, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	launches := 0
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		if strings.Contains(line, "-ipc") {
			launches++
		}
	}
	if launches != 1 {
		t.Fatalf("replay encoder launches = %d, want 1 after serialized start/ensure", launches)
	}
	replay, ok := state.LoadReplay(paths)
	if !ok || !replay.Armed || replay.PID <= 0 || !platform.Alive(replay.PID) {
		t.Fatalf("replay state = (%+v, %t), want one live armed buffer", replay, ok)
	}
	if err := service.Stop(); err != nil {
		t.Fatal(err)
	}
	if platform.Alive(replay.PID) {
		t.Fatalf("replay buffer pid %d survived stop", replay.PID)
	}
	if _, ok := state.LoadReplay(paths); ok {
		t.Fatal("replay state survived stop")
	}
}

func TestReplayStopWaitsForTheReplayLock(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	platform.Prepare(paths)
	lock, err := platform.AcquirePath(paths.ReplayLock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- NewReplay(paths, nil, nil).Stop() }()
	select {
	case err := <-done:
		_ = lock.Close()
		t.Fatalf("replay stop ran while the replay lock was held: %v", err)
	case <-time.After(80 * time.Millisecond):
	}
	_ = lock.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("replay stop did not finish after the replay lock was released")
	}
}

func TestReplayStopDoesNotWaitForTheRuntimeLock(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	platform.Prepare(paths)
	lock, err := platform.Acquire(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	done := make(chan error, 1)
	go func() { done <- NewReplay(paths, nil, nil).Stop() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("replay stop waited for the runtime action lock")
	}
}

func TestReplaySaveDoesNotHoldTheRuntimeLockWhileWaiting(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	platform.Prepare(paths)
	if err := state.SaveReplay(paths, state.ReplayState{
		Armed:   true,
		PID:     os.Getpid(),
		Seconds: 30,
	}); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", paths.ReplaySocket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	releaseSave := func() { once.Do(func() { close(release) }) }
	defer releaseSave()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		close(accepted)
		<-release
		_, _ = conn.Write([]byte(`{"id":1,"result":"error","data":"stop"}` + "\n"))
	}()
	service := NewReplay(paths, nil, nil)
	done := make(chan error, 1)
	go func() {
		_, err := service.Save(context.Background())
		done <- err
	}()
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("replay save did not contact the encoder")
	}
	lockDone := make(chan error, 1)
	go func() {
		lock, err := platform.Acquire(paths)
		if lock != nil {
			_ = lock.Close()
		}
		lockDone <- err
	}()
	select {
	case err := <-lockDone:
		if err != nil {
			t.Fatalf("runtime lock while replay save waited: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		releaseSave()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		t.Fatal("replay save held the runtime lock across its encoder wait")
	}
	releaseSave()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("replay save unexpectedly succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("replay save did not return after its encoder replied")
	}
}
