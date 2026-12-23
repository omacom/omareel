package cli

import (
	"github.com/omacom/reel/internal/recorder"
	"github.com/spf13/cobra"
)

func addTakeCommands(root *cobra.Command, svc *Engine) {
	start := &cobra.Command{
		Use:     "start",
		Aliases: []string{"record"},
		Short:   "Start a recording, selecting a target and beginning immediately.",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if handled, err := legacyRecordControl(cmd, svc); handled {
				return err
			}
			started, err := svc.Recorder.Start(cmd.Context(), compatibleStartArgs(cmd))
			return startResult(started, err)
		},
	}
	addStartFlags(start)
	addRecordCompatibilityFlags(start)

	toggle := &cobra.Command{
		Use:   "toggle",
		Short: "Start a recording, or stop the one in progress.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			started, err := svc.Recorder.Toggle(cmd.Context(), startArgs(cmd))
			return startResult(started, err)
		},
	}
	addStartFlags(toggle)

	stop := &cobra.Command{
		Use:   "stop",
		Short: "Stop the take and save it, or discard it.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			discard, _ := cmd.Flags().GetBool("discard")
			output, err := svc.Recorder.Stop(discard)
			if err != nil {
				return err
			}
			return startResult(output, nil)
		},
	}
	stop.Flags().Bool("discard", false, "Discard the take instead of saving it.")

	pause := &cobra.Command{
		Use:   "pause",
		Short: "Pause the recorder.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return svc.Recorder.Pause()
		},
	}

	resume := &cobra.Command{
		Use:   "resume",
		Short: "Resume a paused recorder.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return svc.Recorder.Resume()
		},
	}

	togglePause := &cobra.Command{
		Use:   "toggle-pause",
		Short: "Pause a recording, or resume it when already paused.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return svc.Recorder.TogglePause()
		},
	}

	root.AddCommand(start, toggle, stop, pause, resume, togglePause)
}

func addStartFlags(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.String("target", "", "Capture target, skipping the picker.")
	flags.String("desktop-audio", "", "Desktop/system audio: on or off.")
	flags.String("microphone-audio", "", "Microphone audio: on or off.")
	flags.String("mic", "", "Alias for --microphone-audio.")
	flags.String("desktop-device", "", "Audio device for desktop audio capture.")
	flags.String("microphone-device", "", "Audio device for microphone capture.")

	flags.String("webcam", "", "Webcam corner: off, small, medium, or large.")
	flags.String("webcam-device", "", "Camera device for the webcam corner.")
	flags.String("countdown", "", "Countdown seconds before recording.")
	flags.String("fps", "", "Frame rate.")
	flags.String("quality", "", "Capture quality preset.")
	flags.String("export-quality", "", "Export quality preset: web, social, or studio.")
	flags.String("codec", "", "Video codec.")
	flags.String("resolution", "", "Capture resolution.")
	flags.String("output-dir", "", "Recordings folder.")
	flags.String("filename-prefix", "", "Prefix for the saved filename.")
	flags.String("manual-zoom", "", "Manual zoom during recording: on or off.")
	flags.String("cursor", "", "Show the cursor in the take: on or off.")
	flags.Float64("zoom-max", 0, "Maximum manual zoom depth.")
	flags.String("open-editor", "", "Open the editor after saving: on or off.")
	flags.String("render-after-take", "", "Render the saved take after saving: on or off.")
	flags.Bool("no-open", false, "Do not open the editor after saving.")
	_ = flags.MarkHidden("open-editor")
	_ = flags.MarkHidden("render-after-take")
	_ = flags.MarkHidden("no-open")
}

// addRecordCompatibilityFlags keeps the old `reel record` command line from
// the editor working after the two sides merged. The flags are hidden: the
// panel and the current docs use `reel start`.
func addRecordCompatibilityFlags(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.Bool("stop", false, "Stop the current take.")
	flags.Bool("cancel", false, "Stop and discard the current take.")
	flags.Bool("fullscreen", false, "Record the focused monitor, skipping the picker.")
	flags.Bool("region", false, "Pick an area with the capture picker.")
	flags.Bool("window", false, "Pick a window with the capture picker.")
	flags.Bool("with-desktop-audio", false, "Record desktop audio.")
	flags.Bool("with-microphone-audio", false, "Record the microphone.")
	for _, name := range []string{
		"stop", "cancel", "fullscreen", "region", "window",
		"with-desktop-audio", "with-microphone-audio",
	} {
		_ = flags.MarkHidden(name)
	}
}

// legacyRecordControl serves `reel record --stop` and `--cancel`, which the
// editor's docs and keybinds used.
func legacyRecordControl(cmd *cobra.Command, svc *Engine) (bool, error) {
	stop, _ := cmd.Flags().GetBool("stop")
	cancel, _ := cmd.Flags().GetBool("cancel")
	if !stop && !cancel {
		return false, nil
	}
	output, err := svc.Recorder.Stop(cancel)
	if err != nil {
		return true, err
	}
	return true, startResult(output, nil)
}

// compatibleStartArgs maps the old capture-mode and audio flags onto the
// recorder's own settings. `--region` and `--window` need no work: without a
// target, `start` already opens the picker for either.
func compatibleStartArgs(cmd *cobra.Command) recorder.StartArgs {
	args := startArgs(cmd)
	if fullscreen, _ := cmd.Flags().GetBool("fullscreen"); fullscreen && args.Target == nil {
		target := "focused"
		args.Target = &target
	}
	if with, _ := cmd.Flags().GetBool("with-desktop-audio"); with && args.DesktopAudio == nil {
		on := "on"
		args.DesktopAudio = &on
	}
	if with, _ := cmd.Flags().GetBool("with-microphone-audio"); with && args.MicrophoneAudio == nil {
		on := "on"
		args.MicrophoneAudio = &on
	}
	return args
}

func startArgs(cmd *cobra.Command) recorder.StartArgs {
	args := recorder.StartArgs{
		Target:           optionalString(cmd, "target"),
		DesktopAudio:     optionalString(cmd, "desktop-audio"),
		MicrophoneAudio:  stringAlias(cmd, "microphone-audio", "mic"),
		DesktopDevice:    optionalString(cmd, "desktop-device"),
		MicrophoneDevice: optionalString(cmd, "microphone-device"),
		Webcam:           optionalString(cmd, "webcam"),
		WebcamDevice:     optionalString(cmd, "webcam-device"),
		Countdown:        optionalString(cmd, "countdown"),
		FPS:              optionalString(cmd, "fps"),
		Quality:          optionalString(cmd, "quality"),
		ExportQuality:    optionalString(cmd, "export-quality"),
		Codec:            optionalString(cmd, "codec"),
		Resolution:       optionalString(cmd, "resolution"),
		OutputDir:        optionalString(cmd, "output-dir"),
		FilenamePrefix:   optionalString(cmd, "filename-prefix"),
		ManualZoom:       optionalString(cmd, "manual-zoom"),
		Cursor:           optionalString(cmd, "cursor"),
		ZoomMax:          optionalFloat(cmd, "zoom-max"),
		OpenEditor:       optionalString(cmd, "open-editor"),
		RenderAfterTake:  optionalString(cmd, "render-after-take"),
	}
	if noOpen, _ := cmd.Flags().GetBool("no-open"); noOpen {
		off := "off"
		args.OpenEditor = &off
	}
	return args
}
