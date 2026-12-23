package save

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/capture"
	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/editor"
	"github.com/omacom/reel/internal/history"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/process"
	"github.com/omacom/reel/internal/state"
)

// finalizeBundleTake publishes a take as a .reel bundle. It never renders:
// the editor owns the timeline, cursor, zooms, frame, and export.
func (s *Service) finalizeBundleTake(ctx context.Context, args FinalizeArgs) error {
	if args.Job != "" {
		history.SetJobPID(s.paths, args.Job, os.Getpid())
	}
	dir := strings.TrimSpace(args.Output)
	if dir == "" {
		return fmt.Errorf("bundle save has no directory")
	}
	if !platform.IsRegularFile(args.File) {
		message := "The recording did not produce a file."
		s.recordFinalizeFailure(args, message, false)
		s.notify("critical", message)
		return fmt.Errorf("%s", message)
	}

	telemetryPath := s.telemetryFor(args)
	recorded := bundle.ReadCapture(telemetryPath)
	if recorded.Mode == "" {
		recorded.Mode = args.TargetKind
	}
	if recorded.Monitor == "" {
		recorded.Monitor = args.Monitor
	}
	if args.FPS > 0 {
		recorded.FPS = args.FPS
	}
	if recorded.FPS <= 0 {
		recorded.FPS = 60
	}
	if recorded.FrameWidth <= 0 || recorded.FrameHeight <= 0 {
		recorded.FrameWidth, recorded.FrameHeight = bundle.ProbeSize(args.File)
	}
	if recorded.Scale <= 0 {
		recorded.Scale = 1
	}
	if x, y, width, height, ok := capture.TargetGeometry(args.Target); ok {
		// The picker's rectangle is logical; the telemetry start only carries
		// the encoded frame, which may be a resolution override.
		recorded.X, recorded.Y = float64(x), float64(y)
		recorded.Width, recorded.Height = float64(width), float64(height)
	}
	if recorded.Width <= 0 && recorded.FrameWidth > 0 {
		recorded.Width = float64(recorded.FrameWidth) / recorded.Scale
	}
	if recorded.Height <= 0 && recorded.FrameHeight > 0 {
		recorded.Height = float64(recorded.FrameHeight) / recorded.Scale
	}
	if recorded.Backend == "" {
		recorded.Backend = args.Backend
	}
	if recorded.Backend == "" {
		recorded.Backend = "gsr"
	}
	recorded.Quality = args.Quality
	recorded.Resolution = args.Resolution
	recorded.ExportQuality = args.ExportQuality
	exclusion := args.OverlayExclusion
	if exclusion == "" {
		exclusion = "fallback"
	}
	cursor := args.Cursor

	pauses := make([]bundle.PauseSpan, len(args.Pauses))
	for index, span := range args.Pauses {
		pauses[index] = bundle.PauseSpan{StartUS: span.StartUS, EndUS: span.EndUS}
	}
	spec := bundle.Spec{
		Dir:       dir,
		Source:    args.File,
		Telemetry: telemetryPath,
		Keys:      args.Keys,
		Zoom:      s.zoomFor(args),
		Pauses:    pauses,
		// The 0.57 plugin copies the scene at 1x; older builds bake the zoom.
		EditableZoom:    process.CapturePluginUnzoomed(),
		ManualZoomRigid: args.ManualZoomRigid,
		Capture:         recorded,
		Audio: bundle.Audio{
			Desktop: args.AudioDesktop,
			Mic:     args.AudioMic,
			Device:  args.AudioDevice,
		},
		TrimStart:        args.TrimStart,
		StartedUS:        args.StartedUS,
		StoppedUS:        args.StoppedUS,
		FirstFrameUS:     args.FirstFrameUS,
		OverlayExclusion: exclusion,
		Cursor:           &cursor,
	}
	if err := bundle.Finalize(ctx, spec); err != nil {
		message := fmt.Sprintf("The recording bundle could not be written: %v", err)
		s.recordFinalizeFailure(args, message, true)
		s.notify("critical", message)
		return err
	}

	screen := filepath.Join(dir, "screen.mp4")
	duration := platform.DurationOf(screen)
	size := dirSize(dir)
	preview := filepath.Join(dir, "thumb.jpg")
	if !platform.IsRegularFile(preview) {
		preview = args.Preview
	}

	last := state.LastTake{
		Path:        dir,
		Preview:     preview,
		Target:      args.Target,
		TargetKind:  args.TargetKind,
		TargetLabel: args.TargetLabel,
		Duration:    platform.JSONFloat(duration),
		Size:        size,
		Telemetry:   true,
		StartedAt:   args.StartedAt,
		FinishedAt:  platform.NowSecs(),
	}
	if err := state.SaveLast(s.paths, last); err != nil {
		return err
	}
	if takeState, ok := state.LoadState(s.paths); ok {
		if takeState.Status == state.StatusIdle && takeState.File == "" {
			_ = state.SaveState(s.paths, state.IdleState())
		}
	}

	seconds := int64(math.Round(duration))
	minutes := fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
	s.logf("bundle: saved %s (%ds, %d bytes)", dir, seconds, size)

	// Editor auto-open and the background render cannot share a bundle: the
	// render holds a shared lock while the editor needs the exclusive one.
	// Open the editor instead of starting a render that would lose that race;
	// if the editor cannot start, fall back to the background render when
	// rendering after a take is enabled.
	if args.OpenEditor {
		if err := s.openEditor(dir); err != nil {
			s.logf("editor: %v", err)
			s.notify("normal", "The take is saved, but the Reel editor could not start. Open it from Reel's history.")
			if args.RenderAfterTake {
				s.startBundleRender(dir)
			}
		}
	} else if args.RenderAfterTake {
		s.startBundleRender(dir)
	}
	if config.LoadSettings(s.paths).NotificationsOn() && platform.ToolAvailable("omarchy-notification-send") {
		cmd := exec.Command("omarchy-notification-send", bundleNotificationArgv(args.Notification, minutes, preview, dir)...)
		cmd.Stdin = nil
		cmd.Stdout = nil
		cmd.Stderr = nil
		_ = cmd.Run()
	}
	return nil
}

// finalizeOwnsState reports whether the shared state still describes this
// save's take rather than a newer recording or another finalize.
func finalizeOwnsState(takeState state.TakeState, args FinalizeArgs) bool {
	switch takeState.Status {
	case state.StatusIdle:
		return takeState.PendingCapture == "" || takeState.PendingCapture == args.File ||
			(args.Output != "" && takeState.Output == args.Output)
	case state.StatusFinalizing:
		return (args.File != "" && takeState.File == args.File) ||
			(args.Output != "" && takeState.Output == args.Output)
	default:
		return false
	}
}

// recordFinalizeFailure writes a failed save pass's error under the action
// lock and only when the shared state still belongs to that save.
func (s *Service) recordFinalizeFailure(args FinalizeArgs, message string, keepCapture bool) {
	lock, err := platform.Acquire(s.paths)
	if err != nil {
		s.logf("save: cannot update state after failure: %v", err)
		return
	}
	defer lock.Close()
	current, ok := state.LoadState(s.paths)
	if ok && !finalizeOwnsState(current, args) {
		return
	}
	if keepCapture {
		if !ok {
			current = state.IdleState()
		}
		_ = state.SaveState(s.paths, current.IdleKeepingCapture(message))
		return
	}
	_ = state.SaveState(s.paths, state.IdleState().WithError(message))
}

func dirSize(dir string) int64 {
	var total int64
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		total += info.Size()
	}
	return total
}

// openEditor launches the Qt editor the way `reel edit` does, so a missing
// install is a clear notice instead of a silent no-op after a take.
func (s *Service) openEditor(dir string) error {
	executable, err := editor.Path()
	if err != nil {
		return err
	}
	cmd := exec.Command(executable, "edit", dir)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Start()
}

func bundleNotificationArgv(title, minutes, preview, dir string) []string {
	if strings.TrimSpace(title) == "" {
		title = "Recording saved"
	}
	args := []string{title, minutes, "-t", "10000"}
	if preview != "" {
		args = append(args, "--image", preview)
	}
	args = append(args,
		"--action", "Edit", "reel", "edit",
		"--action", "Folder", "xdg-open",
		"--with", dir,
	)
	return args
}
