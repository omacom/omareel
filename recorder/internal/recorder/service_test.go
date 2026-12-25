package recorder

import (
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/save"
	"github.com/omacom/reel/internal/status"
	"github.com/omacom/reel/internal/webcam"
	"github.com/omacom/reel/internal/zoom"
)

// newRecorderService mirrors the wiring in recorder/cmd/reel for tests.
func newRecorderService(paths platform.Paths) *Service {
	zoomSvc := zoom.New(paths)
	return New(paths, status.New(paths, zoomSvc), zoomSvc, webcam.New(paths), save.New(paths))
}
