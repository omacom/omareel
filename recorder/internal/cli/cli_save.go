package cli

import (
	"encoding/json"
	"fmt"

	"github.com/omacom/reel/internal/history"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/save"
	"github.com/omacom/reel/internal/state"
	"github.com/spf13/cobra"
)

// addSaveCommands adds the internal save-pass and background-render children.
// Users reach them through `reel stop` and history, never directly.
func addSaveCommands(root *cobra.Command, svc *Engine) {
	finalize := &cobra.Command{
		Use:    "__finalize",
		Short:  "Internal child process that owns the save pass.",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			file, _ := cmd.Flags().GetString("file")
			output, _ := cmd.Flags().GetString("output")
			preview, _ := cmd.Flags().GetString("preview")
			trimStart, _ := cmd.Flags().GetFloat64("trim-start")
			startedAt, _ := cmd.Flags().GetInt64("started-at")
			target, _ := cmd.Flags().GetString("target")
			targetKind, _ := cmd.Flags().GetString("target-kind")
			targetLabel, _ := cmd.Flags().GetString("target-label")
			telemetry, _ := cmd.Flags().GetString("telemetry")
			job, _ := cmd.Flags().GetString("job")
			manualZoomRigid, _ := cmd.Flags().GetBool("manual-zoom-rigid")
			notification, _ := cmd.Flags().GetString("notification")
			noTelemetry, _ := cmd.Flags().GetBool("no-telemetry")
			keys, _ := cmd.Flags().GetString("keys")
			pausesJSON, _ := cmd.Flags().GetString("pauses")
			var pauses []state.PauseSpan
			if pausesJSON != "" {
				if err := json.Unmarshal([]byte(pausesJSON), &pauses); err != nil {
					return fmt.Errorf("invalid --pauses: %w", err)
				}
			}
			zoomTrace, _ := cmd.Flags().GetString("zoom")
			monitor, _ := cmd.Flags().GetString("monitor")
			backend, _ := cmd.Flags().GetString("backend")
			startedUS, _ := cmd.Flags().GetInt64("started-us")
			stoppedUS, _ := cmd.Flags().GetInt64("stopped-us")
			firstFrameUS, _ := cmd.Flags().GetInt64("first-frame-us")
			audioDesktop, _ := cmd.Flags().GetBool("audio-desktop")
			audioMic, _ := cmd.Flags().GetBool("audio-mic")
			audioDevice, _ := cmd.Flags().GetString("audio-device")
			quality, _ := cmd.Flags().GetString("quality")
			resolution, _ := cmd.Flags().GetString("resolution")
			exportQuality, _ := cmd.Flags().GetString("export-quality")
			fps, _ := cmd.Flags().GetInt64("fps")
			cursor, _ := cmd.Flags().GetBool("cursor")
			openEditor, _ := cmd.Flags().GetBool("open-editor")
			renderAfterTake, _ := cmd.Flags().GetBool("render-after-take")
			overlayExclusion, _ := cmd.Flags().GetString("overlay-exclusion")
			return svc.Save.Finalize(cmd.Context(), save.FinalizeArgs{
				File:             file,
				Output:           output,
				TrimStart:        trimStart,
				Preview:          preview,
				StartedAt:        startedAt,
				Target:           target,
				TargetKind:       targetKind,
				TargetLabel:      targetLabel,
				Telemetry:        telemetry,
				Zoom:             zoomTrace,
				Job:              job,
				ManualZoomRigid:  manualZoomRigid,
				Notification:     notification,
				NoTelemetry:      noTelemetry,
				Keys:             keys,
				Pauses:           pauses,
				Monitor:          monitor,
				Backend:          backend,
				StartedUS:        startedUS,
				StoppedUS:        stoppedUS,
				FirstFrameUS:     firstFrameUS,
				AudioDesktop:     audioDesktop,
				AudioMic:         audioMic,
				AudioDevice:      audioDevice,
				Quality:          quality,
				Resolution:       resolution,
				ExportQuality:    exportQuality,
				FPS:              fps,
				Cursor:           cursor,
				OpenEditor:       openEditor,
				RenderAfterTake:  renderAfterTake,
				OverlayExclusion: overlayExclusion,
			})
		},
	}
	flags := finalize.Flags()
	flags.String("file", "", "Raw capture to publish.")
	flags.String("output", "", "Bundle directory to publish.")
	flags.String("preview", "", "Preview image for the take.")
	flags.Float64("trim-start", 0, "Seconds to trim from the capture start.")
	flags.Int64("started-at", 0, "Unix start time for the take.")
	flags.String("target", "", "Capture target for the take.")
	flags.String("target-kind", "", "Capture target kind.")
	flags.String("target-label", "", "User-facing target label.")
	flags.String("telemetry", "", "Pointer telemetry log for the take.")
	flags.String("job", "", "Runtime save job this process owns.")
	flags.Bool("manual-zoom-rigid", false, "The live manual zoom used the rigid attached camera.")
	flags.String("notification", "", "Title for the saved-take notification.")
	flags.Bool("no-telemetry", false, "Do not attach the live session's telemetry to this save.")
	flags.String("keys", "", "Keyboard log for the bundle.")
	flags.String("pauses", "", "JSON pause spans to remove from the bundle timeline.")
	flags.String("zoom", "", "Live manual-zoom trace for the bundle.")
	flags.String("monitor", "", "Monitor name for the bundle.")
	flags.String("backend", "", "Capture backend for the bundle.")
	flags.Int64("started-us", 0, "CLOCK_MONOTONIC start for the bundle.")
	flags.Int64("stopped-us", 0, "CLOCK_MONOTONIC stop for the bundle.")
	flags.Int64("first-frame-us", 0, "First-frame fallback for the bundle.")
	flags.Bool("audio-desktop", false, "The bundle captured desktop audio.")
	flags.Bool("audio-mic", false, "The bundle captured microphone audio.")
	flags.String("audio-device", "", "Microphone device for the bundle.")
	flags.String("quality", "", "Capture quality frozen with this bundle.")
	flags.String("resolution", "", "Output resolution frozen with this bundle.")
	flags.String("export-quality", "", "Export quality frozen with this bundle.")
	flags.Int64("fps", 0, "Frame rate frozen with this bundle.")
	flags.Bool("cursor", false, "Cursor visibility frozen with this bundle.")
	flags.Bool("open-editor", false, "Open the editor after a bundle save.")
	flags.Bool("render-after-take", false, "Render the bundle after saving.")
	flags.String("overlay-exclusion", "", "Overlay exclusion mode for the bundle.")

	renderBundle := &cobra.Command{
		Use:    "__render",
		Short:  "Internal child process that renders a saved bundle.",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			bundleDir, _ := cmd.Flags().GetString("bundle")
			output, _ := cmd.Flags().GetString("output")
			job, _ := cmd.Flags().GetString("job")
			if job != "" {
				defer history.RemoveJob(svc.Paths, job)
			}
			if err := svc.Save.RenderBundle(cmd.Context(), bundleDir, output, job); err != nil {
				platform.Notify("Reel", "The take is saved, but rendering failed. Press e to export it.", "normal")
				return err
			}
			return nil
		},
	}
	renderBundle.Flags().String("bundle", "", "Bundle to render.")
	renderBundle.Flags().String("output", "", "Video to publish.")
	renderBundle.Flags().String("job", "", "Runtime render job this process owns.")
	root.AddCommand(finalize, renderBundle)
}
