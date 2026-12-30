// Package bundle writes the recording bundle the Reel editor reads.
//
// A bundle is a directory: screen.mp4 holds the cursor-free capture,
// screen.mp4.ts anchors its first frame, capture.json describes the capture,
// and input.jsonl holds pointer and keyboard events in video pixels. The
// editor owns the format; the recorder only produces it.
package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// Extension is the bundle directory suffix.
const Extension = ".reel"

// IsBundle reports an editable bundle directory, including the legacy
// extensions a renamed install still opens.
func IsBundle(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, suffix := range []string{Extension, ".omareel", ".omarecord"} {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// FormatVersion is the bundle contract this writer produces.
const FormatVersion = 1

// Capture describes what the encoder recorded.
type Capture struct {
	Mode    string
	Monitor string
	Target  string
	X       float64
	Y       float64
	Width   float64
	Height  float64
	Scale   float64
	// GeometryKnown says the source rectangle was recovered from the target
	// or telemetry, rather than guessed from the encoded frame dimensions.
	GeometryKnown bool
	FrameWidth    int
	FrameHeight   int
	FPS           int64
	Backend       string
	// Quality, Resolution, and ExportQuality are the output choices frozen
	// with the take. The editor starts its project from them.
	Quality       string
	Resolution    string
	ExportQuality string
}

// Audio describes the audio the capture asked for.
type Audio struct {
	Desktop  bool
	Mic      bool
	Device   string
	Enabled  bool
	HasAudio bool
}

// Camera describes an optional camera track beside the screen.
type Camera struct {
	Device          string
	RequestedHeight int
	Width           int
	Height          int
	FPS             float64
	FirstFrameUS    int64
	Rotation        int
	FlipHorizontal  bool
	Shape           string
	Radius          float64
	Size            float64
	Position        string
	Backend         string
}

// Spec is everything the writer needs to finish one bundle.
type Spec struct {
	Dir       string
	Source    string
	Telemetry string
	Keys      string
	// Zoom is the live manual-zoom trace written while the take ran.
	Zoom string
	// EditableZoom is true when the capture plugin copies the scene at 1x, so
	// the editor applies the recorded manual zooms instead of treating them as
	// already baked into screen.mp4.
	EditableZoom bool
	// ManualZoomRigid records that the live manual zoom used the attached rigid
	// camera (the point under the pointer pinned to the centre). The editor
	// applies the same centring.
	ManualZoomRigid bool
	Capture         Capture
	Audio           Audio
	Camera          *Camera
	// TrimStart trims the head of the capture and shifts the first frame.
	TrimStart float64
	// Pauses are CLOCK_MONOTONIC pause spans removed from the camera and event timelines.
	Pauses []PauseSpan
	// StartedUS and StoppedUS are CLOCK_MONOTONIC microseconds.
	StartedUS int64
	StoppedUS int64
	// FirstFrameUS is the fallback when the encoder wrote no .ts marker.
	FirstFrameUS int64
	// OverlayExclusion is "plugin" or "fallback"; the editor only reports it.
	OverlayExclusion string
	// Cursor is the editor cursor visibility frozen with the take. Older
	// bundles omit it and keep following reel.json.
	Cursor *bool
}

// Finalize publishes a raw capture as a bundle. It is idempotent enough to be
// re-run over a half-written bundle: temporary files are renamed into place.
func Finalize(ctx context.Context, spec Spec) error {
	if spec.Dir == "" {
		return fmt.Errorf("bundle: no directory")
	}
	if err := os.MkdirAll(spec.Dir, 0o700); err != nil {
		return fmt.Errorf("bundle: cannot create %s: %w", spec.Dir, err)
	}
	_ = os.Chmod(spec.Dir, 0o700)
	spec.Pauses = normalizePauses(spec.Pauses)

	screen := filepath.Join(spec.Dir, "screen.mp4")
	if err := moveInto(spec.Source, screen); err != nil {
		return err
	}
	if spec.TrimStart > 0 {
		if err := trimStart(ctx, screen, spec.TrimStart); err != nil {
			return err
		}
	}
	firstFrame, err := ensureTimestamp(screen, spec.FirstFrameUS)
	if err != nil {
		return err
	}
	duration := platform.DurationOf(screen)
	if spec.StartedUS == 0 {
		spec.StartedUS = firstFrame
	}
	if spec.StoppedUS == 0 {
		spec.StoppedUS = firstFrame + int64(duration*1_000_000)
	}

	if spec.Camera == nil {
		if meta, ok := readCameraMeta(spec.Dir); ok {
			cameraPath := filepath.Join(spec.Dir, "camera.mp4")
			if platform.IsRegularFile(cameraPath) {
				if width, height := ProbeSize(cameraPath); width > 0 && height > 0 {
					meta.Width, meta.Height = width, height
				}
				if first, ok := readFirstFrame(cameraPath + ".ts"); ok {
					meta.FirstFrameUS = first
				}
				spec.Camera = cameraFromMeta(meta)
			}
		}
	}
	if spec.Camera != nil && spec.Camera.FirstFrameUS > 0 {
		cameraPath := filepath.Join(spec.Dir, "camera.mp4")
		if platform.IsRegularFile(cameraPath) {
			trimmedFirst, err := trimCamera(
				ctx, cameraPath, spec.Camera.FirstFrameUS, firstFrame, spec.StoppedUS, spec.Pauses,
			)
			if err != nil {
				return err
			}
			if trimmedFirst != spec.Camera.FirstFrameUS {
				shift := trimmedFirst - spec.Camera.FirstFrameUS
				if err := shiftCameraSidecars(spec.Dir, cameraPath, shift); err != nil {
					return err
				}
				spec.Camera.FirstFrameUS = trimmedFirst
			}
		}
	}
	bakedZoom, err := writeInputLog(filepath.Join(spec.Dir, "input.jsonl"), spec.Telemetry, spec.Keys, firstFrame, spec.Pauses)
	if err != nil {
		return err
	}
	zooms := manualZooms(spec, firstFrame, duration)
	bakedZoom = bakedZoom || len(zooms) > 0
	capture := captureJSON{
		Version:          FormatVersion,
		Backend:          spec.Capture.Backend,
		FPS:              spec.Capture.FPS,
		Quality:          spec.Capture.Quality,
		Resolution:       spec.Capture.Resolution,
		ExportQuality:    spec.Capture.ExportQuality,
		OverlayExclusion: spec.OverlayExclusion,
		// A saved take starts from its capture, manual zooms, and cursor only.
		// Click effects, click sound, keystrokes, backgrounds, and the camera
		// bubble are added in the editor, never carried from the last take.
		Raw:        true,
		ManualZoom: bakedZoom,
		Cursor:     spec.Cursor,
		Width:      spec.Capture.FrameWidth,
		Height:     spec.Capture.FrameHeight,
		Mode:       spec.Capture.Mode,
		Region: regionJSON{
			X: spec.Capture.X,
			Y: spec.Capture.Y,
			W: spec.Capture.Width,
			H: spec.Capture.Height,
		},
		Scale:        spec.Capture.Scale,
		Monitor:      spec.Capture.Monitor,
		FirstFrameUS: firstFrame,
		StartedUS:    spec.StartedUS,
		StoppedUS:    spec.StoppedUS,
		Audio: audioJSON{
			Desktop:          spec.Audio.Desktop,
			Mic:              spec.Audio.Mic,
			MicrophoneDevice: spec.Audio.Device,
		},
	}
	capture.Camera = captureCamera(spec.Camera)
	if err := writeJSON(filepath.Join(spec.Dir, "capture.json"), capture); err != nil {
		return err
	}
	// A take with manual zoom gets its project up front: the capture stays at
	// 1x, the editor applies these editable intervals, and it must not generate
	// click zooms over the user's live zoom. A take without manual zoom has no
	// project yet, and the editor creates one with its usual auto zooms.
	if len(zooms) > 0 {
		if err := writeProject(filepath.Join(spec.Dir, "project.json"), spec, duration, zooms); err != nil {
			return err
		}
	}

	thumb := filepath.Join(spec.Dir, "thumb.jpg")
	if !platform.IsRegularFile(thumb) {
		_ = makeThumb(ctx, screen, thumb)
	}
	return nil
}

// cameraFromMeta restores every recorded camera fact, including the bubble
// size and corner the panel chose.
func cameraFromMeta(meta cameraMeta) *Camera {
	return &Camera{
		Device:          meta.Device,
		RequestedHeight: meta.RequestedHeight,
		Width:           meta.Width,
		Height:          meta.Height,
		FPS:             float64(meta.FPS),
		FirstFrameUS:    meta.FirstFrameUS,
		Rotation:        meta.Rotation,
		FlipHorizontal:  meta.FlipHorizontal,
		Shape:           meta.Shape,
		Radius:          meta.Radius,
		Size:            meta.Size,
		Position:        meta.Position,
		Backend:         meta.Backend,
	}
}

// captureCamera is the camera block of capture.json: the track's facts plus the
// bubble style the editor starts a new project with.
func captureCamera(camera *Camera) *cameraJSON {
	if camera == nil {
		return nil
	}
	size, position := cameraStyle(camera)
	return &cameraJSON{
		Device:          camera.Device,
		RequestedHeight: camera.RequestedHeight,
		Width:           camera.Width,
		Height:          camera.Height,
		FPS:             camera.FPS,
		FirstFrameUS:    camera.FirstFrameUS,
		Backend:         camera.Backend,
		Rotation:        camera.Rotation,
		FlipHorizontal:  camera.FlipHorizontal,
		Shape:           camera.Shape,
		Radius:          camera.Radius,
		Size:            size,
		Position:        position,
	}
}

// cameraStyle resolves the bubble size and corner, keeping an older camera
// track (no style) at the editor's former default.
func cameraStyle(camera *Camera) (float64, string) {
	size := camera.Size
	if size <= 0 {
		size = CameraSizeFraction("")
	}
	position := camera.Position
	if position == "" {
		position = cameraPosition
	}
	return size, position
}

// moveInto moves a raw capture into the bundle. A source already at the target
// is left alone.
func moveInto(source, target string) error {
	if source == "" {
		return fmt.Errorf("bundle: no capture file")
	}
	if filepath.Clean(source) == filepath.Clean(target) {
		if !platform.IsRegularFile(target) {
			return fmt.Errorf("bundle: capture %s is missing", target)
		}
		return nil
	}
	if !platform.IsRegularFile(source) {
		return fmt.Errorf("bundle: capture %s is missing", source)
	}
	// The encoder writes its first-frame marker beside the capture. It must
	// travel with the video, not be replaced by a synthesized estimate.
	if platform.IsRegularFile(source + ".ts") {
		_ = os.Rename(source+".ts", target+".ts")
		if !platform.IsRegularFile(target + ".ts") {
			if err := platform.CopyFile(source+".ts", target+".ts"); err == nil {
				platform.RemoveQuiet(source + ".ts")
			}
		}
	}
	// Rename keeps the recording instant; a cross-device fallback copies.
	if err := os.Rename(source, target); err != nil {
		if copyErr := platform.CopyFile(source, target); copyErr != nil {
			return fmt.Errorf("bundle: cannot move %s into %s: %w", source, target, err)
		}
		platform.RemoveQuiet(source)
	}
	_ = os.Chmod(target, 0o600)
	return nil
}

// ensureTimestamp returns the first frame in CLOCK_MONOTONIC microseconds. It
// reads the encoder's marker when present and writes the two-column form the
// editor expects when it is missing.
func ensureTimestamp(screen string, fallback int64) (int64, error) {
	marker := screen + ".ts"
	if first, ok := readFirstFrame(marker); ok {
		return first, nil
	}
	if fallback <= 0 {
		info, err := os.Stat(screen)
		if err != nil {
			return 0, fmt.Errorf("bundle: cannot stat %s: %w", screen, err)
		}
		fallback = info.ModTime().UnixMicro()
	}
	realtime := time.Now().UnixMicro()
	body := fmt.Sprintf("monotonic_microsec\trealtime_microsec\n%d\t%d\n", fallback, realtime)
	if err := platform.WriteAtomic(marker, body); err != nil {
		return 0, err
	}
	_ = os.Chmod(marker, 0o600)
	return fallback, nil
}

// readFirstFrame reads either the two-column marker or gpu-screen-recorder's
// one-number file.
func readFirstFrame(path string) (int64, bool) {
	text, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(text), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		value, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || value <= 0 {
			continue
		}
		return value, true
	}
	return 0, false
}

// trimStart cuts the head of the capture and keeps the rest contiguous. The
// countdown runs before capture in bundle mode, so this is only a fallback for
// a take stopped by newer code during its countdown.
func trimStart(ctx context.Context, screen string, seconds float64) error {
	work := strings.TrimSuffix(screen, filepath.Ext(screen)) + ".trim.mp4"
	args := []string{
		"-y", "-loglevel", "error",
		"-ss", strconv.FormatFloat(seconds, 'f', 3, 64),
		"-i", screen,
		"-c", "copy", "-avoid_negative_ts", "make_zero",
		work,
	}
	if err := runFFmpeg(ctx, args); err != nil {
		platform.RemoveQuiet(work)
		return fmt.Errorf("bundle: cannot trim the countdown: %w", err)
	}
	if !platform.IsRegularFile(work) {
		return fmt.Errorf("bundle: the trimmed capture is missing")
	}
	if err := os.Rename(work, screen); err != nil {
		platform.RemoveQuiet(work)
		return err
	}
	// The marker's first frame moves with the cut.
	if first, ok := readFirstFrame(screen + ".ts"); ok {
		shifted := first + int64(math.Round(seconds*1_000_000))
		_ = platform.WriteAtomic(screen+".ts", fmt.Sprintf(
			"monotonic_microsec\trealtime_microsec\n%d\t%d\n", shifted, time.Now().UnixMicro(),
		))
	}
	return nil
}

// trimCamera re-encodes camera.mp4 without footage before the screen's first
// frame, after the take stopped, or during paused intervals, so the camera
// timeline starts and ends with the screen capture. It returns the camera's
// new first-frame time.
func trimCamera(
	ctx context.Context,
	camera string,
	cameraFirstUS, screenFirstUS, stoppedUS int64,
	pauses []PauseSpan,
) (int64, error) {
	cameraDuration := platform.DurationOf(camera)
	if cameraDuration <= 0 {
		return cameraFirstUS, nil
	}
	cameraEndUS := cameraFirstUS + int64(math.Round(cameraDuration*1_000_000))
	var segments []PauseSpan
	if screenFirstUS > cameraFirstUS {
		end := min(screenFirstUS, cameraEndUS)
		if end > cameraFirstUS {
			segments = append(segments, PauseSpan{StartUS: cameraFirstUS, EndUS: end})
		}
	}
	// The camera keeps recording while the screen encoder and take owner shut
	// down. Cut everything captured after the user pressed Stop so it never
	// reaches the published bundle.
	if stoppedUS > cameraFirstUS && stoppedUS < cameraEndUS {
		segments = append(segments, PauseSpan{StartUS: stoppedUS, EndUS: cameraEndUS})
	}
	for _, pause := range pauses {
		start := max(pause.StartUS, cameraFirstUS)
		end := min(pause.EndUS, cameraEndUS)
		if end > start {
			segments = append(segments, PauseSpan{StartUS: start, EndUS: end})
		}
	}
	segments = normalizePauses(segments)
	if len(segments) == 0 {
		return cameraFirstUS, nil
	}
	conditions := make([]string, 0, len(segments))
	shifts := make([]string, 0, len(segments))
	for _, segment := range segments {
		start := float64(segment.StartUS-cameraFirstUS) / 1_000_000
		end := float64(segment.EndUS-cameraFirstUS) / 1_000_000
		duration := end - start
		conditions = append(conditions, fmt.Sprintf("gte(t,%.6f)*lt(t,%.6f)", start, end))
		shifts = append(shifts, fmt.Sprintf("if(gte(T,%.6f),%.6f,0)", start, duration))
	}
	filter := fmt.Sprintf(
		"select='not(%s)',setpts='(T-(%s))/TB'",
		strings.Join(conditions, "+"),
		strings.Join(shifts, "+"),
	)
	work := strings.TrimSuffix(camera, filepath.Ext(camera)) + ".running.mp4"
	args := []string{
		"-y", "-loglevel", "error",
		"-i", camera,
		"-vf", filter,
		"-an",
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "23",
		"-pix_fmt", "yuv420p",
		"-movflags", "+frag_every_frame+empty_moov+default_base_moof",
		work,
	}
	if err := runFFmpeg(ctx, args); err != nil {
		platform.RemoveQuiet(work)
		return cameraFirstUS, fmt.Errorf("bundle: cannot trim the camera track: %w", err)
	}
	if !platform.IsRegularFile(work) {
		return cameraFirstUS, fmt.Errorf("bundle: the trimmed camera track is missing")
	}
	if err := os.Chmod(work, 0o600); err != nil {
		platform.RemoveQuiet(work)
		return cameraFirstUS, err
	}
	if err := os.Rename(work, camera); err != nil {
		platform.RemoveQuiet(work)
		return cameraFirstUS, err
	}
	newFirstUS := cameraFirstUS
	if screenFirstUS > newFirstUS {
		newFirstUS = min(screenFirstUS, cameraEndUS)
	}
	return newFirstUS, nil
}

// shiftCameraSidecars keeps camera.mp4.ts and camera.meta.json aligned with a
// camera track whose head was trimmed.
func shiftCameraSidecars(dir, camera string, shiftUS int64) error {
	if shiftUS <= 0 {
		return nil
	}
	if err := shiftCameraMarker(camera+".ts", shiftUS); err != nil {
		return err
	}
	if meta, ok := readCameraMeta(dir); ok {
		meta.FirstFrameUS += shiftUS
		if err := writeJSON(filepath.Join(dir, "camera.meta.json"), meta); err != nil {
			return err
		}
	}
	return nil
}

func shiftCameraMarker(path string, shiftUS int64) error {
	body, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		mono, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		mono += shiftUS
		if len(fields) >= 2 {
			real, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				break
			}
			return platform.WriteAtomic(path, fmt.Sprintf(
				"monotonic_microsec\trealtime_microsec\n%d\t%d\n", mono, real+shiftUS,
			))
		}
		return platform.WriteAtomic(path, strconv.FormatInt(mono, 10)+"\n")
	}
	return nil
}

func makeThumb(ctx context.Context, screen, thumb string) bool {
	args := []string{"-y", "-loglevel", "error", "-i", screen, "-frames:v", "1", "-q:v", "3", thumb}
	if err := runFFmpeg(ctx, args); err != nil {
		return false
	}
	_ = os.Chmod(thumb, 0o600)
	return platform.IsRegularFile(thumb)
}

func runFFmpeg(ctx context.Context, args []string) error {
	command := exec.CommandContext(ctx, "ffmpeg", args...)
	command.Stdin = nil
	return command.Run()
}

func writeJSON(path string, value any) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := platform.WriteAtomic(path, string(body)); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

type captureJSON struct {
	Version          int    `json:"version"`
	Backend          string `json:"backend"`
	FPS              int64  `json:"fps"`
	Quality          string `json:"quality,omitempty"`
	Resolution       string `json:"resolution,omitempty"`
	ExportQuality    string `json:"exportQuality,omitempty"`
	OverlayExclusion string `json:"overlay_exclusion"`
	// Raw marks a take whose saved render keeps only the capture, manual zooms,
	// and cursor; the editor starts its effects neutral and can add them back.
	Raw        bool `json:"raw,omitempty"`
	ManualZoom bool `json:"manual_zoom,omitempty"`
	// Cursor is the panel's Record cursor choice when the take started.
	Cursor *bool `json:"cursor,omitempty"`
	// AutoZoom stays false for new takes. Old bundles may carry true and the
	// editor still reads it; new click zooms come from the editor action.
	AutoZoom     bool        `json:"auto_zoom"`
	Width        int         `json:"width"`
	Height       int         `json:"height"`
	Mode         string      `json:"mode"`
	Region       regionJSON  `json:"region"`
	Scale        float64     `json:"scale"`
	Monitor      string      `json:"monitor"`
	FirstFrameUS int64       `json:"first_frame_us"`
	StartedUS    int64       `json:"started_us"`
	StoppedUS    int64       `json:"stopped_us"`
	Audio        audioJSON   `json:"audio"`
	Camera       *cameraJSON `json:"camera,omitempty"`
}

type regionJSON struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type audioJSON struct {
	Desktop          bool   `json:"desktop"`
	Mic              bool   `json:"mic"`
	MicrophoneDevice string `json:"microphoneDevice"`
}

type cameraJSON struct {
	Device          string  `json:"device"`
	RequestedHeight int     `json:"requestedHeight"`
	Width           int     `json:"width"`
	Height          int     `json:"height"`
	FPS             float64 `json:"fps"`
	FirstFrameUS    int64   `json:"first_frame_us"`
	Backend         string  `json:"backend"`
	Rotation        int     `json:"rotation"`
	FlipHorizontal  bool    `json:"flipHorizontal"`
	Shape           string  `json:"shape"`
	Radius          float64 `json:"radius"`
	Size            float64 `json:"size,omitempty"`
	Position        string  `json:"position,omitempty"`
}
