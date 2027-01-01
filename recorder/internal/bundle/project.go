package bundle

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/platform"
)

// ManualZoom is one live manual-zoom interval in source time. X and Y are
// normalized frame coordinates where the zoom centred.
type ManualZoom struct {
	Start     float64
	End       float64
	Level     float64
	X         float64
	Y         float64
	Keyframes []ManualZoomKeyframe
}

// ManualZoomKeyframe is the zoom level and centre at one instant.
type ManualZoomKeyframe struct {
	T     float64
	Level float64
	X     float64
	Y     float64
}

type traceSource struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Scale  float64 `json:"scale,omitempty"`
}

type traceSample struct {
	TUS    int64        `json:"t_us"`
	Zoom   float64      `json:"zoom"`
	X      float64      `json:"x"`
	Y      float64      `json:"y"`
	Source *traceSource `json:"source,omitempty"`
}

type zoomSample struct {
	t     int64
	zoom  float64
	xNorm float64
	yNorm float64
}

// manualZooms reads the take's live zoom trace and turns it into the intervals
// the editor shows. A trace written by the recorder is preferred; older takes
// fall back to the pointer telemetry's sync lines.
func manualZooms(spec Spec, firstFrameUS int64, duration float64) []ManualZoom {
	samples := traceSamples(spec)
	if len(samples) == 0 {
		samples = telemetryZoomSamples(spec.Telemetry, spec.Pauses)
	}
	return buildManualZooms(samples, firstFrameUS, duration)
}

func traceSamples(spec Spec) []zoomSample {
	if spec.Zoom == "" || !platform.IsRegularFile(spec.Zoom) {
		return nil
	}
	file, err := os.Open(spec.Zoom)
	if err != nil {
		return nil
	}
	defer file.Close()
	fallbackRegion := logicalRegion(spec.Capture)
	fallback := traceSource{
		X: fallbackRegion[0], Y: fallbackRegion[1],
		Width: fallbackRegion[2], Height: fallbackRegion[3],
		Scale: spec.Capture.Scale,
	}
	var samples []zoomSample
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry traceSample
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry.TUS <= 0 || !platform.Finite(entry.Zoom) || entry.Zoom < 1 {
			continue
		}
		source := fallback
		if entry.Source != nil && entry.Source.Width > 0 && entry.Source.Height > 0 &&
			platform.Finite(entry.Source.X) && platform.Finite(entry.Source.Y) &&
			platform.Finite(entry.Source.Width) && platform.Finite(entry.Source.Height) {
			source = *entry.Source
		}
		x, y, ok := normalizeCapturePoint(entry.X, entry.Y, source, spec.Capture.FrameWidth, spec.Capture.FrameHeight)
		if !ok {
			continue
		}
		t, _ := shiftPauseTime(entry.TUS, spec.Pauses)
		samples = append(samples, zoomSample{t: t, zoom: entry.Zoom, xNorm: x, yNorm: y})
	}
	return samples
}

func telemetryZoomSamples(path string, pauses []PauseSpan) []zoomSample {
	if path == "" || !platform.IsRegularFile(path) {
		return nil
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	t0ns := uint64(0)
	frameWidth, frameHeight := 0.0, 0.0
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry telemetryLine
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry.Type == "start" && entry.Capture != nil {
			if entry.T0NS > 0 {
				t0ns = entry.T0NS
			}
			frameWidth = float64(entry.Capture.Width)
			frameHeight = float64(entry.Capture.Height)
		}
	}
	if frameWidth <= 0 || frameHeight <= 0 {
		return nil
	}
	var samples []zoomSample
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry telemetryLine
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry.Type != "sync" && entry.Type != "button" {
			continue
		}
		if !platform.Finite(entry.Zoom) || entry.Zoom < 1 {
			continue
		}
		x := clamp01(entry.X / frameWidth)
		y := clamp01(entry.Y / frameHeight)
		t, _ := shiftPauseTime(rawTime(t0ns, entry.T), pauses)
		samples = append(samples, zoomSample{t: t, zoom: entry.Zoom, xNorm: x, yNorm: y})
	}
	return samples
}

// logicalRegion is the recorded area in compositor coordinates. A portal
// source without its real rectangle must not reuse encoded pixels as logical
// dimensions: global pointer coordinates would land on the wrong content.
func logicalRegion(capture Capture) [4]float64 {
	if capture.Mode == "portal" && !capture.GeometryKnown {
		return [4]float64{}
	}
	width := capture.Width
	height := capture.Height
	if width <= 0 && capture.FrameWidth > 0 && capture.Scale > 0 {
		width = float64(capture.FrameWidth) / capture.Scale
	}
	if height <= 0 && capture.FrameHeight > 0 && capture.Scale > 0 {
		height = float64(capture.FrameHeight) / capture.Scale
	}
	return [4]float64{capture.X, capture.Y, width, height}
}

func normalizeLogical(x, y float64, region [4]float64) (float64, float64) {
	if region[2] <= 0 || region[3] <= 0 || !platform.Finite(x) || !platform.Finite(y) {
		return 0.5, 0.5
	}
	return clamp01((x - region[0]) / region[2]), clamp01((y - region[1]) / region[3])
}

func normalizeCapturePoint(x, y float64, source traceSource, frameWidth, frameHeight int) (float64, float64, bool) {
	if source.Width <= 0 || source.Height <= 0 ||
		!platform.Finite(source.X) || !platform.Finite(source.Y) ||
		!platform.Finite(source.Width) || !platform.Finite(source.Height) ||
		!platform.Finite(x) || !platform.Finite(y) {
		return 0, 0, false
	}
	scale := source.Scale
	if !platform.Finite(scale) || scale <= 0 {
		scale = 1
	}
	if frameWidth <= 0 || frameHeight <= 0 {
		return clamp01((x - source.X) / source.Width), clamp01((y - source.Y) / source.Height), true
	}
	// GPU Screen Recorder fits the current source into the fixed frame and
	// centres it. Use the physical source aspect and size just as it does.
	physicalWidth := source.Width * scale
	physicalHeight := source.Height * scale
	outputWidth, outputHeight := fitTraceResolution(physicalWidth, physicalHeight, frameWidth, frameHeight)
	targetX := frameWidth/2 - outputWidth/2
	targetY := frameHeight/2 - outputHeight/2
	localX := (x - source.X) * scale
	localY := (y - source.Y) * scale
	videoX := float64(targetX) + localX*float64(outputWidth)/physicalWidth
	videoY := float64(targetY) + localY*float64(outputHeight)/physicalHeight
	return clamp01(videoX / float64(frameWidth)), clamp01(videoY / float64(frameHeight)), true
}

// fitTraceResolution mirrors gpu-screen-recorder's scale_keep_aspect_ratio,
// including integer truncation.
func fitTraceResolution(fromWidth, fromHeight float64, capWidth, capHeight int) (int, int) {
	if fromWidth <= 0 || fromHeight <= 0 {
		return capWidth, capHeight
	}
	width := capWidth
	height := int(float64(width) * (fromHeight / fromWidth))
	if height > capHeight {
		ratio := float64(width) / float64(height)
		height = capHeight
		width = int(float64(height) * ratio)
	}
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	return width, height
}

func clamp01(value float64) float64 {
	if !platform.Finite(value) {
		return 0.5
	}
	return math.Min(math.Max(value, 0), 1)
}

func buildManualZooms(samples []zoomSample, firstFrameUS int64, duration float64) []ManualZoom {
	if len(samples) == 0 {
		return nil
	}
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].t < samples[j].t })
	if firstFrameUS <= 0 {
		firstFrameUS = samples[0].t
	}
	duration = math.Max(duration, 0)
	at := func(t int64) float64 {
		return math.Max(float64(t-firstFrameUS)/1_000_000, 0)
	}

	var zooms []ManualZoom
	var active *ManualZoom
	var activeEnd float64
	var lastKeyframe float64
	for _, sample := range samples {
		time := at(sample.t)
		if sample.zoom > 1.01 {
			if active == nil {
				if duration > 0 && time >= duration {
					continue
				}
				zoom := ManualZoom{Start: time, End: time, Level: sample.zoom, X: sample.xNorm, Y: sample.yNorm}
				active = &zoom
				activeEnd = time
				lastKeyframe = math.Inf(-1)
			}
			active.Level = math.Max(active.Level, sample.zoom)
			activeEnd = time
			if sample.zoom >= active.Level {
				active.X, active.Y = sample.xNorm, sample.yNorm
			}
			if time-lastKeyframe >= 0.033 || len(active.Keyframes) == 0 {
				active.Keyframes = append(active.Keyframes, ManualZoomKeyframe{
					T: time, Level: sample.zoom, X: sample.xNorm, Y: sample.yNorm,
				})
				lastKeyframe = time
			}
			continue
		}
		if active != nil {
			active.End = time
			zooms = append(zooms, *active)
			active = nil
		}
	}
	if active != nil {
		// Still zoomed when the take ended: the zoom lasts to the last frame.
		if duration > 0 {
			active.End = duration
		} else {
			active.End = math.Max(activeEnd, active.Start)
		}
		zooms = append(zooms, *active)
	}
	for index := range zooms {
		zoom := &zooms[index]
		if duration > 0 && zoom.End > duration {
			zoom.End = duration
		}
		if zoom.End <= zoom.Start {
			zoom.End = math.Min(zoom.Start+0.1, math.Max(duration, zoom.Start+0.1))
		}
		zoom.Level = math.Max(zoom.Level, 1.05)
		// Keep only keyframes inside the interval.
		frames := zoom.Keyframes[:0]
		for _, frame := range zoom.Keyframes {
			if frame.T >= zoom.Start-0.001 && frame.T <= zoom.End+0.001 {
				frames = append(frames, frame)
			}
		}
		zoom.Keyframes = frames
	}
	return zooms
}

type editorProject struct {
	Version          int           `json:"version"`
	Name             string        `json:"name"`
	ApplySharedStyle bool          `json:"applySharedStyle,omitempty"`
	ManualZoomRigid  bool          `json:"manualZoomRigid,omitempty"`
	Aspect           any           `json:"aspect"`
	Crop             editorCrop    `json:"crop"`
	Clips            []editorClip  `json:"clips"`
	Zooms            []editorZoom  `json:"zooms"`
	Audio            editorAudio   `json:"audio"`
	Camera           *editorCamera `json:"camera,omitempty"`
	Export           editorExport  `json:"export"`
}

type editorExport struct {
	Format  string          `json:"format"`
	FPS     int64           `json:"fps"`
	Height  int             `json:"height"`
	Quality string          `json:"quality"`
	Gif     editorGifExport `json:"gif"`
}

type editorGifExport struct {
	FPS     int64  `json:"fps"`
	Height  int    `json:"height"`
	Quality string `json:"quality"`
	Loop    bool   `json:"loop"`
}

type editorCrop struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type editorClip struct {
	ID    string  `json:"id"`
	In    float64 `json:"in"`
	Out   float64 `json:"out"`
	Speed float64 `json:"speed"`
}

type editorZoomTarget struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type editorZoomKeyframe struct {
	T    float64 `json:"t"`
	Zoom float64 `json:"zoom"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

type editorZoom struct {
	ID        string               `json:"id"`
	Start     float64              `json:"start"`
	End       float64              `json:"end"`
	Level     float64              `json:"level"`
	Target    editorZoomTarget     `json:"target"`
	Baked     bool                 `json:"baked,omitempty"`
	Manual    bool                 `json:"manual,omitempty"`
	Keyframes []editorZoomKeyframe `json:"keyframes,omitempty"`
}

type editorAudio struct {
	Desktop bool `json:"desktop"`
	Mic     bool `json:"mic"`
}

type editorCamera struct {
	Enabled        bool    `json:"enabled"`
	Rotation       int     `json:"rotation,omitempty"`
	FlipHorizontal bool    `json:"flipHorizontal,omitempty"`
	Shape          string  `json:"shape,omitempty"`
	Radius         float64 `json:"radius"`
	Size           float64 `json:"size,omitempty"`
	Position       string  `json:"position,omitempty"`
}

// editorExportFor freezes the take's output preset into the project the
// recorder writes. The panel keeps six capture levels; the editor exports at
// three share presets and at the same frame rate and size the take was
// recorded with.
func editorExportFor(capture Capture) editorExport {
	fps := capture.FPS
	if fps <= 0 {
		fps = 60
	}
	return editorExport{
		Format:  "mp4",
		FPS:     fps,
		Height:  exportHeightFor(capture.Resolution, capture.FrameHeight),
		Quality: config.NormalizeExportQuality(capture.ExportQuality, capture.Quality),
		Gif:     editorGifExport{FPS: 15, Height: 480, Quality: "studio", Loop: true},
	}
}

// exportHeightFor reads the shared resolution choice. Native (0x0 or empty)
// keeps the source height; a cap such as 1920x1080 becomes 1080.
func exportHeightFor(resolution string, source int) int {
	if source <= 0 {
		source = 1080
	}
	resolution = strings.TrimSpace(strings.ToLower(resolution))
	if resolution == "" || resolution == "0x0" {
		return source
	}
	if parts := strings.SplitN(resolution, "x", 2); len(parts) == 2 {
		if height, err := strconv.Atoi(parts[1]); err == nil && height > 0 {
			return height
		}
	}
	return source
}

// writeProject writes the minimal editor project for a take with manual zoom.
// The 0.57 plugin captures the source at 1x, so the zoom segments are editable:
// the editor applies them from their keyframes and level/target. A 0.56 plugin
// build already magnified screen.mp4; its segments are marked baked and stay
// read-only.
func writeProject(path string, spec Spec, duration float64, zooms []ManualZoom) error {
	project := editorProject{
		Version:          FormatVersion,
		Name:             ProjectName(spec.Dir),
		ApplySharedStyle: true,
		ManualZoomRigid:  spec.ManualZoomRigid,
		Aspect:           nil,
		Crop:             editorCrop{W: 1, H: 1},
		Clips: []editorClip{{
			ID: "c1", In: 0, Out: math.Max(duration, 0), Speed: 1,
		}},
		Audio:  editorAudio{Desktop: spec.Audio.Desktop, Mic: spec.Audio.Mic},
		Export: editorExportFor(spec.Capture),
	}
	for index, zoom := range zooms {
		segment := editorZoom{
			ID:     "m" + strconv.Itoa(index+1),
			Start:  roundSeconds(zoom.Start),
			End:    roundSeconds(zoom.End),
			Level:  roundSeconds(zoom.Level),
			Target: editorZoomTarget{X: roundSeconds(zoom.X), Y: roundSeconds(zoom.Y)},
			Baked:  !spec.EditableZoom,
			Manual: true,
		}
		for _, frame := range zoom.Keyframes {
			segment.Keyframes = append(segment.Keyframes, editorZoomKeyframe{
				T:    roundSeconds(frame.T),
				Zoom: roundSeconds(frame.Level),
				X:    roundSeconds(frame.X),
				Y:    roundSeconds(frame.Y),
			})
		}
		project.Zooms = append(project.Zooms, segment)
	}
	if spec.Camera != nil {
		size, position := cameraStyle(spec.Camera)
		project.Camera = &editorCamera{
			Enabled:        true,
			Rotation:       spec.Camera.Rotation,
			FlipHorizontal: spec.Camera.FlipHorizontal,
			Shape:          spec.Camera.Shape,
			Radius:         spec.Camera.Radius,
			Size:           size,
			Position:       position,
		}
	}
	return writeJSON(path, project)
}

// ProjectName is the name a project takes from its bundle directory: the
// directory name without `.reel` or the older bundle suffixes. The editor uses
// it when it creates a project, and a rename keeps an existing project in step.
func ProjectName(dir string) string {
	name := filepath.Base(filepath.Clean(dir))
	for _, suffix := range []string{Extension, ".omareel", ".omarecord"} {
		if strings.HasSuffix(name, suffix) {
			return strings.TrimSuffix(name, suffix)
		}
	}
	return name
}

func roundSeconds(value float64) float64 {
	if !platform.Finite(value) {
		return 0
	}
	return math.Round(value*1000) / 1000
}
