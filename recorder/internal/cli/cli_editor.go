package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/omacom/reel/internal/editor"
	"github.com/omacom/reel/internal/migrate"
	"github.com/omacom/reel/internal/platform"
	"github.com/spf13/cobra"
)

// ExitError reports that the editor command exited nonzero after printing its
// own message. main exits with Code without adding another error line.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("Reel editor exited with status %d", e.Code)
}

// addEditorCommands puts edit, export, and probe under the same `reel`
// command tree. Recording stays in Go; these commands hand bundles to the
// separate editor binary.
func addEditorCommands(root *cobra.Command, svc *Engine) {
	edit := &cobra.Command{
		Use:   "edit [bundle]",
		Short: "Open a recording bundle in the Reel editor, or open the editor empty.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return runEditor("")
			}
			return runEditor(migrate.ResolveRecordingPath(svc.Paths, args[0]))
		},
	}
	edit.Aliases = []string{"editor"}

	export := &cobra.Command{
		Use:                "export <bundle> -o <file.mp4|file.gif> [options]",
		Short:              "Export a recording bundle with the Reel editor.",
		Args:               cobra.ArbitraryArgs,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
				return cmd.Help()
			}
			bundle, err := prepareEditorBundle(svc.Paths, args)
			if err != nil {
				return err
			}
			args[0] = bundle
			return runEditorAttached(append([]string{"export"}, args...))
		},
	}

	probe := &cobra.Command{
		Use:   "probe <bundle>",
		Short: "Print a recording bundle summary as JSON.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			bundle, err := prepareEditorBundle(svc.Paths, args)
			if err != nil {
				return err
			}
			return runEditorAttached([]string{"probe", bundle})
		},
	}
	root.AddCommand(edit, export, probe)
}

// prepareEditorBundle resolves a migrated bundle path, then checks that the
// editor exists and the first argument is a bundle directory with a screen
// capture, before a spawned process hides the error.
func prepareEditorBundle(paths platform.Paths, args []string) (string, error) {
	if _, err := editor.Path(); err != nil {
		return "", err
	}
	if len(args) == 0 {
		return "", errors.New("export requires a bundle")
	}
	bundle := migrate.ResolveRecordingPath(paths, args[0])
	if err := editor.BundleInput(bundle); err != nil {
		return "", err
	}
	return bundle, nil
}

// runEditor opens the bundle in the editor and returns at once. The editor is
// a separate application, so the panel and the notification action must not be
// held open until it closes. Only failing to start it is this command's error.
func runEditor(bundle string) error {
	binary, err := editor.Path()
	if err != nil {
		return err
	}
	args := []string{}
	if bundle != "" {
		if err := editor.Bundle(bundle); err != nil {
			return err
		}
		args = []string{"edit", bundle}
	}
	command := exec.Command(binary, args...)
	command.Stdin = nil
	command.Stdout = nil
	command.Stderr = nil
	if err := command.Start(); err != nil {
		return fmt.Errorf("cannot start the Reel editor: %w", err)
	}
	return command.Process.Release()
}

// runEditorAttached runs a foreground editor command with the caller's
// streams, so export progress and probe output reach the terminal unchanged.
func runEditorAttached(args []string) error {
	binary, err := editor.Path()
	if err != nil {
		return err
	}
	command := exec.Command(binary, args...)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if code := exit.ExitCode(); code > 0 {
				return &ExitError{Code: code}
			}
		}
		return fmt.Errorf("cannot run the Reel editor: %w", err)
	}
	return nil
}
