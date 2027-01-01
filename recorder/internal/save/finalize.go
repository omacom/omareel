package save

import (
	"context"

	"github.com/omacom/reel/internal/history"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

// zoomFor reports the live manual-zoom trace the save pass may read. An
// explicit per-job snapshot wins; an out-of-band save such as the replay
// buffer must not borrow another take's zoom.
func (s *Service) zoomFor(args FinalizeArgs) string {
	if args.NoTelemetry {
		return ""
	}
	if args.Zoom != "" && platform.IsRegularFile(args.Zoom) {
		return args.Zoom
	}
	if platform.IsRegularFile(s.paths.SessionZoom) {
		return s.paths.SessionZoom
	}
	return ""
}

// telemetryFor reports the telemetry file the save pass may use. An explicit
// per-job snapshot wins; otherwise the live take's session log is used only
// when the recorder ran the listener. An out-of-band save such as the replay
// buffer sets NoTelemetry: the buffer has no pointer telemetry, and borrowing
// the live take's session would attach an unrelated pointer path to the clip.
func (s *Service) telemetryFor(args FinalizeArgs) string {
	if args.NoTelemetry {
		return ""
	}
	if args.Telemetry != "" && platform.IsRegularFile(args.Telemetry) {
		return args.Telemetry
	}
	takeState, ok := state.LoadState(s.paths)
	if !ok || !takeState.Telemetry {
		return ""
	}
	if platform.IsRegularFile(s.paths.SessionTelemetry) {
		return s.paths.SessionTelemetry
	}
	return ""
}

// Finalize is the hidden __finalize process spawned by stop. Its job record
// is removed on every exit path; a process that dies without reaching here is
// cleaned by saves reconcile.
func (s *Service) Finalize(ctx context.Context, args FinalizeArgs) error {
	err := s.finalizeBundleTake(ctx, args)
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if args.Job != "" {
		history.RemoveJob(s.paths, args.Job)
	}
	return err
}
