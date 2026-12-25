package recorder

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

func containsArgPair(args []string, first, second string) bool {
	for index := 0; index+1 < len(args); index++ {
		if args[index] == first && args[index+1] == second {
			return true
		}
	}
	return false
}

func containsArg(args []string, wanted string) bool {
	for _, arg := range args {
		if arg == wanted {
			return true
		}
	}
	return false
}

func TestQualityLevelPresetsAndOverrides(t *testing.T) {
	levels := map[string]string{
		"very_high": "very_high",
		"8000":      "high",
		"nonsense":  "very_high",
		"  LOW  ":   "low",
		"32000":     "ultra",
	}
	for input, want := range levels {
		if got := qualityLevel(input); got != want {
			t.Errorf("qualityLevel(%q) = %q, want %q", input, got, want)
		}
	}

	if got := qualityPreset("very_low"); got != "medium" {
		t.Errorf("qualityPreset(very_low) = %q, want medium", got)
	}
	if got := qualityPreset("high"); got != "high" {
		t.Errorf("qualityPreset(high) = %q, want high", got)
	}
	cases := []struct {
		quality string
		codec   string
		want    int64
		ok      bool
	}{
		{"low", "h264", 40, true},
		{"low", "av1", 160, true},
		{"medium", "h264", 0, false},
		{"very_low", "hevc", 45, true},
	}
	for _, test := range cases {
		got, ok := qualityQPOverride(test.quality, test.codec)
		if got != test.want || ok != test.ok {
			t.Errorf("qualityQPOverride(%q, %q) = (%d, %t), want (%d, %t)",
				test.quality, test.codec, got, ok, test.want, test.ok)
		}
	}
}

func TestSanitizePrefixIsOneSafeComponent(t *testing.T) {
	cases := map[string]string{
		"":           "reel-",
		"Demo":       "Demo-",
		"Bad/name":   "Bad-name-",
		"Already-":   "Already-",
		"...":        "reel-",
		"a:b*c?\"<>": "a-b-c-",
		"trail_":     "trail_",
	}
	for input, want := range cases {
		if got := recSanitizePrefix(input); got != want {
			t.Errorf("recSanitizePrefix(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestGpuCaptureArgs(t *testing.T) {
	base := &config.Settings{
		FPS:        60,
		Quality:    "high",
		Codec:      "auto",
		Resolution: "0x0",
		Cursor:     true,
	}

	monitor, err := gpuCaptureArgs(base, "monitor:DP-1", "/tmp/take.capture.mp4", "/tmp/reel.sock", "", true, false)
	if err != nil {
		t.Fatalf("monitor args: %v", err)
	}
	if monitor[0] != "-w" || monitor[1] != "DP-1" {
		t.Errorf("monitor target = %v %v", monitor[0], monitor[1])
	}
	if !containsArgPair(monitor, "-f", "60") {
		t.Error("missing frame rate")
	}
	if !containsArgPair(monitor, "-cursor", "yes") {
		t.Error("missing cursor on")
	}
	if !containsArgPair(monitor, "-write-first-frame-ts", "yes") {
		t.Error("missing first-frame marker")
	}
	if !containsArg(monitor, "/tmp/reel.sock") {
		t.Error("missing ipc socket")
	}
	if containsArg(monitor, "-a") {
		t.Error("unexpected audio")
	}

	region, err := gpuCaptureArgs(base, "region:1280x720+10+20", "/tmp/take.capture.mp4", "/tmp/reel.sock", "", false, false)
	if err != nil {
		t.Fatalf("region args: %v", err)
	}
	if region[1] != "1280x720+10+20" {
		t.Errorf("region target = %q", region[1])
	}
	if containsArgPair(region, "-write-first-frame-ts", "yes") {
		t.Error("region unexpectedly asked for a marker")
	}

	audio := &config.Settings{
		FPS: 30, Quality: "low", Codec: "av1", Cursor: false,
		DesktopAudio: true, MicrophoneAudio: true,
		DesktopDevice: "sink.monitor", MicrophoneDevice: "mic",
		Resolution: "1920x1080",
	}
	withAudio, err := gpuCaptureArgs(audio, "portal", "/tmp/take.capture.mp4", "/tmp/reel.sock", "", false, true)
	if err != nil {
		t.Fatalf("audio args: %v", err)
	}
	if withAudio[1] != "portal" {
		t.Errorf("portal target = %q", withAudio[1])
	}
	if !containsArgPair(withAudio, "-a", "sink.monitor|mic") {
		t.Errorf("audio devices missing: %v", withAudio)
	}
	if !containsArgPair(withAudio, "-ac", "aac") {
		t.Error("missing audio codec")
	}
	if !containsArgPair(withAudio, "-ffmpeg-video-opts", "qp=160") {
		t.Error("missing AV1 QP override")
	}
	if !containsArgPair(withAudio, "-s", "1920x1080") {
		t.Error("missing resolution cap")
	}
	if !containsArgPair(withAudio, "-encoder", "cpu") {
		t.Error("missing CPU encoder flag")
	}
	if !containsArgPair(withAudio, "-cursor", "no") {
		t.Error("missing cursor off")
	}

	if _, err := gpuCaptureArgs(base, "window:1", "/tmp/x", "/tmp/s", "", false, false); err == nil {
		t.Error("unsupported target did not fail")
	}
}

func TestWfCaptureArgs(t *testing.T) {
	monitor, err := wfCaptureArgs(wfCapture{
		target: "monitor:DP-1", fps: 60, codec: "h264", quality: "high",
		file: "/tmp/take.capture.mp4",
	})
	if err != nil {
		t.Fatalf("monitor args: %v", err)
	}
	if monitor[0] != "-o" || monitor[1] != "DP-1" {
		t.Errorf("monitor target = %v %v", monitor[0], monitor[1])
	}
	if !containsArgPair(monitor, "-r", "60") {
		t.Error("missing frame rate")
	}
	if !containsArg(monitor, "libx264") || !containsArg(monitor, "preset=veryfast") {
		t.Errorf("missing h264 preset: %v", monitor)
	}
	if !containsArg(monitor, "crf=22") {
		t.Errorf("missing CRF: %v", monitor)
	}
	if containsArg(monitor, "libx265") {
		t.Error("monitor unexpectedly used HEVC")
	}

	audio := "alsa_output.sink.monitor"
	region, err := wfCaptureArgs(wfCapture{
		target: "region:1280x720+-100+-40", fps: 30, codec: "av1", quality: "very_high",
		file: "/tmp/take.capture.mkv", audio: &audio,
	})
	if err != nil {
		t.Fatalf("region args: %v", err)
	}
	if region[0] != "-g" || region[1] != "-100,-40 1280x720" {
		t.Errorf("region geometry = %v %v", region[0], region[1])
	}
	if !containsArg(region, "libsvtav1") {
		t.Error("missing AV1 codec")
	}
	if containsArg(region, "preset=veryfast") {
		t.Error("AV1 must not get the x264 preset")
	}
	if !containsArg(region, "--audio="+audio) {
		t.Errorf("missing audio: %v", region)
	}
	if !containsArg(region, "crf=19") {
		t.Errorf("missing default CRF: %v", region)
	}

	if _, err := wfCaptureArgs(wfCapture{target: "portal"}); err == nil ||
		!strings.Contains(err.Error(), "monitor or an area") {
		t.Errorf("portal error = %v", err)
	}
}

func TestRecorderCanPause(t *testing.T) {
	off, on := false, true
	cases := []struct {
		name      string
		takeState state.TakeState
		want      bool
	}{
		{"cpu fallback", state.TakeState{Backend: "wf-recorder"}, false},
		{"explicit false", state.TakeState{CanPause: &off}, false},
		{"gpu", state.TakeState{Backend: "gpu-screen-recorder"}, true},
		{"old state", state.TakeState{}, true},
		{"explicit true", state.TakeState{CanPause: &on}, true},
	}
	for _, test := range cases {
		if got := test.takeState.SupportsPause(); got != test.want {
			t.Errorf("%s: SupportsPause = %t, want %t", test.name, got, test.want)
		}
	}
}

func TestManualZoomPushNeedsOptInAndNoFollowConsumer(t *testing.T) {
	cases := []struct {
		follow   bool
		settings config.Settings
		want     bool
	}{
		{true, config.Settings{FollowPointer: true}, false},
		{true, config.Settings{FollowPointer: false}, true},
		{false, config.Settings{FollowPointer: false}, false},
	}
	for _, test := range cases {
		if got := pushCameraForTake(test.follow, test.settings); got != test.want {
			t.Errorf("pushCameraForTake(%t) = %t, want %t",
				test.follow, got, test.want)
		}
	}
}

func TestResolveSettingsFlagsBeatStaleConfig(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	if err := os.MkdirAll(paths.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"microphoneAudio":"on","desktopAudio":"off","fps":"30","quality":"low"}`
	if err := os.WriteFile(paths.Config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	on := "on"
	settings := resolveSettings(paths, StartArgs{
		MicrophoneAudio: &on,
		DesktopAudio:    &on,
	})
	if !settings.MicrophoneAudio || !settings.DesktopAudio {
		t.Errorf("explicit audio flags lost: mic=%t desktop=%t", settings.MicrophoneAudio, settings.DesktopAudio)
	}
	if settings.FPS != 30 || settings.Quality != "low" {
		t.Errorf("stored settings lost: fps=%d quality=%q", settings.FPS, settings.Quality)
	}

	stored := resolveSettings(paths, StartArgs{MicrophoneAudio: &on})
	if stored.DesktopAudio {
		t.Error("stale desktop audio should stay off")
	}
}

func TestExportQualityFollowsTheCaptureLevelAndTheFlag(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	settings := config.DefaultSettings()
	settings.Quality = "ultra"
	settings.ExportQuality = ""
	if err := config.SaveSettings(paths, settings); err != nil {
		t.Fatal(err)
	}
	if got := resolveSettings(paths, StartArgs{}).ExportQuality; got != "studio" {
		t.Errorf("ultra without an explicit preset = %q, want studio", got)
	}

	web := "web"
	if got := resolveSettings(paths, StartArgs{ExportQuality: &web}).ExportQuality; got != "web" {
		t.Errorf("explicit web = %q", got)
	}

	stored := config.DefaultSettings()
	stored.Quality = "low"
	stored.ExportQuality = "social"
	if err := config.SaveSettings(paths, stored); err != nil {
		t.Fatal(err)
	}
	if got := resolveSettings(paths, StartArgs{}).ExportQuality; got != "social" {
		t.Errorf("stored social = %q", got)
	}
}

func TestManualZoomIsIndependentOfThePointerSetting(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	on, off := "on", "off"

	if err := config.SaveSettings(paths, config.Settings{Cursor: true, ManualZoom: true}); err != nil {
		t.Fatal(err)
	}
	settings := resolveSettings(paths, StartArgs{})
	if !settings.ManualZoom {
		t.Error("manual zoom should stay on by default")
	}

	// The source is cursor-free in every take; the shared editor pointer
	// setting no longer gates the live zoom.
	if err := config.SaveSettings(paths, config.Settings{Cursor: false, ManualZoom: true}); err != nil {
		t.Fatal(err)
	}
	settings = resolveSettings(paths, StartArgs{ManualZoom: &on})
	if !settings.ManualZoom {
		t.Error("manual zoom should stay on for a cursor-free take")
	}

	settings = resolveSettings(paths, StartArgs{ManualZoom: &off})
	if settings.ManualZoom {
		t.Error("manual zoom off argument was ignored")
	}
}

func TestCursorFlagOverridesTheStoredSetting(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	on, off := "on", "off"

	if err := config.SaveSettings(paths, config.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if settings := resolveSettings(paths, StartArgs{Cursor: &off}); settings.Cursor {
		t.Error("--cursor off should override the stored on setting")
	}

	stored := config.DefaultSettings()
	stored.Cursor = false
	if err := config.SaveSettings(paths, stored); err != nil {
		t.Fatal(err)
	}
	if settings := resolveSettings(paths, StartArgs{Cursor: &on}); !settings.Cursor {
		t.Error("--cursor on should override the stored off setting")
	}
}

func TestPolarisPresentFromSysfs(t *testing.T) {
	root := t.TempDir()
	device := filepath.Join(root, "0000:01:00.0")
	if err := os.MkdirAll(device, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(device, "vendor"), []byte("0x1002\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(device, "device"), []byte("0x67df\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !polarisPresent(root) {
		t.Error("Polaris device was not detected")
	}
	if err := os.WriteFile(filepath.Join(device, "device"), []byte("0x73df\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if polarisPresent(root) {
		t.Error("non-Polaris device was detected")
	}
	if polarisPresent(filepath.Join(root, "missing")) {
		t.Error("missing sysfs root was detected")
	}
}

func TestUniqueBundleAvoidsAnExistingDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	first, err := uniqueBundle(dir, "Demo")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(first) != dir || filepath.Ext(first) != ".reel" {
		t.Fatalf("unexpected first name: %s", first)
	}
	if info, err := os.Stat(first); err != nil || !info.IsDir() {
		t.Fatalf("reserved bundle %s is not a directory: %v", first, err)
	}
	second, err := uniqueBundle(dir, "Demo")
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("an existing bundle name was reused")
	}
	if !strings.Contains(filepath.Base(second), "-2.reel") {
		t.Errorf("second name = %s, want a -2 suffix", second)
	}
}

func TestUniqueBundleReservesConcurrentNames(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	const count = 16
	results := make(chan string, count)
	errs := make(chan error, count)
	var wait sync.WaitGroup
	for range count {
		wait.Add(1)
		go func() {
			defer wait.Done()
			name, err := uniqueBundle(dir, "Demo")
			if err != nil {
				errs <- err
				return
			}
			results <- name
		}()
	}
	wait.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("uniqueBundle: %v", err)
	}
	seen := map[string]bool{}
	for name := range results {
		if seen[name] {
			t.Fatalf("uniqueBundle returned %s twice", name)
		}
		seen[name] = true
		if info, err := os.Stat(name); err != nil || !info.IsDir() {
			t.Fatalf("bundle %s was not reserved as a directory: %v", name, err)
		}
	}
	if len(seen) != count {
		t.Fatalf("reserved %d bundles, want %d", len(seen), count)
	}
}

func TestResolveSettingsDefaultsTo1080p60AndKeepsStoredChoices(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	settings := resolveSettings(paths, StartArgs{})
	if settings.Resolution != "1920x1080" || settings.FPS != 60 {
		t.Fatalf("defaults = %s %d fps, want 1920x1080 60 fps", settings.Resolution, settings.FPS)
	}

	stored := config.DefaultSettings()
	stored.Resolution = "0x0"
	stored.FPS = 120
	if err := config.SaveSettings(paths, stored); err != nil {
		t.Fatal(err)
	}
	settings = resolveSettings(paths, StartArgs{})
	if settings.Resolution != "0x0" || settings.FPS != 120 {
		t.Fatalf("stored choices = %s %d fps, want 0x0 120 fps", settings.Resolution, settings.FPS)
	}
}

func TestResolveSettingsExplicitEmptyValuesClearStoredChoices(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_VIDEOS_DIR", "")
	paths := platform.ForTest(root)
	stored := config.DefaultSettings()
	stored.DesktopDevice = "sink.old"
	stored.MicrophoneDevice = "mic.old"
	stored.Webcam = "small"
	stored.WebcamDevice = "/dev/video2"
	stored.Countdown = 5
	stored.FPS = 120
	stored.Quality = "low"
	stored.ExportQuality = "social"
	stored.Codec = "hevc"
	stored.Resolution = "3840x2160"
	stored.OutputDir = filepath.Join(root, "OldRecordings")
	stored.FilenamePrefix = "Old"
	if err := config.SaveSettings(paths, stored); err != nil {
		t.Fatal(err)
	}

	empty := ""
	settings := resolveSettings(paths, StartArgs{
		DesktopDevice:    &empty,
		MicrophoneDevice: &empty,
		Webcam:           &empty,
		WebcamDevice:     &empty,
		Countdown:        &empty,
		FPS:              &empty,
		Quality:          &empty,
		ExportQuality:    &empty,
		Codec:            &empty,
		Resolution:       &empty,
		OutputDir:        &empty,
		FilenamePrefix:   &empty,
	})
	if settings.DesktopDevice != "" || settings.EffectiveDesktopDevice() != "default_output" {
		t.Errorf("desktop device = %q / %q, want cleared default", settings.DesktopDevice, settings.EffectiveDesktopDevice())
	}
	if settings.MicrophoneDevice != "" || settings.EffectiveMicrophoneDevice() != "default_input" {
		t.Errorf("microphone device = %q / %q, want cleared default", settings.MicrophoneDevice, settings.EffectiveMicrophoneDevice())
	}
	if settings.Webcam != "off" || settings.WebcamDevice != "" {
		t.Errorf("webcam = %q device = %q, want off with no device", settings.Webcam, settings.WebcamDevice)
	}
	if settings.Countdown != 0 || settings.FPS != 60 {
		t.Errorf("countdown/fps = %d/%d, want 0/60 defaults", settings.Countdown, settings.FPS)
	}
	if settings.Quality != "very_high" || settings.ExportQuality != "social" ||
		settings.Codec != "auto" || settings.Resolution != config.DefaultResolution {
		t.Errorf("choices = quality %q export %q codec %q resolution %q, want defaults",
			settings.Quality, settings.ExportQuality, settings.Codec, settings.Resolution)
	}
	if settings.OutputDir != platform.DefaultOutputDir() || settings.FilenamePrefix != "" {
		t.Errorf("output = %q prefix = %q, want default folder and empty prefix",
			settings.OutputDir, settings.FilenamePrefix)
	}

	// An omitted flag keeps the stored value; only an explicit empty clears it.
	kept := resolveSettings(paths, StartArgs{MicrophoneDevice: nil})
	if kept.MicrophoneDevice != "mic.old" || kept.OutputDir != filepath.Join(root, "OldRecordings") {
		t.Errorf("omitted flags lost stored values: device=%q output=%q", kept.MicrophoneDevice, kept.OutputDir)
	}
}
