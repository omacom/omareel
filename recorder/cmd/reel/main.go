// Command reel is the screen recorder engine for the Omarchy plugin.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/omacom/reel/internal/cli"
	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/doctor"
	"github.com/omacom/reel/internal/history"
	"github.com/omacom/reel/internal/migrate"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/recorder"
	"github.com/omacom/reel/internal/save"
	"github.com/omacom/reel/internal/status"
	"github.com/omacom/reel/internal/webcam"
	"github.com/omacom/reel/internal/zoom"
)

// version is the engine version. Release builds may override it with
// -ldflags "-X main.version=<version>".
var version = "0.7.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-ctx.Done()
		stop()
	}()

	if err := run(ctx); err != nil {
		if errors.Is(err, context.Canceled) {
			os.Exit(130)
		}
		var exit *cli.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}

		_, _ = fmt.Fprintln(os.Stderr, "reel:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	paths := platform.Discover()
	platform.Prepare(paths)
	config.MigrateShellSettings(paths)
	migrate.OutputFolder(paths)
	migrate.HiddenTakes(paths)

	zoomSvc := zoom.New(paths)
	statusSvc := status.New(paths, zoomSvc)
	saveSvc := save.New(paths)
	webcamSvc := webcam.New(paths)
	recorderSvc := recorder.New(paths, statusSvc, zoomSvc, webcamSvc, saveSvc)

	engine := &cli.Engine{
		Paths:    paths,
		Doctor:   doctor.New(paths),
		Save:     saveSvc,
		History:  history.New(paths),
		Recorder: recorderSvc,
		Replay:   recorder.NewReplay(paths, recorderSvc, saveSvc),
		Status:   statusSvc,
		Webcam:   webcamSvc,
		Zoom:     zoomSvc,
	}

	return cli.NewRootCmd(engine, version).ExecuteContext(ctx)
}
