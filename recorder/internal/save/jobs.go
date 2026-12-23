package save

import (
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
)

// SpawnFinalize starts the internal save pass without keeping the caller
// alive. It returns the child's pid. The job record, not the spawning command,
// owns the work from here.
func (s *Service) SpawnFinalize(args FinalizeArgs) (int, error) {
	argv := []string{
		"__finalize",
		"--file", args.File,
		"--output", args.Output,
		"--preview", args.Preview,
		"--trim-start", strconv.FormatFloat(args.TrimStart, 'f', 3, 64),
		"--started-at", strconv.FormatInt(args.StartedAt, 10),
		"--target", args.Target,
		"--target-kind", args.TargetKind,
		"--target-label", args.TargetLabel,
	}
	if args.ManualZoomRigid {
		argv = append(argv, "--manual-zoom-rigid")
	}
	if args.Telemetry != "" {
		argv = append(argv, "--telemetry", args.Telemetry)
	}
	if args.Job != "" {
		argv = append(argv, "--job", args.Job)
	}
	if args.Notification != "" {
		argv = append(argv, "--notification", args.Notification)
	}
	if args.NoTelemetry {
		argv = append(argv, "--no-telemetry")
	}
	if len(args.Pauses) > 0 {
		pauses, err := json.Marshal(args.Pauses)
		if err != nil {
			return 0, err
		}
		argv = append(argv, "--pauses", string(pauses))
	}
	if args.Keys != "" {
		argv = append(argv, "--keys", args.Keys)
	}
	if args.Zoom != "" {
		argv = append(argv, "--zoom", args.Zoom)
	}
	if args.AudioDesktop {
		argv = append(argv, "--audio-desktop")
	}
	if args.AudioMic {
		argv = append(argv, "--audio-mic")
	}
	if args.AudioDevice != "" {
		argv = append(argv, "--audio-device", args.AudioDevice)
	}
	if args.Quality != "" {
		argv = append(argv, "--quality", args.Quality)
	}
	if args.Resolution != "" {
		argv = append(argv, "--resolution", args.Resolution)
	}
	if args.ExportQuality != "" {
		argv = append(argv, "--export-quality", args.ExportQuality)
	}
	if args.FPS > 0 {
		argv = append(argv, "--fps", strconv.FormatInt(args.FPS, 10))
	}
	if args.Cursor {
		argv = append(argv, "--cursor")
	}
	if args.OpenEditor {
		argv = append(argv, "--open-editor")
	}
	if args.RenderAfterTake {
		argv = append(argv, "--render-after-take")
	}
	argv = append(argv,
		"--monitor", args.Monitor,
		"--backend", args.Backend,
		"--started-us", strconv.FormatInt(args.StartedUS, 10),
		"--stopped-us", strconv.FormatInt(args.StoppedUS, 10),
		"--first-frame-us", strconv.FormatInt(args.FirstFrameUS, 10),
		"--overlay-exclusion", args.OverlayExclusion,
	)
	return s.spawnDetached(argv)
}

// spawnDetached runs this binary in a child that outlives the caller, with its
// output in the take log.
func (s *Service) spawnDetached(argv []string) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	logFile, err := os.OpenFile(s.paths.Log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()

	cmd := exec.Command(exe, argv...)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	go func() {
		_ = cmd.Wait()
	}()
	return pid, nil
}
