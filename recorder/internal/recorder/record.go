package recorder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/capture"
	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/history"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/process"
	"github.com/omacom/reel/internal/project"
	"github.com/omacom/reel/internal/save"
	"github.com/omacom/reel/internal/state"
	"github.com/omacom/reel/internal/status"
	"github.com/omacom/reel/internal/webcam"
	"github.com/omacom/reel/internal/zoom"
)

// Service owns capture start/stop and the take run for one runtime layout.
type Service struct {
	paths  platform.Paths
	status *status.Service
	zoom   *zoom.Service
	webcam *webcam.Service
	save   *save.Service
}

func New(
	paths platform.Paths,
	statusSvc *status.Service,
	zoomSvc *zoom.Service,
	webcamSvc *webcam.Service,
	saveSvc *save.Service,
) *Service {
	return &Service{
		paths:  paths,
		status: statusSvc,
		zoom:   zoomSvc,
		webcam: webcamSvc,
		save:   saveSvc,
	}
}

func (s *Service) logf(format string, args ...any) {
	platform.Log(s.paths, fmt.Sprintf(format, args...))
}

func (s *Service) debugf(format string, args ...any) {
	platform.Debugf(format, args...)
}

func (s *Service) notify(urgency, message string) {
	platform.Notify("Reel", message, urgency)
}

// StartArgs carries the flags for `reel start` and `reel toggle`. A nil
// pointer means the flag was not given, which is different from an explicit
// empty value.
type StartArgs struct {
	Target           *string
	DesktopAudio     *string
	MicrophoneAudio  *string
	DesktopDevice    *string
	MicrophoneDevice *string

	Webcam         *string
	WebcamDevice   *string
	Countdown      *string
	FPS            *string
	Quality        *string
	ExportQuality  *string
	Codec          *string
	Resolution     *string
	OutputDir      *string
	FilenamePrefix *string
	ManualZoom     *string
	Cursor         *string
	ZoomMax        *float64
	OpenEditor     *string
}

// AudioDevice is one capture device the active recorder can offer.
type AudioDevice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
}

// Start selects a target, then counts down and records without an
// intermediate step. It returns the take path once the encoder is live.
func (s *Service) Start(ctx context.Context, args StartArgs) (string, error) {
	settings := resolveSettings(s.paths, args)
	backends, err := s.requireTools()
	if err != nil {
		return "", err
	}
	if err := prepareOutputDir(settings.OutputDir); err != nil {
		return "", err
	}
	if _, err := s.startGuard(); err != nil {
		return "", err
	}
	owner, err := acquireTakeOwner(s.paths)
	if err != nil {
		s.failStart(err.Error())
		return "", err
	}
	defer owner.Close()
	// A crashed fallback take can leave its temporary audio mix loaded.
	s.CleanupAudio()

	// Wake the desktop-audio monitor before the picker opens.
	warmup := startAudioWarmup(settings)
	defer warmup.stop()
	// Only the GPU recorder writes the first-frame marker.
	gpuFirstFrameMarker := hasRecordingBackend(backends, backendGPU) && firstFrameMarkerSupported()

	// Check the audio devices before opening the picker, but only once the
	// "already busy" state is ruled out.
	if err := s.validateAudio(settings); err != nil {
		s.failStart(err.Error())
		return "", err
	}
	process.RestoreCursorMode(s.paths)

	choice, picked, err := s.chooseTarget(ctx, args)
	if err != nil {
		return "", err
	}
	if !picked {
		return "", nil
	}
	return s.runTake(ctx, settings, choice, warmup, backends, gpuFirstFrameMarker)
}

// startGuard claims a take, waiting for a finishing save to release the engine.
func (s *Service) startGuard() (state.Status, error) {
	return s.startGuardWithin(12 * time.Second)
}

func (s *Service) startGuardWithin(wait time.Duration) (state.Status, error) {
	// "finalizing" is the short encoder shutdown before the save job exists.
	// A record press during that beat waits for it instead of disabling the
	// button: the lock is released between checks so `stop` can finish.
	deadline := time.Now().Add(wait)
	for {
		lock, err := platform.Acquire(s.paths)
		if err != nil {
			return "", err
		}
		// Clear a dead job first so a crashed save cannot leave stale
		// bookkeeping beside the engine.
		s.status.Reconcile()
		current := state.LoadStateOrIdle(s.paths).Status
		if current == state.StatusRecording ||
			current == state.StatusPaused ||
			current == state.StatusStarting {
			_ = lock.Close()
			return "", errors.New("Reel is already busy. Stop the current take first.")
		}
		if current == state.StatusFinalizing {
			_ = lock.Close()
			if !time.Now().Before(deadline) {
				return "", errors.New("Reel is still finishing the last take. Try again in a moment.")
			}
			time.Sleep(100 * time.Millisecond)
		} else {
			// Claim the take while the lock is still held, so two closely
			// spaced presses cannot both run the picker and launch encoders.
			if err := platform.WritePID(s.paths.Starting, os.Getpid()); err != nil {
				_ = lock.Close()
				return "", err
			}
			if err := state.SaveState(s.paths, state.TakeState{
				Status:    state.StatusStarting,
				Stage:     "select",
				OwnerPID:  os.Getpid(),
				StartedAt: platform.NowSecs(),
			}); err != nil {
				_ = lock.Close()
				return "", err
			}
			platform.RemoveQuiet(s.paths.Cancel)
			_ = lock.Close()
			return current, nil
		}
	}
}

// chooseTarget resolves the chosen target. An explicit --target skips the
// picker; a process.Cancelled pick records nothing and returns picked=false.
func (s *Service) chooseTarget(ctx context.Context, options StartArgs) (capture.Choice, bool, error) {
	var choice capture.Choice
	var picked bool
	var err error
	if options.Target != nil {
		s.debugf("start: explicit target %s", *options.Target)
		choice, err = s.ResolveTarget(*options.Target)
		picked = err == nil
	} else {
		s.debugf("start: opening the capture picker")
		choice, picked, err = pickTargetChoice(ctx)
	}

	cancelled := func() (capture.Choice, bool, error) {
		_ = state.SaveState(s.paths, state.IdleState())
		platform.RemoveQuiet(s.paths.Starting)
		platform.RemoveQuiet(s.paths.Cancel)
		return capture.Choice{}, false, ctx.Err()
	}

	if err != nil {
		if ctx.Err() != nil {
			return cancelled()
		}
		s.logf("start: %v", err)
		_ = state.SaveState(s.paths, state.IdleState().WithError(err.Error()))
		platform.RemoveQuiet(s.paths.Starting)
		platform.RemoveQuiet(s.paths.Cancel)
		s.notify("critical", err.Error())
		return capture.Choice{}, false, err
	}
	if !picked {
		if ctx.Err() != nil {
			return cancelled()
		}
		s.logf("start: target selection process.Cancelled")
		_ = state.SaveState(s.paths, state.IdleState())
		platform.RemoveQuiet(s.paths.Starting)
		platform.RemoveQuiet(s.paths.Cancel)
		return capture.Choice{}, false, nil
	}
	if ctx.Err() != nil {
		return cancelled()
	}
	if process.Cancelled(s.paths) {
		_ = state.SaveState(s.paths, state.IdleState())
		platform.RemoveQuiet(s.paths.Starting)
		platform.RemoveQuiet(s.paths.Cancel)
		return capture.Choice{}, false, nil
	}
	s.debugf("start: picked %s", choice.Target)
	return choice, true, nil
}

// failStart returns the engine to idle with an error the panel can show.
func (s *Service) failStart(message string) {
	s.zoom.DisableRecordingZoom()
	_ = state.SaveState(s.paths, state.IdleState().WithError(message))
	platform.RemoveQuiet(s.paths.Starting)
	s.notify("critical", message)
	s.logf("error: %s", message)
}

// Toggle starts a recording, or stops the one in progress.
func (s *Service) Toggle(ctx context.Context, options StartArgs) (string, error) {
	current := state.LoadStateOrIdle(s.paths).Status
	if current == state.StatusStarting {
		lock, err := platform.Acquire(s.paths)
		if err != nil {
			return "", err
		}
		_ = platform.WriteAtomic(s.paths.Cancel, "")
		_ = platform.RunOK("pkill", "-x", "slurp")
		_ = state.SaveState(s.paths, state.IdleState())
		_ = lock.Close()
		return "", nil
	}
	if current == state.StatusRecording || current == state.StatusPaused {
		return s.Stop(false)
	}
	return s.Start(ctx, options)
}

func (s *Service) Pause() error {
	lock, err := platform.Acquire(s.paths)
	if err != nil {
		return err
	}
	defer lock.Close()

	current := state.LoadStateOrIdle(s.paths)
	if current.Status == state.StatusPaused {
		return nil
	}
	if !current.SupportsPause() {
		message := "This take is recording with the CPU fallback, which cannot pause."
		s.notify("critical", message)
		return errors.New(message)
	}
	if current.Status != state.StatusRecording || !platform.Alive(current.PID) {
		return errors.New("Reel is not recording.")
	}

	pausedUS := platform.MonotonicUS()
	if !sendPause(s.paths, true) && !platform.Kill(current.PID, platform.SIGUSR2) {
		s.notify("critical", "This recorder cannot pause.")
		return errors.New("This recorder cannot pause.")
	}

	current.Status = state.StatusPaused
	current.Paused = true
	current.PausedAt = platform.NowSecs()
	current.BeginPause(pausedUS)
	if err := state.SaveState(s.paths, current); err != nil {
		return err
	}
	s.zoom.DisableRecordingZoom()
	return nil
}

func (s *Service) Resume() error {
	lock, err := platform.Acquire(s.paths)
	if err != nil {
		return err
	}
	defer lock.Close()

	current := state.LoadStateOrIdle(s.paths)
	if current.Status == state.StatusRecording {
		return nil
	}
	if !current.SupportsPause() {
		message := "This take is recording with the CPU fallback, which cannot pause."
		s.notify("critical", message)
		return errors.New(message)
	}
	if current.Status != state.StatusPaused || !platform.Alive(current.PID) {
		return errors.New("Reel is not paused.")
	}

	if !sendPause(s.paths, false) && !platform.Kill(current.PID, platform.SIGUSR2) {
		s.notify("critical", "This recorder cannot resume.")
		return errors.New("This recorder cannot resume.")
	}

	resumedUS := platform.MonotonicUS()
	now := platform.NowSecs()
	current.Status = state.StatusRecording
	current.Paused = false
	current.PausedTotal += now - current.PausedAt
	current.PausedAt = 0
	current.EndPause(resumedUS)
	if err := state.SaveState(s.paths, current); err != nil {
		return err
	}

	if settings := current.Settings; settings != nil && settings.ManualZoom {
		follow := current.TargetKind == "monitor"
		push := pushCameraForTake(follow, *settings)
		s.zoom.EnableRecordingZoom(settings.ManualZoomMax(), follow, push)
	}
	return nil
}

// TogglePause flips between paused and recording.
func (s *Service) TogglePause() error {
	current := state.LoadStateOrIdle(s.paths).Status
	if current == state.StatusPaused {
		return s.Resume()
	}
	if current == state.StatusRecording {
		return s.Pause()
	}
	return errors.New("Reel is not recording.")
}

// Stop stops the take and hands it to the save pass, or discards it. It returns
// the saved take's path so the CLI, not the engine, prints it.
func (s *Service) Stop(discard bool) (string, error) {
	lock, err := platform.Acquire(s.paths)
	if err != nil {
		return "", err
	}

	current := state.LoadStateOrIdle(s.paths)
	if current.StoppedUS == 0 {
		current.StoppedUS = platform.MonotonicUS()
	}
	output := strings.TrimSpace(current.Output)
	startedAt := current.StartedAt
	if startedAt == 0 {
		startedAt = platform.NowSecs()
	}
	trimStart := current.TrimStart

	if current.Status == state.StatusStarting {
		_ = platform.WriteAtomic(s.paths.Cancel, "")
		_ = platform.RunOK("pkill", "-x", "slurp")
		s.zoom.DisableRecordingZoom()
		_ = lock.Close()
		return "", nil
	}
	if current.Status != state.StatusRecording && current.Status != state.StatusPaused {
		s.zoom.DisableRecordingZoom()
		_ = lock.Close()
		return "", errors.New("Reel is not recording.")
	}
	current.EndPause(current.StoppedUS)
	if platform.IsRegularFile(current.File) && !discard {
		current.Status = state.StatusFinalizing
		current.FinalizeAt = platform.NowSecs()
		current.FinalizePID = 0
		_ = state.SaveState(s.paths, current)
	}
	_ = lock.Close()

	platform.Kill(current.PID, platform.SIGINT)
	s.zoom.DisableRecordingZoom()
	if !process.WaitForExit(current.PID, 8*time.Second) {
		s.logf("stop: encoder ignored platform.SIGINT, escalating to platform.SIGKILL")
		platform.Kill(current.PID, platform.SIGKILL)
	}
	// The take owner closes the telemetry/keyboard/zoom listeners and cleans
	// the shared runtime paths after the encoder exits. Wait for it before
	// snapshotting them or publishing idle, so a quick next take cannot race
	// the old cleanup. A same-process stop (context cancellation inside
	// runTake) has already closed its listeners before calling Stop.
	if current.OwnerPID > 0 && current.OwnerPID != os.Getpid() {
		if !waitForTakeOwner(s.paths, 12*time.Second) {
			s.logf("stop: take owner did not finish cleanup")
		}
	}

	process.RestoreCursorMode(s.paths)
	stopCameraProcess(s.paths)
	s.webcam.CleanupWebcam()
	s.CleanupAudio()
	platform.RemoveQuiet(s.paths.PIDFile)
	platform.RemoveQuiet(s.paths.Socket)

	if discard {
		if err := removeDiscardedTake(s.paths, current, output); err != nil {
			message := fmt.Sprintf("The take was discarded, but its files could not be removed: %v", err)
			s.logf("discard: %s", message)
			_ = state.SaveState(s.paths, state.IdleState().WithError(message))
			s.notify("critical", message)
			return "", errors.New(message)
		}
		_ = state.SaveState(s.paths, state.IdleState())
		return "", nil
	}

	if current.File == "" || !platform.IsRegularFile(current.File) {
		message := "The recording did not produce a file."
		_ = state.SaveState(s.paths, state.IdleState().WithError(message))
		platform.RemoveQuiet(s.paths.Starting)
		platform.RemoveQuiet(s.paths.Cancel)
		s.notify("critical", message)
		return "", errors.New(message)
	}

	if info, err := os.Stat(current.File); err == nil && info.Size() == 0 {
		message := "The recording produced an empty file."
		_ = state.SaveState(s.paths, state.IdleState().WithError(message))
		platform.RemoveQuiet(s.paths.Starting)
		platform.RemoveQuiet(s.paths.Cancel)
		s.notify("critical", message)
		return "", errors.New(message)
	}

	// Older state files predate the `output` field. A countdown take from
	// that version recorded straight into the ordinary name, so an engine
	// upgrade landing mid-take must move the raw capture aside before any
	// fallible save pass.
	captureFile, outputFile, err := resolveCapturePaths(s.paths, current.File, output, trimStart)
	if err != nil {
		message := fmt.Sprintf(
			"The countdown capture could not be quarantined before saving: %v. "+
				"The original file is kept at the recorded path and withheld from history "+
				"and sharing until it can be moved aside.", err,
		)
		_ = state.SaveState(s.paths, current.IdleKeepingCapture(message))
		platform.RemoveQuiet(s.paths.Starting)
		platform.RemoveQuiet(s.paths.Cancel)
		s.notify("critical", message)
		return "", err
	}

	// Register the save before spawning it. The job record outlives this
	// command, and a new take may start while several of these run together.
	jobID, jobErr := history.CreateSave(s.paths, captureFile, outputFile, trimStart, startedAt)
	if jobErr != nil {
		jobID = ""
	}
	// The runtime telemetry file is cleared by the next take, so the save pass
	// gets its own copy.
	parsedTelemetry := ""
	if jobID != "" && current.Telemetry && platform.IsRegularFile(s.paths.SessionTelemetry) {
		if snapshot, ok := history.SnapshotTelemetry(s.paths, jobID); ok {
			parsedTelemetry = snapshot
		}
	}
	keysSnapshot := ""
	if jobID != "" && platform.IsRegularFile(s.paths.SessionKeys) {
		if snapshot, ok := history.SnapshotKeys(s.paths, jobID); ok {
			keysSnapshot = snapshot
		}
	}
	zoomSnapshot := ""
	if jobID != "" && platform.IsRegularFile(s.paths.SessionZoom) {
		if snapshot, ok := history.SnapshotZoom(s.paths, jobID); ok {
			zoomSnapshot = snapshot
		}
	}

	// The finalize child renders a preview from the raw capture before its
	// save pass, so a failed or interrupted save still leaves a thumbnail.
	preview := s.paths.PreviewPath(outputFile)

	audioDesktop, audioMic, audioDevice := current.DesktopAudio, current.MicrophoneAudio, ""
	openEditor := false
	manualZoomRigid := false
	quality, resolution, exportQuality := "", "", ""
	firstFrameUS := current.FirstFrameUS
	cursor := current.Cursor
	if firstFrameUS == 0 {
		firstFrameUS = current.StartedUS
	}
	if settings := current.Settings; settings != nil {
		audioDesktop = settings.DesktopAudio
		audioMic = settings.MicrophoneAudio
		audioDevice = settings.MicrophoneDevice
		openEditor = settings.OpenEditor
		manualZoomRigid = manualZoomRigidForTake(settings, current)
		quality = settings.Quality
		resolution = settings.Resolution
		exportQuality = config.NormalizeExportQuality(settings.ExportQuality, settings.Quality)
	}

	jobPID, spawnErr := s.save.SpawnFinalize(save.FinalizeArgs{
		File:             captureFile,
		Output:           outputFile,
		Preview:          preview,
		TrimStart:        trimStart,
		StartedAt:        startedAt,
		Target:           current.Target,
		TargetKind:       current.TargetKind,
		TargetLabel:      current.TargetLabel,
		Telemetry:        parsedTelemetry,
		Zoom:             zoomSnapshot,
		Job:              jobID,
		ManualZoomRigid:  manualZoomRigid,
		Keys:             keysSnapshot,
		Monitor:          current.Monitor,
		Backend:          current.Backend,
		StartedUS:        current.StartedUS,
		StoppedUS:        current.StoppedUS,
		FirstFrameUS:     firstFrameUS,
		Pauses:           current.Pauses,
		AudioDesktop:     audioDesktop,
		AudioMic:         audioMic,
		AudioDevice:      audioDevice,
		Quality:          quality,
		Resolution:       resolution,
		ExportQuality:    exportQuality,
		Cursor:           cursor,
		OpenEditor:       openEditor,
		OverlayExclusion: "fallback",
	})
	if spawnErr == nil {
		if jobID != "" {
			history.SetJobPID(s.paths, jobID, jobPID)
		}
		s.logf("stop: save job %d for %s", jobPID, outputFile)
	} else {
		if jobID != "" {
			history.RemoveJob(s.paths, jobID)
		}
		s.logf("stop: cannot spawn save job: %v", spawnErr)
		message := "The take was captured, but the save job could not start."
		if outputFile != captureFile {
			message = fmt.Sprintf("The take could not be saved. Untrimmed footage is at %s.", captureFile)
		}
		_ = state.SaveState(s.paths, state.IdleState().WithError(message))
		s.notify("critical", message)
	}

	// The encoder is gone and the job owns the rest. Release the engine so the
	// next take can start; the save keeps running in its own process.
	if lock, err := platform.Acquire(s.paths); err == nil {
		if takeState, ok := state.LoadState(s.paths); ok && takeState.Status == state.StatusFinalizing {
			_ = state.SaveState(s.paths, state.IdleState())
		}
		_ = lock.Close()
	}
	platform.RemoveQuiet(s.paths.Starting)
	platform.RemoveQuiet(s.paths.Cancel)
	return outputFile, nil
}

// manualZoomRigidForTake matches the camera the live take actually used.
// Portal captures keep the detached camera regardless of zoomFollow, so its
// saved manual zoom must not be centred rigidly by the editor.
func manualZoomRigidForTake(settings *config.Settings, current state.TakeState) bool {
	if settings == nil || !settings.ManualZoom || !settings.FollowPointer {
		return false
	}
	return current.TargetKind != "portal" && current.Target != "portal"
}

// resolveCapturePaths resolves the raw capture and final output for a take
// stopped by possibly newer code.
func resolveCapturePaths(paths platform.Paths, file, output string, trimStart float64) (string, string, error) {
	output = strings.TrimSpace(output)
	inPlace := output == "" || output == file

	if trimStart > 0 && inPlace && file != "" && !platform.IsUntrimmed(file) {
		quarantined, err := state.QuarantineCaptureLedger(paths, file)
		if err != nil {
			return "", "", fmt.Errorf("cannot move %s out of the ordinary take list: %w", file, err)
		}
		if output == "" {
			output = file
		}
		return quarantined, output, nil
	}

	if output == "" {
		if platform.IsUntrimmed(file) {
			return file, platform.TrimmedPath(file), nil
		}
		return file, file, nil
	}
	return file, output, nil
}

// removeDiscardedTake clears the artifacts of a discarded take. A bundle is
// removed as a whole directory after its writers have stopped, including the
// camera track and metadata beside the screen capture.
func removeDiscardedTake(paths platform.Paths, current state.TakeState, output string) error {
	bundleDir := ""
	if candidate := strings.TrimSpace(output); candidate != "" && bundle.IsBundle(candidate) {
		bundleDir = candidate
	} else if current.File != "" {
		if candidate := filepath.Dir(current.File); bundle.IsBundle(candidate) {
			bundleDir = candidate
		}
	}
	if bundleDir != "" {
		removeTakePreviews(paths, bundleDir)
		removeTakePreviews(paths, current.File)
		if err := os.RemoveAll(bundleDir); err != nil {
			return fmt.Errorf("cannot remove %s: %w", bundleDir, err)
		}
		return nil
	}
	if current.File != "" {
		removeTakeArtifacts(paths, current.File)
	}
	if output != "" && output != current.File {
		removeTakeArtifacts(paths, output)
	}
	return nil
}

func removeTakePreviews(paths platform.Paths, path string) {
	if path == "" {
		return
	}
	platform.RemoveQuiet(paths.PreviewPath(path))
	platform.RemoveQuiet(paths.CachePreviewPath(path))
	platform.RemoveQuiet(platform.LegacyPreviewPath(path))
}

// removeTakeArtifacts removes every artifact Reel keeps for a take: the
// capture, its sidecars, cached previews, and an old in-folder preview.
func removeTakeArtifacts(paths platform.Paths, path string) {
	stem := strings.TrimSuffix(path, filepath.Ext(path))
	ext := filepath.Ext(path)
	platform.RemoveQuiet(path)
	platform.RemoveQuiet(path + ".ts")
	platform.RemoveQuiet(platform.TelemetryPath(path))
	platform.RemoveQuiet(project.ProjectPath(path))
	platform.RemoveQuiet(platform.LegacyTelemetryPath(path))
	platform.RemoveQuiet(project.LegacyProjectPath(path))
	platform.RemoveQuiet(stem + ".zoom.json")
	removeTakePreviews(paths, path)
	platform.RemoveQuiet(fmt.Sprintf("%s-processed.%s", stem, strings.TrimPrefix(ext, ".")))
	_ = os.Remove(platform.SidecarDir(path))
}
