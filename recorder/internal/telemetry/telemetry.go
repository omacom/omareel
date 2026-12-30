package telemetry

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/omacom/reel/internal/capture"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/process"
	"golang.org/x/sys/unix"
)

// The telemetry file's format version and clock name.
const (
	telemetryVersion = 1
	telemetryClock   = "CLOCK_MONOTONIC"
)

// SourceError is a short reason a telemetry source could not start.
type SourceError string

const (
	SourceErrorInputGroup        SourceError = "input-group"
	SourceErrorNoDevice          SourceError = "no-device"
	SourceErrorOpenFailed        SourceError = "open-failed"
	SourceErrorNoMonitor         SourceError = "no-monitor"
	SourceErrorUnsupportedTarget SourceError = "unsupported-target"
)

func (e SourceError) Code() string {
	if e == "" {
		return "unknown"
	}
	return string(e)
}

// hint is the fix a user can act on, when there is one.
func (e SourceError) Hint() (string, bool) {
	if e == SourceErrorInputGroup {
		return "add your user to the input group, then log in again", true
	}
	return "", false
}

// CaptureSpace is the source rectangle and the encoded frame it becomes.
type CaptureSpace struct {
	kind         string
	target       string
	monitor      string
	x            float64
	y            float64
	sourceWidth  float64
	sourceHeight float64
	width        uint32
	height       uint32
	scale        float64
	transform    int64
	refresh      func() (PortalSource, bool)
}

// PortalSource is the active desktop-portal capture source the compositor
// reported. X and Y are global logical coordinates; SourceWidth and
// SourceHeight are the physical pixels those logical coordinates map to.
type PortalSource struct {
	Monitor      string
	X            float64
	Y            float64
	SourceWidth  float64
	SourceHeight float64
	Scale        float64
}

// resolveCaptureSpace resolves the encoded frame and the logical-to-pixel
// mapping for a target.
func ResolveCaptureSpace(target, kind, monitorName, resolution string) (*CaptureSpace, SourceError) {
	monitors := capture.Monitors()
	if len(monitors) == 0 {
		return nil, SourceErrorNoMonitor
	}
	if name, ok := strings.CutPrefix(target, "monitor:"); ok {
		monitor, found := findMonitor(monitors, name)
		if !found {
			return nil, SourceErrorNoMonitor
		}
		sourceWidth, sourceHeight := monitorPixelsF(monitor)
		if sourceWidth <= 0 || sourceHeight <= 0 {
			return nil, SourceErrorNoMonitor
		}
		space := (&CaptureSpace{
			kind:         kind,
			target:       target,
			monitor:      name,
			x:            float64(monitor.X),
			y:            float64(monitor.Y),
			sourceWidth:  sourceWidth,
			sourceHeight: sourceHeight,
			scale:        positiveScale(monitor.Scale),
			transform:    monitor.Transform,
		}).WithResolution(resolution)
		return &space, ""
	}
	if target == "portal" {
		if monitorName == "" {
			return nil, SourceErrorUnsupportedTarget
		}
		monitor, found := findMonitor(monitors, monitorName)
		if !found {
			return nil, SourceErrorNoMonitor
		}
		sourceWidth, sourceHeight := monitorPixelsF(monitor)
		if sourceWidth <= 0 || sourceHeight <= 0 {
			return nil, SourceErrorNoMonitor
		}
		space := (&CaptureSpace{
			kind:         kind,
			target:       target,
			monitor:      monitorName,
			x:            float64(monitor.X),
			y:            float64(monitor.Y),
			sourceWidth:  sourceWidth,
			sourceHeight: sourceHeight,
			scale:        positiveScale(monitor.Scale),
			transform:    monitor.Transform,
		}).WithResolution(resolution)
		return &space, ""
	}

	body, ok := strings.CutPrefix(target, "region:")
	if !ok {
		return nil, SourceErrorUnsupportedTarget
	}
	regionWidth, regionHeight, x, y, ok := capture.ParseGeometry(body)
	if !ok {
		return nil, SourceErrorUnsupportedTarget
	}
	scale := 1.0
	if monitor, ok := monitorForRegion(monitors, x, y, int64(regionWidth), int64(regionHeight)); ok {
		scale = positiveScale(monitor.Scale)
	}
	sourceWidth, sourceHeight := regionPixels(x, y, int64(regionWidth), int64(regionHeight), scale)
	if sourceWidth <= 0 || sourceHeight <= 0 {
		return nil, SourceErrorUnsupportedTarget
	}
	monitor := monitorName
	if monitor == "" {
		if found, ok := monitorForRegion(monitors, x, y, int64(regionWidth), int64(regionHeight)); ok {
			monitor = found.Name
		}
	}
	transform := int64(0)
	for _, candidate := range monitors {
		if candidate.Name == monitor {
			transform = candidate.Transform
			break
		}
	}
	space := (&CaptureSpace{
		kind:         kind,
		target:       target,
		monitor:      monitor,
		x:            float64(x),
		y:            float64(y),
		sourceWidth:  sourceWidth,
		sourceHeight: sourceHeight,
		scale:        scale,
		transform:    transform,
	}).WithResolution(resolution)
	return &space, ""
}

func validPortalSource(source PortalSource) bool {
	return source.SourceWidth > 0 && source.SourceHeight > 0 && source.Scale > 0 &&
		platform.Finite(source.X) && platform.Finite(source.Y) &&
		platform.Finite(source.SourceWidth) && platform.Finite(source.SourceHeight) &&
		platform.Finite(source.Scale)
}

// ResolvePortalCaptureSpace maps the source a desktop-portal take actually
// selected. Portal sources can be windows or scaled outputs, so the compositor
// reports their rectangle rather than the target string carrying it.
func ResolvePortalCaptureSpace(source PortalSource, resolution string) (*CaptureSpace, SourceError) {
	if !validPortalSource(source) {
		return nil, SourceErrorUnsupportedTarget
	}
	space := (&CaptureSpace{
		kind:         "portal",
		target:       "portal",
		monitor:      source.Monitor,
		x:            source.X,
		y:            source.Y,
		sourceWidth:  source.SourceWidth,
		sourceHeight: source.SourceHeight,
		scale:        source.Scale,
	}).WithResolution(resolution)
	return &space, ""
}

// SetPortalSource makes later coordinate mappings follow a source that can
// move, such as a portal-captured window. The encoded frame size stays fixed.
func (s *CaptureSpace) SetPortalSource(source func() (PortalSource, bool)) {
	s.refresh = source
}

func (s *CaptureSpace) refreshSource() {
	if s.refresh == nil {
		return
	}
	source, ok := s.refresh()
	if !ok || !validPortalSource(source) {
		return
	}
	s.monitor = source.Monitor
	s.x = source.X
	s.y = source.Y
	s.sourceWidth = source.SourceWidth
	s.sourceHeight = source.SourceHeight
	s.scale = source.Scale
}

func findMonitor(monitors []capture.Monitor, name string) (capture.Monitor, bool) {
	for _, candidate := range monitors {
		if candidate.Name == name {
			return candidate, true
		}
	}
	return capture.Monitor{}, false
}

// WithResolution returns a copy of the space whose encoded frame has the
// given cap, or the native source dimensions when resolution is empty, "0x0",
// or invalid. gpu-screen-recorder fits the cap while preserving the source
// aspect ratio, so a 4:3 source capped at 1920x1080 encodes at 1440x1080.
func (s *CaptureSpace) WithResolution(resolution string) CaptureSpace {
	result := *s
	if width, height, ok := parseCaptureResolution(resolution); ok {
		result.width, result.height = fitCaptureResolution(s.sourceWidth, s.sourceHeight, width, height)
	} else {
		result.width, result.height = uint32(s.sourceWidth), uint32(s.sourceHeight)
	}
	return result
}

// fitCaptureResolution mirrors gpu-screen-recorder's scale_keep_aspect_ratio,
// including its integer truncation after each assignment.
func fitCaptureResolution(fromWidth, fromHeight float64, capWidth, capHeight uint32) (uint32, uint32) {
	if fromWidth <= 0 || fromHeight <= 0 {
		return capWidth, capHeight
	}
	heightToWidth := fromHeight / fromWidth
	width := capWidth
	height := uint32(float64(width) * heightToWidth)
	if height > capHeight {
		widthHeight := float64(width) / float64(height)
		height = capHeight
		width = uint32(float64(height) * widthHeight)
	}
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	return width, height
}

// unsupportedCaptureSpace is a placeholder for a target telemetry cannot map,
// used so a failed start still writes a well-formed `start` line.
func UnsupportedCaptureSpace(kind, target, monitor string) CaptureSpace {
	return CaptureSpace{
		kind:    kind,
		target:  target,
		monitor: monitor,
		scale:   1,
	}
}

// toCapture maps logical compositor coordinates to capture-local pixels. It is
// not clamped: consumers test the frame bounds themselves.
func (s *CaptureSpace) toCapture(logicalX, logicalY float64) (float64, float64) {
	s.refreshSource()
	if s.sourceWidth <= 0 || s.sourceHeight <= 0 {
		return 0, 0
	}
	// gpu-screen-recorder fits the current source into the fixed video frame
	// and centres it, so a resized portal window is letterboxed rather than
	// stretched across the full frame.
	localX := (logicalX - s.x) * s.scale
	localY := (logicalY - s.y) * s.scale
	outputWidth, outputHeight := fitCaptureResolution(s.sourceWidth, s.sourceHeight, s.width, s.height)
	targetX, targetY := captureTargetPosition(s.width, s.height, outputWidth, outputHeight)
	x := targetX + localX*float64(outputWidth)/s.sourceWidth
	y := targetY + localY*float64(outputHeight)/s.sourceHeight
	// Keep a pointer outside the source outside the frame in the direction it
	// left. A centred source otherwise maps the letterbox bars into the
	// frame, and a constant sentinel makes the editor interpolate toward the
	// top-left instead of following the exit edge.
	if localX < 0 {
		x = math.Min(x, -1)
	} else if localX > s.sourceWidth {
		x = math.Max(x, float64(s.width)+1)
	}
	if localY < 0 {
		y = math.Min(y, -1)
	} else if localY > s.sourceHeight {
		y = math.Max(y, float64(s.height)+1)
	}
	return roundPx(x), roundPx(y)
}

func captureTargetPosition(frameWidth, frameHeight, outputWidth, outputHeight uint32) (float64, float64) {
	return float64(int(frameWidth)/2 - int(outputWidth)/2),
		float64(int(frameHeight)/2 - int(outputHeight)/2)
}

// bounds is the visible source inside the encoded frame, in capture-local
// pixels. Monitor and region captures fill the frame; a resized portal window
// is centred inside it.
func (s *CaptureSpace) bounds() capture.CaptureBounds {
	s.refreshSource()
	return s.capturedBounds()
}

func (s *CaptureSpace) capturedBounds() capture.CaptureBounds {
	if s.sourceWidth <= 0 || s.sourceHeight <= 0 {
		return capture.FrameBounds(float64(s.width), float64(s.height))
	}
	outputWidth, outputHeight := fitCaptureResolution(s.sourceWidth, s.sourceHeight, s.width, s.height)
	targetX, targetY := captureTargetPosition(s.width, s.height, outputWidth, outputHeight)
	return capture.NewCaptureBounds(targetX, targetY, float64(outputWidth), float64(outputHeight))
}

func (s *CaptureSpace) containsCaptured(x, y float64) bool {
	return s.capturedBounds().Contains(x, y)
}

// centreLogical is a sane starting point when the compositor cannot report the
// pointer.
func (s *CaptureSpace) centreLogical() (float64, float64) {
	s.refreshSource()
	scale := s.scale
	if scale <= 0 {
		scale = 1
	}
	return s.x + s.sourceWidth/scale/2, s.y + s.sourceHeight/scale/2
}

func positiveScale(scale float64) float64 {
	if scale > 0 {
		return scale
	}
	return 1
}

func monitorPixelsF(monitor capture.Monitor) (float64, float64) {
	width, height := capture.MonitorPixels(monitor)
	return float64(width), float64(height)
}

func monitorForRegion(monitors []capture.Monitor, x, y, width, height int64) (capture.Monitor, bool) {
	cx := x + width/2
	cy := y + height/2
	for _, monitor := range monitors {
		pixelWidth, pixelHeight := monitorPixelsF(monitor)
		// monitor.x/y and the picker rectangle are logical; the monitor's
		// pixel size is physical, so divide by its fractional scale.
		scale := positiveScale(monitor.Scale)
		logicalWidth := pixelWidth / scale
		logicalHeight := pixelHeight / scale
		if cx >= monitor.X && float64(cx) < float64(monitor.X)+logicalWidth &&
			cy >= monitor.Y && float64(cy) < float64(monitor.Y)+logicalHeight {
			return monitor, true
		}
	}
	return capture.Monitor{}, false
}

// regionPixels matches the compositor's boundary rounding so the region size
// agrees with the pixels gpu-screen-recorder crops.
func regionPixels(x, y, width, height int64, scale float64) (float64, float64) {
	left := math.Round(float64(x) * scale)
	right := math.Round(float64(x+width) * scale)
	top := math.Round(float64(y) * scale)
	bottom := math.Round(float64(y+height) * scale)
	return math.Max(right-left, 0), math.Max(bottom-top, 0)
}

func parseCaptureResolution(raw string) (uint32, uint32, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0x0" {
		return 0, 0, false
	}
	widthText, heightText, found := strings.Cut(raw, "x")
	if !found {
		return 0, 0, false
	}
	width, err := strconv.ParseUint(strings.TrimSpace(widthText), 10, 32)
	if err != nil {
		return 0, 0, false
	}
	height, err := strconv.ParseUint(strings.TrimSpace(heightText), 10, 32)
	if err != nil || width == 0 || height == 0 {
		return 0, 0, false
	}
	return uint32(width), uint32(height), true
}

// telemetryWriter appends one JSON line at a time.
type telemetryWriter struct {
	file *os.File
	t0   time.Time
	t0ns uint64
	mu   sync.Mutex
}

func (w *telemetryWriter) t() float64 {
	return seconds(time.Since(w.t0).Seconds())
}

func (w *telemetryWriter) write(value map[string]any) {
	body, err := json.Marshal(value)
	if err != nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return
	}
	_, _ = w.file.WriteString(string(body) + "\n")
}

// PreparedTelemetry holds everything needed to start the listener, resolved
// before the encoder launches.
type PreparedTelemetry struct {
	file               *os.File
	devices            []*inputDevice
	err                SourceError
	zoomFile           string
	cursorHiddenMarker string
}

// NewPreparedTelemetry opens the runtime file and the pointer devices. It
// never fails the take.
func NewPreparedTelemetry(paths platform.Paths, space *CaptureSpace) *PreparedTelemetry {
	// Every take starts at 1x. A crashed take can leave its last mirror
	// behind, and the listener's first sync must not inherit it.
	writeTelemetryZoom(paths.ZoomFactor, 1)
	file, err := os.OpenFile(paths.SessionTelemetry, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		file = nil
	}
	devices, deviceErr := discoverInputDevices("/dev/input/by-id", "/dev/input")
	if file == nil && deviceErr == "" {
		return &PreparedTelemetry{
			err:                SourceErrorOpenFailed,
			zoomFile:           paths.ZoomFactor,
			cursorHiddenMarker: process.CursorInvisibleMarker(paths),
		}
	}
	if len(devices) == 0 {
		if deviceErr == "" {
			deviceErr = SourceErrorNoDevice
		}
		platform.Log(paths, fmt.Sprintf(
			"telemetry: pointer source unavailable (%s), capture space %s",
			deviceErr.Code(), space.target,
		))
	} else {
		deviceErr = ""
		names := make([]string, 0, len(devices))
		for _, device := range devices {
			names = append(names, device.name)
		}
		platform.Log(paths, "telemetry: watching "+strings.Join(names, ", "))
	}
	return &PreparedTelemetry{
		file:               file,
		devices:            devices,
		err:                deviceErr,
		zoomFile:           paths.ZoomFactor,
		cursorHiddenMarker: process.CursorInvisibleMarker(paths),
	}
}

func (p *PreparedTelemetry) Available() bool {
	return p != nil && p.err == "" && len(p.devices) > 0
}

func (p *PreparedTelemetry) ErrorCode() (SourceError, bool) {
	if p == nil || p.err == "" {
		return "", false
	}
	return p.err, true
}

// recordFailure writes `start` with source:none and a `stop` line, then leaves
// the file for debugging.
func (p *PreparedTelemetry) RecordFailure(space CaptureSpace, fps int64, code SourceError) {
	if p == nil || p.file == nil {
		return
	}
	file := p.file
	p.file = nil
	writer := &telemetryWriter{file: file, t0: time.Now(), t0ns: monotonicNS()}
	writer.write(startValue(&space, fps, "none", code, writer.t0ns))
	t := writer.t()
	writer.write(stopValue(t, "error", code))
	_ = file.Close()
}

// start begins the listener. t0 is the moment the encoder was launched.
func (p *PreparedTelemetry) Start(space CaptureSpace, fps int64, t0 time.Time, t0ns uint64) *Listener {
	if p == nil || p.file == nil {
		return nil
	}
	file := p.file
	p.file = nil
	if p.err != "" || len(p.devices) == 0 {
		_ = file.Close()
		return nil
	}
	writer := &telemetryWriter{file: file, t0: t0, t0ns: t0ns}
	space.refreshSource()
	writer.write(startValue(&space, fps, "evdev", "", t0ns))

	devices := p.devices
	p.devices = nil
	zoomFile := p.zoomFile
	cursorHiddenMarker := p.cursorHiddenMarker
	listener := &Listener{
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
		writer: writer,
	}
	go func() {
		defer close(listener.doneCh)
		runListener(devices, space, zoomFile, cursorHiddenMarker, writer, listener.stopCh)
	}()
	return listener
}

// Listener is the live listener.
type Listener struct {
	stopCh chan struct{}
	doneCh chan struct{}
	once   sync.Once
	writer *telemetryWriter
}

// noteVideoStart records when the encoder's first frame actually landed.
func (l *Listener) NoteVideoStart(offset float64) {
	if l == nil || l.writer == nil {
		return
	}
	l.writer.write(videoStartValue(offset))
}

// stop closes the listener and writes the terminal line exactly once.
func (l *Listener) Stop(reason string, err *string) {
	if l == nil {
		return
	}
	l.once.Do(func() {
		close(l.stopCh)
		<-l.doneCh
		code := SourceError("")
		if err != nil {
			code = SourceError(*err)
		}
		t := l.writer.t()
		l.writer.write(stopValue(t, reason, code))
		l.writer.mu.Lock()
		if l.writer.file != nil {
			_ = l.writer.file.Close()
			l.writer.file = nil
		}
		l.writer.mu.Unlock()
	})
}

// clockStart returns T0 and its nanosecond value on the same monotonic clock.
func ClockStart() (time.Time, uint64) {
	return time.Now(), monotonicNS()
}

func monotonicNS() uint64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0
	}
	return uint64(ts.Sec)*1_000_000_000 + uint64(ts.Nsec)
}

func seconds(raw float64) float64 {
	if !platform.Finite(raw) || raw < 0 {
		return 0
	}
	return math.Round(raw*1_000_000) / 1_000_000
}

func roundPx(raw float64) float64 {
	if !platform.Finite(raw) {
		return 0
	}
	return math.Round(raw*100) / 100
}

func startValue(space *CaptureSpace, fps int64, source string, code SourceError, t0ns uint64) map[string]any {
	var errValue any
	if code != "" {
		errValue = code.Code()
	}
	width, height := uint32(0), uint32(0)
	kind, target, monitor := "", "", ""
	x, y, sourceWidth, sourceHeight, scale, transform := 0.0, 0.0, 0.0, 0.0, 1.0, int64(0)
	if space != nil {
		kind, target, monitor = space.kind, space.target, space.monitor
		x, y = space.x, space.y
		sourceWidth, sourceHeight = space.sourceWidth, space.sourceHeight
		width, height = space.width, space.height
		scale, transform = space.scale, space.transform
	}
	return map[string]any{
		"v":      telemetryVersion,
		"type":   "start",
		"t":      0.0,
		"t0_ns":  t0ns,
		"clock":  telemetryClock,
		"fps":    fps,
		"source": source,
		"error":  errValue,
		"capture": map[string]any{
			"kind":          kind,
			"target":        target,
			"monitor":       monitor,
			"x":             x,
			"y":             y,
			"source_width":  sourceWidth,
			"source_height": sourceHeight,
			"width":         width,
			"height":        height,
			"scale":         scale,
			"transform":     transform,
		},
	}
}

func moveValue(t, x, y float64) map[string]any {
	return map[string]any{
		"v": telemetryVersion, "type": "move", "t": seconds(t), "x": x, "y": y,
	}
}

func buttonValue(t float64, button, state string, x, y float64, zoom *float64) map[string]any {
	value := map[string]any{
		"v": telemetryVersion, "type": "button", "t": seconds(t),
		"button": button, "state": state, "x": x, "y": y,
	}
	// The save pass maps a click through the compositor zoom that was live at
	// the press. Old logs have no field and read as 1x.
	if zoom != nil && platform.Finite(*zoom) && *zoom >= 1 {
		value["zoom"] = *zoom
	}
	return value
}

func scrollValue(t, x, y, delta float64) map[string]any {
	return map[string]any{
		"v": telemetryVersion, "type": "scroll", "t": seconds(t),
		"x": x, "y": y, "delta": roundPx(delta),
	}
}

func syncValue(t, x, y float64, source string, zoom float64) map[string]any {
	return map[string]any{
		"v": telemetryVersion, "type": "sync", "t": seconds(t),
		"x": x, "y": y, "source": source, "zoom": math.Max(zoom, 1),
	}
}

func cursorValue(t float64, visible bool) map[string]any {
	return map[string]any{
		"v": telemetryVersion, "type": "cursor", "t": seconds(t), "visible": visible,
		// Version 2 follows the client pointer surface rather than Hyprland's
		// own hide conditions (hide_on_key_press, inactive_timeout, ...).
		"version": 2,
	}
}

func stopValue(t float64, reason string, code SourceError) map[string]any {
	var errValue any
	if code != "" {
		errValue = code.Code()
	}
	return map[string]any{
		"v": telemetryVersion, "type": "stop", "t": seconds(t),
		"reason": reason, "error": errValue,
	}
}

// videoStartValue is the gap between encoder launch and the first frame.
func videoStartValue(offset float64) map[string]any {
	return map[string]any{
		"v": telemetryVersion, "type": "video", "offset": seconds(math.Max(offset, 0)),
	}
}
