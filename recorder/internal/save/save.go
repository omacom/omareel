// Package save publishes a finished capture as a .reel bundle and starts the
// editor's background render. It never edits or exports the take itself.
package save

import (
	"fmt"

	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

// Service owns the save pass for one runtime layout.
type Service struct {
	paths platform.Paths
}

func New(paths platform.Paths) *Service {
	return &Service{paths: paths}
}

func (s *Service) logf(format string, args ...any) {
	platform.Log(s.paths, fmt.Sprintf(format, args...))
}

func (s *Service) notify(urgency, message string) {
	platform.Notify("Reel", message, urgency)
}

// FinalizeArgs carries the flags for the internal `__finalize` job.
type FinalizeArgs struct {
	File            string
	Output          string
	TrimStart       float64
	Preview         string
	StartedAt       int64
	Target          string
	TargetKind      string
	TargetLabel     string
	Telemetry       string
	Zoom            string
	Job             string
	ManualZoomRigid bool
	Notification    string
	// Capture and export choices frozen with this take. The editor starts a
	// new project from them, so opening a take later does not borrow the
	// panel's current settings.
	Quality       string
	Resolution    string
	ExportQuality string
	FPS           int64
	Cursor        bool
	// NoTelemetry keeps an out-of-band save (the replay buffer) from borrowing
	// the live take's session telemetry. Replay clips have no telemetry of
	// their own, so they must not inherit another take's pointer path.
	NoTelemetry      bool
	Keys             string
	Monitor          string
	Backend          string
	StartedUS        int64
	StoppedUS        int64
	FirstFrameUS     int64
	Pauses           []state.PauseSpan
	AudioDesktop     bool
	AudioMic         bool
	AudioDevice      string
	OpenEditor       bool
	RenderAfterTake  bool
	OverlayExclusion string
}
