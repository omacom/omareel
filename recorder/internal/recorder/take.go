package recorder

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/capture"
	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/process"
	"github.com/omacom/reel/internal/state"
	"github.com/omacom/reel/internal/telemetry"
	webcampkg "github.com/omacom/reel/internal/webcam"
	zoompkg "github.com/omacom/reel/internal/zoom"
)

// sendPause writes one pause/resume request to the recorder's socket and reads
// just the reply line.
func sendPause(paths platform.Paths, paused bool) bool {
	conn, err := net.Dial("unix", paths.Socket)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
	payload := fmt.Sprintf("{\"id\":1,\"name\":\"set-paused\",\"data\":%t}\n", paused)
	if _, err := conn.Write([]byte(payload)); err != nil {
		return false
	}
	reply, _ := bufio.NewReader(conn).ReadString('\n')
	return strings.Contains(reply, "\"result\":\"ok\"")
}

// writeTakeState writes a take state while ignoring a lock timeout, matching
// the recorder's best-effort state updates.
func writeTakeState(paths platform.Paths, takeState state.TakeState) {
	if lock, err := platform.Acquire(paths); err == nil {
		defer lock.Close()
	}
	_ = state.SaveState(paths, takeState)
}

// launchedTake is a recorder that really produced a frame, plus the clocks its
// telemetry listener needs.
type launchedTake struct {
	waiter        *process.Waiter
	backend       encBackend
	pid           int
	t0            time.Time
	t0ns          uint64
	firstFrameUS  uint64
	hasFirstFrame bool
	estimate      float64
}

// runTake counts down, starts the webcam, launches the encoder, and moves to
// recording only after the encoder really captured its first frame.
func (s *Service) runTake(ctx context.Context, settings *config.Settings, choice capture.Choice, warmup *audioWarmup, backends []encBackend, gpuFirstFrameMarker bool) (string, error) {
	target := choice.Target
	// Freeze the editor's cursor visibility with the take before the capture
	// forces its own cursor-free stream.
	editorCursor := settings.Cursor
	if target == "portal" && !hasRecordingBackend(backends, backendGPU) {
		message := "Portal capture needs gpu-screen-recorder. The CPU fallback can record a monitor or an area instead."
		s.failStart(message)
		return "", errors.New(message)
	}
	if err := s.ValidateTarget(target); err != nil {
		s.failStart(err.Error())
		return "", err
	}
	// A portal fallback has a warning the picker never got to show, because
	// the panel closes before recording.
	if choice.Kind == "portal" && choice.Warning != "" {
		s.notify("normal", "This output has no KMS connector, so Reel records through the system portal picker.")
	}

	takeState := state.TakeState{
		Status:        state.StatusStarting,
		Stage:         "prepare",
		Target:        target,
		TargetKind:    choice.Kind,
		TargetLabel:   choice.Label,
		TargetWarning: choice.Warning,
		Monitor:       choice.Monitor,
		Settings:      settings,
		Cursor:        editorCursor,
		OwnerPID:      os.Getpid(),
		StartedAt:     platform.NowSecs(),
	}
	writeTakeState(s.paths, takeState)

	platform.RemoveQuiet(s.paths.Cancel)

	// Every take is a .reel bundle. It records the camera as its own track
	// with ffmpeg; a preview overlay would hold the V4L2 device and prevent
	// that capture on single-owner cameras.
	if process.Cancelled(s.paths) {
		s.webcam.CleanupWebcam()
		_ = state.SaveState(s.paths, state.IdleState())
		platform.RemoveQuiet(s.paths.Starting)
		platform.RemoveQuiet(s.paths.Cancel)
		return "", nil
	}

	// The editor draws its own pointer from input.jsonl, so the capture has
	// none. Manual zoom stays live: the compositor magnifies the screen and
	// the bundle records that, while input.jsonl maps every pointer event
	// into the magnified frame. The click ring is the editor's; the resolved
	// choice still picks the zoom camera that keeps their click positions
	// exact.
	settings.Cursor = false
	// The plugin keeps the live pointer out of every captured buffer. Load it
	// before any capture; a manual-zoom take cannot be cursor-free without it.
	pluginErr := process.EnsureCapturePlugin(s.paths)
	pluginExcludesCursor := pluginErr == nil && process.CapturePluginExcludesCursor()
	if settings.ManualZoom && pluginErr != nil {
		s.logf("zoom: %v", pluginErr)
		switch {
		case errors.Is(pluginErr, process.ErrCapturePluginMissing):
			s.notify("normal", "Manual zoom is off for this take: the Reel Hyprland capture plugin is not installed.")
		case errors.Is(pluginErr, process.ErrCapturePluginLoad):
			s.notify("normal", "Manual zoom is off for this take: the Reel Hyprland capture plugin failed to load; restart Hyprland or see the Reel log.")
		default:
			s.notify("normal", "Manual zoom is off for this take: "+pluginErr.Error()+".")
		}
		settings.ManualZoom = false
	}
	// The compositor's software cursor under zoom is only clean when the
	// recorder reads the screencopy/mirror path. A monitor take uses gsr's
	// portal capture for manual zoom when that monitor already has a saved
	// portal source; Reel never opens the system screen-share picker on its
	// own. Direct monitor takes without a saved source record at 1x. Region and
	// window takes stay at 1x. The CPU fallback has no portal capture path, so
	// do not let manual zoom block it.
	portalToken := s.paths.PortalTokenFor(choice.Monitor)
	portalCapture := portalCaptureForMonitor(target, settings, portalToken)
	zoomCapture := portalCapture || target == "portal"
	if !hasRecordingBackend(backends, backendGPU) {
		s.disableManualZoomForCPUFallback(target, settings, &zoomCapture)
	}
	if settings.ManualZoom && !zoomCapture {
		s.logf("zoom: manual zoom is off for %s: no saved portal source", target)
		settings.ManualZoom = false
	}
	// The live webcam preview is a `reel-` layer surface; the capture plugin
	// keeps it on the display while omitting it from compositor captures. The
	// direct gpu-screen-recorder monitor path reads KMS instead of the
	// composited scene, so a webcam take outside the portal uses wf-recorder's
	// screencopy path when available. If it cannot start, the preview is
	// hidden before the direct encoder launches rather than baked into the take.
	livePreview := false
	if settings.Webcam != "off" && settings.Webcam != "" {
		if pluginErr != nil {
			s.logf("webcam: live preview needs the Reel capture plugin; recording the camera track without an on-screen preview")
		} else if portalCapture || target == "portal" {
			livePreview = true
		} else if directWebcamPreview(backends) {
			// The CPU recorder's screencopy path keeps the live preview out of
			// the capture. Only choose it when the GPU recorder is absent; with
			// both installed, keep the GPU recorder for pause and resolution
			// cap and record the camera track without a live preview.
			livePreview = true
		} else {
			s.logf("webcam: direct GPU capture has no live preview; recording the camera track without it")
		}
	}
	bundleDir, err := uniqueBundle(settings.RecordingsDir(), settings.FilenamePrefix)
	if err != nil {
		message := fmt.Sprintf("cannot create the recording bundle: %v", err)
		s.failStart(message)
		return "", errors.New(message)
	}
	file := filepath.Join(bundleDir, "screen.mp4")
	captureFile := platform.CapturePath(file)
	// Always record into a hidden capture name. The save pass publishes the
	// bundle only after the camera and audio pass.
	takeState.File = captureFile
	takeState.Output = bundleDir
	firstFrame := ""
	if gpuFirstFrameMarker {
		firstFrame = captureFile + ".ts"
	}
	captureFPS := settings.FPS

	var cameraRecorder *bundle.CameraRecorder
	if settings.Webcam != "off" {
		if device, ok := s.webcam.Device(settings.WebcamDevice); ok {
			cameraRecorder = bundle.StartCamera(bundle.CameraSpec{
				Dir:      bundleDir,
				Device:   device,
				Height:   int(settings.WebcamHeight),
				FPS:      30,
				Rotation: int(settings.WebcamRotation),
				Flip:     settings.WebcamFlip,
				Shape:    settings.WebcamShape,
				Radius:   settings.WebcamRadius,
				Size:     bundle.CameraSizeFraction(settings.Webcam),
				PIDPath:  s.paths.CameraPID,
				Preview:  livePreview,
			}, s.logf)
			if cameraRecorder != nil && livePreview {
				info := cameraRecorder.PreviewInfo()
				if !s.webcam.StartPreview(target, choice.Monitor, webcampkg.PreviewStyle{
					Size:           info.Size,
					Shape:          info.Shape,
					Radius:         info.Radius,
					Rotation:       info.Rotation,
					FlipHorizontal: info.FlipHorizontal,
					Width:          info.Width,
					Height:         info.Height,
					Position:       info.Position,
				}, cameraRecorder.Preview()) {
					s.logf("webcam: live preview did not start; recording without it")
				}
			}
		} else {
			s.logf("camera: no camera is available; recording without the camera track")
		}
	}

	platform.ResetLog(s.paths)

	// Pointer telemetry always runs: the bundle's input.jsonl is what the editor
	// draws the pointer and clicks from. Resolve the native source geometry now
	// and apply the selected backend's encoded size once it has launched. A
	// portal target chooses its actual source after launch, so resolve that
	// from the compositor once the first frame exists.
	trackPointer := true
	var space *telemetry.CaptureSpace
	if trackPointer && target != "portal" {
		resolved, code := telemetry.ResolveCaptureSpace(target, choice.Kind, choice.Monitor, "")
		if code != "" {
			s.logf("telemetry: cannot map %s (%s); the take continues without pointer data", target, code.Code())
		} else {
			space = resolved
		}
	}
	telemetry.ClearTelemetry(s.paths)
	platform.RemoveQuiet(s.paths.SessionKeys)
	var prepared *telemetry.PreparedTelemetry
	if space != nil {
		prepared = telemetry.NewPreparedTelemetry(s.paths, space)
	}
	telemetryReady := prepared != nil && prepared.Available()
	if trackPointer && space != nil && !telemetryReady {
		s.logTelemetryUnavailable(prepared, space)
	}

	platform.RemoveQuiet(s.paths.Socket)
	platform.RemoveQuiet(s.paths.PIDFile)

	logFile, err := os.OpenFile(s.paths.Log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return "", fmt.Errorf("cannot open the Reel log: %w", err)
	}
	defer logFile.Close()

	// Wait for the audio monitor to resume before the encoder opens it.
	warmup.ready()

	// A bundle's first frame is its zero, so the countdown runs before the
	// encoder starts instead of being trimmed off afterwards.
	if settings.Countdown > 0 {
		seconds := settings.Countdown
		beginCountdown(s.paths, &takeState)
		cancelled := false
		for tick := seconds; tick > 0; tick-- {
			select {
			case <-ctx.Done():
				cancelled = true
			case <-time.After(time.Second):
			}
			if cancelled || process.Cancelled(s.paths) {
				break
			}
		}
		if cancelled || process.Cancelled(s.paths) {
			cameraRecorder.Stop()
			s.webcam.CleanupWebcam()
			s.CleanupAudio()
			_ = state.SaveState(s.paths, state.IdleState())
			platform.RemoveQuiet(s.paths.Starting)
			platform.RemoveQuiet(s.paths.Cancel)
			_ = os.RemoveAll(bundleDir)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", nil
		}
		// The encoder starts after the countdown, so the post-launch block
		// below must not run a second one.
		settings.Countdown = 0
		takeState.Stage = "prepare"
		writeTakeState(s.paths, takeState)
	}

	var hardwareCursor *process.HardwareCursorState
	lastError := ""
	var launched *launchedTake
	cpuEncoder := hasRecordingBackend(backends, backendGPU) && needsCPUEncoder()
	if cpuEncoder {
		s.logf("capture: AMD Polaris detected; encoding on the CPU to avoid a VCE hang")
	}
	var existingPortalSessions []process.ScreenCapture
	if target == "portal" {
		existingPortalSessions, _ = process.ScreenCaptures()
	}

	for _, backend := range backends {
		if backend == backendWF && target == "portal" {
			// Portal/screencopy is required for a cursor-free live zoom; the
			// wf-recorder fallback cannot capture through the portal.
			continue
		}
		if backend == backendWF {
			s.disableManualZoomForCPUFallback(target, settings, &zoomCapture)
		}
		if livePreview && !portalCapture && target != "portal" && backend != backendWF {
			s.webcam.CleanupWebcam()
			livePreview = false
			s.logf("webcam: wf-recorder did not start; hiding the live preview so the direct capture stays clean")
		}

		platform.RemoveQuiet(captureFile)
		platform.RemoveQuiet(captureFile + ".ts")

		var args []string
		marker := ""
		captureTarget := target
		if portalCapture && backend == backendGPU {
			captureTarget = "portal"
		}
		if backend == backendGPU {
			if captureTarget == "portal" {
				// The portal's screencast may include the pointer regardless of
				// gpu-screen-recorder's cursor flag. With a plugin that excludes
				// cursors the pointer is already kept out of the buffer; hide it
				// when the plugin is unavailable or is an older build without
				// cursor exclusion.
				if !pluginExcludesCursor {
					process.HideHyprlandCursor(s.paths)
				}
			} else if !settings.Cursor {
				hardwareCursor = process.ForceHardwareCursor(s.paths)
			}
			built, err := gpuCaptureArgs(settings, captureTarget, captureFile, s.paths.Socket, portalToken, firstFrame != "", cpuEncoder)
			if err != nil {
				return "", err
			}
			args = built
			marker = firstFrame
		} else if backend == backendWF {
			// wf-recorder always asks for the compositor's pointer. With a
			// cursor-excluding capture plugin the pointer is already kept out
			// of the buffer; hide it when the plugin is unavailable or cannot
			// exclude cursors.
			if !pluginExcludesCursor {
				process.HideHyprlandCursor(s.paths)
			}
			var desktop, microphone *string
			if settings.DesktopAudio {
				device := settings.EffectiveDesktopDevice()
				desktop = &device
			}
			if settings.MicrophoneAudio {
				device := settings.EffectiveMicrophoneDevice()
				microphone = &device
			}
			audio := wfAudio(s.paths, desktop, microphone)
			for _, side := range audio.missing {
				s.notify("normal", fmt.Sprintf("Recording without %s audio. The CPU fallback could not find that source.", side))
			}
			built, err := wfCaptureArgs(wfCapture{
				target:  target,
				fps:     captureFPS,
				codec:   settings.Codec,
				quality: settings.Quality,
				file:    captureFile,
				audio:   audio.device,
			})
			if err != nil {
				wfCleanupAudio(s.paths)
				lastError = err.Error()
				continue
			}
			args = built
		}

		executable := backend.executable()
		platform.Debugf("capture: launching %s for %s", executable, captureFile)
		cursorState := "off"
		if settings.Cursor {
			cursorState = "on"
		}
		telemetryState := "off"
		if telemetryReady {
			telemetryState = "on"
		}
		s.logf(
			"capture: backend=%s target=%s fps=%d cursor=%s telemetry=%s output=%s",
			backend.id(), target, captureFPS, cursorState, telemetryState, captureFile,
		)

		cmd := exec.Command(executable, args...)
		cmd.Stdin = nil
		cmd.Stdout = nil
		cmd.Stderr = logFile

		// T0 is the moment the encoder launches. Both T0 and every event use
		// CLOCK_MONOTONIC.
		t0, t0ns := telemetry.ClockStart()
		waiter, spawnErr := process.Start(cmd)
		if spawnErr != nil {
			lastError = fmt.Sprintf("%s did not start: %v", backend.id(), spawnErr)
			s.logf("capture: %s did not start: %v", backend.id(), spawnErr)
			s.discardAttempt(nil, backend, hardwareCursor, captureFile)
			continue
		}
		pid := waiter.PID()
		platform.Debugf("capture: recorder pid %d", pid)
		_ = platform.WritePID(s.paths.PIDFile, pid)

		// The recorder is running now, so the take has started even though its
		// first file can take a moment to appear.
		takeState.Stage = "warmup"
		takeState.PID = pid
		takeState.Backend = backend.id()
		takeState.CanPause = boolPtr(backend.canPause())
		takeState.Telemetry = telemetryReady
		takeState.StartedAt = platform.NowSecs()
		writeTakeState(s.paths, takeState)

		readyFile, firstFrameUS, hasFirstFrame := process.WaitForCaptureFile(ctx, s.paths, captureFile, marker, pid, 15*time.Second)
		readyAt := time.Now()
		// The encoder now owns the monitor; the warm-up stream is done.
		warmup.stop()

		// A stop during the warmup writes the cancel marker; the take never
		// got going, so tear it down quietly. A canceled context does the same.
		if ctx.Err() != nil || process.Cancelled(s.paths) {
			cameraRecorder.Stop()
			s.stopEarly(earlyTake{
				waiter:   waiter,
				cursor:   hardwareCursor,
				capture:  captureFile,
				file:     file,
				produced: readyFile,
			})
			_ = os.RemoveAll(bundleDir)
			_ = state.SaveState(s.paths, state.IdleState())
			platform.RemoveQuiet(s.paths.Starting)
			platform.RemoveQuiet(s.paths.Cancel)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", nil
		}

		if !readyFile {
			// No frame was captured, so there is nothing to flush; killing it
			// also avoids the GPU encoder's shutdown crash in this state.
			s.discardAttempt(waiter, backend, hardwareCursor, captureFile)
			lastError = fmt.Sprintf("%s did not produce a frame", backend.id())
			s.logf("capture: %s did not produce a frame; trying the next recorder", backend.id())
			continue
		}

		launched = &launchedTake{
			waiter:        waiter,
			backend:       backend,
			pid:           pid,
			t0:            t0,
			t0ns:          t0ns,
			firstFrameUS:  firstFrameUS,
			hasFirstFrame: hasFirstFrame,
			estimate:      readyAt.Sub(t0).Seconds(),
		}
		break
	}

	if launched == nil {
		cameraRecorder.Stop()
		s.stopEarly(earlyTake{cursor: hardwareCursor, capture: captureFile, file: file})
		_ = os.RemoveAll(bundleDir)
		detail := lastError
		if detail == "" {
			detail = "The recorder did not start"
		}
		message := fmt.Sprintf("%s. See %s", detail, s.paths.Log)
		s.failStart(message)
		return "", errors.New(message)
	}

	var portalSource process.ScreenCapture
	if target == "portal" && space == nil {
		space, portalSource = resolvePortalSpace(existingPortalSessions, choice.Monitor)
		if space != nil {
			if portalSource.ID != "" && portalSource.Kind == "window" {
				id := portalSource.ID
				space.SetPortalSource(func() (telemetry.PortalSource, bool) {
					current, ok := process.ScreenCaptureByID(id)
					if !ok {
						return telemetry.PortalSource{}, false
					}
					return portalTelemetrySource(current), true
				})
			}
			prepared = telemetry.NewPreparedTelemetry(s.paths, space)
			telemetryReady = prepared != nil && prepared.Available()
			if !telemetryReady {
				s.logTelemetryUnavailable(prepared, space)
			}
		} else {
			s.logf("telemetry: cannot identify the portal source; the take continues without pointer data")
		}
	}
	if space != nil {
		selected := space.WithResolution(telemetryResolution(launched.backend, settings.Resolution))
		space = &selected
	}

	// Telemetry's t=0 is the encoder launch; the video's t=0 is the first
	// frame. The GPU recorder states that moment in its marker; the CPU
	// fallback only has the file appearing as an estimate.
	firstFrameOffset := launched.estimate
	if launched.hasFirstFrame {
		firstFrameOffset = float64(launched.firstFrameUS)/1_000_000 - float64(launched.t0ns)/1_000_000_000
	}

	// The encoder is live. Start the listener when this take needs pointer data.
	var listener *telemetry.Listener
	if trackPointer {
		switch {
		case prepared != nil && space != nil && telemetryReady:
			listener = prepared.Start(*space, captureFPS, launched.t0, launched.t0ns)
			if listener == nil {
				s.logf("telemetry: listener did not start; the take has no pointer data")
			}
		case prepared != nil && space != nil:
			code, _ := prepared.ErrorCode()
			if code == "" {
				code = telemetry.SourceErrorNoDevice
			}
			prepared.RecordFailure(*space, captureFPS, code)
		case space != nil:
			telemetry.RecordUnavailable(s.paths, space, captureFPS, telemetry.SourceErrorUnsupportedTarget)
		default:
			placeholder := telemetry.UnsupportedCaptureSpace(choice.Kind, target, choice.Monitor)
			telemetry.RecordUnavailable(s.paths, &placeholder, captureFPS, telemetry.SourceErrorUnsupportedTarget)
		}
	}
	telemetryOn := listener != nil || platform.IsRegularFile(s.paths.SessionTelemetry)
	if listener != nil && firstFrameOffset >= 0 && platform.Finite(firstFrameOffset) {
		listener.NoteVideoStart(firstFrameOffset)
	}
	keyboard := bundle.StartKeyboard(s.paths, launched.t0ns)
	// The live zoom trace is independent of the pointer telemetry: a take can
	// have manual zoom keyframes even when evdev was not readable. A portal
	// window can move during the take, so record its rectangle beside samples.
	var zoomRegion zoompkg.TraceRegionFunc
	if portalSource.ID != "" && portalSource.Kind == "window" {
		id := portalSource.ID
		zoomRegion = func() (zoompkg.TraceRegion, bool) {
			current, ok := process.ScreenCaptureByID(id)
			if !ok {
				return zoompkg.TraceRegion{}, false
			}
			return portalTraceRegion(current)
		}
	}
	zoomTrace := zoompkg.StartTraceWithRegion(s.paths, zoomRegion)
	defer zoomTrace.Stop()
	takeState.StartedUS = int64(launched.t0ns / 1000)
	if launched.hasFirstFrame && launched.firstFrameUS > 0 {
		takeState.FirstFrameUS = int64(launched.firstFrameUS)
	}

	// The encoder is live now. Show the countdown against a running capture,
	// then trim those seconds from the file so the take starts at zero.
	trimStart := 0.0
	if settings.Countdown > 0 {
		takeState.PID = launched.pid
		takeState.Backend = launched.backend.id()
		takeState.CanPause = boolPtr(launched.backend.canPause())
		takeState.Telemetry = telemetryOn
		beginCountdown(s.paths, &takeState)

		cancelled := false
		for tick := settings.Countdown; tick > 0; tick-- {
			select {
			case <-ctx.Done():
				cancelled = true
			case <-time.After(time.Second):
			}
			if cancelled || process.Cancelled(s.paths) {
				break
			}
		}

		if cancelled || process.Cancelled(s.paths) {
			s.stopEarly(earlyTake{
				waiter:   launched.waiter,
				cursor:   hardwareCursor,
				capture:  captureFile,
				file:     file,
				produced: true,
			})
			stopListener(listener, "process.Cancelled", nil)
			cameraRecorder.Stop()
			_ = state.SaveState(s.paths, state.IdleState())
			platform.RemoveQuiet(s.paths.Starting)
			platform.RemoveQuiet(s.paths.Cancel)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", nil
		}

		trimStart = float64(settings.Countdown) + 0.1
	}
	recordingStartedAt := platform.NowSecs()

	takeState.Status = state.StatusRecording
	takeState.Stage = ""
	takeState.PID = launched.pid
	takeState.Backend = launched.backend.id()
	takeState.CanPause = boolPtr(launched.backend.canPause())
	takeState.Telemetry = telemetryOn
	takeState.Quality = settings.Quality
	takeState.Codec = settings.Codec
	takeState.DesktopAudio = settings.DesktopAudio
	takeState.MicrophoneAudio = settings.MicrophoneAudio
	takeState.Cursor = editorCursor
	takeState.Webcam = settings.Webcam
	takeState.FPS = captureFPS
	takeState.StartedAt = recordingStartedAt
	takeState.TrimStart = trimStart
	takeState.Paused = false
	takeState.PausedTotal = 0
	takeState.PausedAt = 0
	_ = state.SaveState(s.paths, takeState)

	platform.RemoveQuiet(s.paths.Starting)
	platform.RemoveQuiet(s.paths.Cancel)
	if settings.ManualZoom {
		// Portal captures have no stable output geometry; every other take can
		// pin the point under the pointer to the middle of the crop.
		follow := choice.Kind != "portal"
		push := pushCameraForTake(follow, *settings)
		s.zoom.EnableRecordingZoom(settings.ZoomMax, follow, push)
	}
	// Keep this process alive while the encoder runs so the listener,
	// keyboard log, camera track, and zoom trace are closed when it exits.
	// That is needed even when no input devices were readable: the live zoom
	// trace still records compositor zoom changes into the bundle.
	select {
	case <-ctx.Done():
		// A shell reload or logout should not orphan a take. This process is
		// its own take owner, so close its listeners before Stop snapshots
		// the logs and publishes idle.
		stopListener(listener, "stopped", nil)
		keyboard.Close()
		cameraRecorder.Stop()
		zoomTrace.Stop()
		if _, err := s.Stop(false); err != nil {
			s.logf("shutdown: stop: %v", err)
		}
		process.RestoreCursorMode(s.paths)
		return "", ctx.Err()
	case <-launched.waiter.Done():
		reason := "error"
		waitErr := launched.waiter.Wait()
		if waitErr == nil {
			reason = "stopped"
		} else if sig, ok := process.SyscallSignal(waitErr); ok && (sig == platform.SIGINT || sig == platform.SIGTERM) {
			reason = "stopped"
		}
		stopListener(listener, reason, nil)
		keyboard.Close()
		cameraRecorder.Stop()
		// `stop` normally restored these already. If the encoder exited on its
		// own, the supervisor is the last one that can put the desktop back.
		process.RestoreCursorMode(s.paths)
		// The encoder died without `reel stop`; put the live zoom and the
		// camera back here, or the desktop stays magnified.
		s.zoom.DisableRecordingZoom()
		s.webcam.CleanupWebcam()
		s.CleanupAudio()
	}
	return file, nil
}

// beginCountdown publishes a fresh countdown start, so setup before the stage
// cannot shorten the overlay's remaining time.
func beginCountdown(paths platform.Paths, takeState *state.TakeState) {
	takeState.Stage = "countdown"
	takeState.StartedAt = platform.NowSecs()
	writeTakeState(paths, *takeState)
}

// disableManualZoomForCPUFallback turns off portal-based live manual zoom when
// a wf-recorder attempt is selected, so the CPU fallback records the monitor
// directly instead of being skipped. It reports whether it changed anything.
func (s *Service) disableManualZoomForCPUFallback(target string, settings *config.Settings, portalCapture *bool) bool {
	if !disablePortalZoomForCPU(target, settings, portalCapture) {
		return false
	}
	s.logf("zoom: manual zoom disabled for the CPU fallback")
	s.notify("normal", "Manual zoom is off for this take: the CPU fallback cannot do live manual zoom.")
	return true
}

func disablePortalZoomForCPU(target string, settings *config.Settings, portalCapture *bool) bool {
	if target == "portal" || portalCapture == nil || !*portalCapture {
		return false
	}
	*portalCapture = false
	settings.ManualZoom = false
	return true
}

// portalCaptureForMonitor reports whether a monitor take can use the portal
// capture path for manual zoom without opening the system source picker. That
// path is only available when a nonempty portal restore token already exists
// for the monitor; otherwise the take records the monitor directly.
func portalCaptureForMonitor(target string, settings *config.Settings, portalToken string) bool {
	if settings == nil || !settings.ManualZoom || !strings.HasPrefix(target, "monitor:") {
		return false
	}
	info, err := os.Stat(portalToken)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// directWebcamPreview reports whether the available recorder is only the CPU
// fallback, whose screencopy path can show the live webcam preview without
// baking it into the capture. When the GPU recorder is available, keep it for
// pause and the configured resolution cap instead of switching to the CPU
// fallback just for the preview.
func directWebcamPreview(backends []encBackend) bool {
	return !hasRecordingBackend(backends, backendGPU) && hasRecordingBackend(backends, backendWF)
}

// resolvePortalSpace reads the portal source the compositor actually opened.
// The loaded capture plugin reports active screencast sessions; when an older
// plugin cannot, a known fallback monitor still maps that output.
func resolvePortalSpace(before []process.ScreenCapture, fallbackMonitor string) (*telemetry.CaptureSpace, process.ScreenCapture) {
	for attempt := 0; attempt < 3; attempt++ {
		if after, ok := process.ScreenCaptures(); ok {
			if capture, found := process.NewScreenCapture(before, after); found {
				if space, code := telemetry.ResolvePortalCaptureSpace(portalTelemetrySource(capture), ""); code == "" {
					return space, capture
				}
			}
		}
		if attempt < 2 {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if fallbackMonitor != "" {
		if space, code := telemetry.ResolveCaptureSpace("portal", "portal", fallbackMonitor, ""); code == "" {
			return space, process.ScreenCapture{}
		}
	}
	return nil, process.ScreenCapture{}
}

func portalTelemetrySource(capture process.ScreenCapture) telemetry.PortalSource {
	return telemetry.PortalSource{
		Monitor:      capture.Monitor,
		X:            capture.X,
		Y:            capture.Y,
		SourceWidth:  capture.SourceWidth,
		SourceHeight: capture.SourceHeight,
		Scale:        capture.Scale,
	}
}

func portalTraceRegion(capture process.ScreenCapture) (zoompkg.TraceRegion, bool) {
	if capture.Scale <= 0 || capture.SourceWidth <= 0 || capture.SourceHeight <= 0 {
		return zoompkg.TraceRegion{}, false
	}
	region := zoompkg.TraceRegion{
		X:      capture.X,
		Y:      capture.Y,
		Width:  capture.SourceWidth / capture.Scale,
		Height: capture.SourceHeight / capture.Scale,
		Scale:  capture.Scale,
	}
	return region, true
}

func (s *Service) logTelemetryUnavailable(prepared *telemetry.PreparedTelemetry, space *telemetry.CaptureSpace) {
	code := telemetry.SourceErrorUnsupportedTarget
	if prepared != nil {
		if preparedCode, ok := prepared.ErrorCode(); ok {
			code = preparedCode
		} else if space != nil {
			code = telemetry.SourceErrorNoDevice
		}
	}
	message := fmt.Sprintf(
		"telemetry: unavailable (%s); the take continues without pointer data",
		code.Code(),
	)
	if hint, ok := code.Hint(); ok {
		message += " — " + hint
	}
	s.logf("%s", message)
}

// telemetryResolution is the encoded frame size telemetry maps pointer
// coordinates into. gpu-screen-recorder applies the configured resolution
// cap; wf-recorder records the monitor or region at its native pixel size.
func telemetryResolution(backend encBackend, configured string) string {
	if backend == backendWF {
		return "0x0"
	}
	return configured
}

// stopListener closes the telemetry file on an early exit.
func stopListener(listener *telemetry.Listener, reason string, err *string) {
	if listener != nil {
		listener.Stop(reason, err)
	}
}
