package status

import (
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/zoom"
)

// newStatusService mirrors the wiring in recorder/cmd/reel for tests.
func newStatusService(paths platform.Paths) *Service {
	return New(paths, zoom.New(paths))
}
