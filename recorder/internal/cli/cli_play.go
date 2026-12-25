package cli

import (
	"errors"
	"fmt"
	"os/exec"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/migrate"
	"github.com/omacom/reel/internal/platform"
	"github.com/spf13/cobra"
)

// addPlayCommand adds `reel play`: the history's Enter action. A bundle plays
// its rendered video when one exists, else its raw screen.mp4; the editor is
// only for `reel edit`.
func addPlayCommand(root *cobra.Command, svc *Engine) {
	play := &cobra.Command{
		Use:   "play <take>",
		Short: "Play a take's saved video.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return playTake(svc, args[0])
		},
	}
	root.AddCommand(play)
}

func playTake(svc *Engine, path string) error {
	path = migrate.ResolveRecordingPath(svc.Paths, path)
	outputDir := config.LoadSettings(svc.Paths).RecordingsDir()
	video, err := bundle.SavedVideo(path, outputDir)
	if err != nil {
		return err
	}
	if !platform.ToolAvailable("mpv") {
		return errors.New("mpv is not installed; install it or press e to edit the take")
	}
	command := exec.Command("mpv", "--force-window=yes", "--", video)
	command.Stdin = nil
	command.Stdout = nil
	command.Stderr = nil
	if err := command.Start(); err != nil {
		return fmt.Errorf("cannot play %s: %w", video, err)
	}
	return command.Process.Release()
}
