package recorder

import (
	"strconv"
	"strings"
	"time"

	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/process"
)

// stopCameraProcess ends a camera track the recorder started. The recorder
// process also stops it when the screen encoder exits; this covers a stop
// issued from another process.
func stopCameraProcess(paths platform.Paths) {
	text, ok := platform.ReadBounded(paths.CameraPID, 64)
	if !ok {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err == nil && pid > 0 && platform.Alive(pid) {
		// The take supervisor stops its camera recorder as soon as the screen
		// encoder exits, sending one graceful interrupt and writing the frame
		// metadata. Give it that beat; a second signal makes ffmpeg abort
		// without finalizing camera.mp4.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && platform.Alive(pid) {
			time.Sleep(10 * time.Millisecond)
		}
		if platform.Alive(pid) {
			platform.Kill(pid, platform.SIGINT)
			process.WaitForExit(pid, 5*time.Second)
		}
	}
	platform.RemoveQuiet(paths.CameraPID)
}

// earlyTake is the subset of a take a failure path has to release before the
// take ever reached "recording".
type earlyTake struct {
	waiter *process.Waiter
	cursor *process.HardwareCursorState
	// capture is the hidden file the encoder writes; file is the ordinary take
	// name the save pass would have published.
	capture string
	file    string
	// produced says the encoder captured a frame, so it gets a polite stop
	// instead of a kill.
	produced bool
}

// stopEarly releases a take that never started recording. It stops the encoder,
// restores the desktop, and clears every runtime file the take owned. The
// caller sets the state because each failure words it differently.
func (s *Service) stopEarly(take earlyTake) {
	if take.waiter != nil {
		if take.produced {
			process.StopChild(take.waiter, 4*time.Second)
		} else {
			process.KillChild(take.waiter)
		}
	}
	take.cursor.Restore(s.paths)
	process.RestoreCursorMode(s.paths)
	s.webcam.CleanupWebcam()
	s.CleanupAudio()
	platform.RemoveQuiet(s.paths.PIDFile)
	platform.RemoveQuiet(s.paths.Socket)
	platform.RemoveQuiet(take.capture)
	platform.RemoveQuiet(take.capture + ".ts")
	platform.RemoveQuiet(take.file)
}

// discardAttempt throws one backend away that never captured a frame, leaving
// the webcam and telemetry setup in place for the next backend in the list.
func (s *Service) discardAttempt(waiter *process.Waiter, backend encBackend, cursor *process.HardwareCursorState, captureFile string) {
	if waiter != nil {
		process.KillChild(waiter)
	}
	if backend == backendWF {
		wfCleanupAudio(s.paths)
	}
	cursor.Restore(s.paths)
	process.RestoreCursorMode(s.paths)
	platform.RemoveQuiet(s.paths.PIDFile)
	platform.RemoveQuiet(captureFile)
	platform.RemoveQuiet(captureFile + ".ts")
}
