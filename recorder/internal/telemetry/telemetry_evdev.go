package telemetry

import (
	"errors"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/process"
	"golang.org/x/sys/unix"
)

// tapState is the in-progress contact on a touch device, used to turn a tap
// into a click. Taps never reach evdev; libinput turns them into a button
// press above the device node.
type tapState struct {
	downAt   time.Time
	hasDown  bool
	xSet     bool
	xMin     float64
	xMax     float64
	ySet     bool
	yMin     float64
	yMax     float64
	multi    bool
	physical bool
}

func (t *tapState) begin() {
	t.downAt = time.Now()
	t.hasDown = true
	t.xSet, t.ySet = false, false
	t.multi, t.physical = false, false
}

func tapTrack(set *bool, low, high *float64, value float64) {
	if !*set {
		*low, *high, *set = value, value, true
		return
	}
	*low = math.Min(*low, value)
	*high = math.Max(*high, value)
}

func (t *tapState) trackX(value float64) { tapTrack(&t.xSet, &t.xMin, &t.xMax, value) }
func (t *tapState) trackY(value float64) { tapTrack(&t.ySet, &t.yMin, &t.yMax, value) }

func (t *tapState) travelled() float64 {
	span := func(set bool, low, high float64) float64 {
		if !set {
			return 0
		}
		return math.Abs(high - low)
	}
	return math.Hypot(span(t.xSet, t.xMin, t.xMax), span(t.ySet, t.yMin, t.yMax))
}

func (t *tapState) isTap() bool {
	return t.hasDown &&
		time.Since(t.downAt).Seconds() <= tapMaxSecs &&
		!t.multi &&
		!t.physical &&
		t.travelled() <= tapSlop
}

// pointerTracker holds the fallback pointer position between compositor
// queries. Raw movement is integrated only when the compositor cannot report
// its own position: Hyprland applies pointer sensitivity and acceleration, so
// raw deltas are not logical movement.
type pointerTracker struct {
	x float64
	y float64
}

func knownTracker(x, y float64) *pointerTracker {
	return &pointerTracker{x: x, y: y}
}

func (p *pointerTracker) apply(dx, dy float64) {
	p.x += dx
	p.y += dy
}

func (p *pointerTracker) resync(x, y float64) {
	p.x, p.y = x, y
}

func (p *pointerTracker) position() (float64, float64) {
	return p.x, p.y
}

// cursorVisibilityTracker records the source pointer's visibility timeline
// (whether a client cursor surface is visible, not Hyprland's own key/idle
// hide conditions). Only changes are written; the first successful poll anchors
// the state, including a hidden pointer such as a fullscreen game's.
type cursorVisibilityTracker struct {
	known         bool
	visible       bool
	clientKnown   bool
	clientVisible bool
	insideKnown   bool
	inside        bool
}

func (v *cursorVisibilityTracker) emit(writer *telemetryWriter) {
	// When the capture plugin cannot report client cursor visibility, assume
	// the pointer is visible inside the capture and still honor leaving it.
	visible := true
	if v.clientKnown {
		visible = v.clientVisible
	}
	if v.insideKnown && !v.inside {
		visible = false
	}
	if v.known && v.visible == visible {
		return
	}
	v.known = true
	v.visible = visible
	writer.write(cursorValue(writer.t(), visible))
}

func (v *cursorVisibilityTracker) poll(writer *telemetryWriter, visible, ok bool) {
	if !ok {
		return
	}
	v.clientKnown = true
	v.clientVisible = visible
	v.emit(writer)
}

// setInside hides the synthetic pointer while it is outside the captured
// source, separate from whether the client itself hides its cursor.
func (v *cursorVisibilityTracker) setInside(writer *telemetryWriter, inside bool) {
	if v == nil || (v.insideKnown && v.inside == inside) {
		return
	}
	v.insideKnown = true
	v.inside = inside
	v.emit(writer)
}

// pollCursorVisibility records the source pointer's visibility. While the
// recorder's CursorInvisibleMarker hides the compositor cursor, the plugin's
// visible flag is false because of that hiding; use the client cursor-surface
// presence instead so a game that hides its pointer stays hidden while a
// normal take keeps its synthetic pointer visible.
func pollCursorVisibility(
	hiddenMarker string,
	visibility *cursorVisibilityTracker,
	writer *telemetryWriter,
) {
	hiddenByRecorder := hiddenMarker != "" && platform.PathExists(hiddenMarker)
	status, ok := process.CapturePluginCursorVisibility()
	if !ok {
		if hiddenByRecorder {
			visibility.poll(writer, true, true)
		}
		return
	}
	visibility.poll(writer, cursorVisibleWithRecorderHide(status, hiddenByRecorder), true)
}

func cursorVisibleWithRecorderHide(status process.CursorVisibility, hiddenByRecorder bool) bool {
	if !hiddenByRecorder {
		return status.Visible
	}
	if status.SurfaceKnown {
		return status.Surface
	}
	// Older plugin builds do not report surface presence; keep the synthetic
	// pointer visible rather than hiding it for the whole take.
	return true
}

// pointerSampler bounds how often pointer movement asks Hyprland for the
// cursor position. High-polling mice can report every millisecond; querying
// the compositor once per report would keep its main thread busy and let the
// input reader fall behind. Clicks force a fresh sample; movement uses at most
// one query per interval and keeps the pending delta until the next allowance.
type pointerSampler struct {
	query    func() (float64, float64, bool)
	interval time.Duration
	clock    func() time.Time
	next     time.Time
	x, y     float64
	valid    bool
}

func newPointerSampler(query func() (float64, float64, bool), interval time.Duration) *pointerSampler {
	return &pointerSampler{query: query, interval: interval, clock: time.Now}
}

func (s *pointerSampler) due() bool {
	return !s.clock().Before(s.next)
}

func (s *pointerSampler) sample(force bool) (float64, float64, bool) {
	now := s.clock()
	if !force && now.Before(s.next) {
		return s.x, s.y, s.valid
	}
	s.next = now.Add(s.interval)
	x, y, ok := s.query()
	if !ok {
		// The old coordinates belong to the previous interval: keeping them
		// valid would let a scroll query reset the tracker back over fallback
		// movement that happened after the failed query.
		s.valid = false
		return 0, 0, false
	}
	s.x, s.y, s.valid = x, y, true
	return x, y, true
}

// pendingInput is the events gathered between two SYN_REPORTs.
type pendingInput struct {
	dx      float64
	dy      float64
	moved   bool
	wheel   float64
	wheelHi float64
	// A press that started inside the capture must still report its release,
	// even when the pointer was dragged out of frame.
	pressed    [3]bool
	visibility *cursorVisibilityTracker
}

func (p *pendingInput) flushMove(
	tracker *pointerTracker,
	space *CaptureSpace,
	sampler *pointerSampler,
	writer *telemetryWriter,
	force bool,
) (float64, float64, bool) {
	// Opposite relative reports can cancel dx/dy (for example at a monitor
	// edge) while the pointer still moved; `moved` keeps that movement pending
	// until the next compositor sample.
	if !p.moved {
		return 0, 0, false
	}
	if !force && !sampler.due() {
		return 0, 0, false
	}
	tracker.apply(p.dx, p.dy)
	p.dx, p.dy, p.moved = 0, 0, false
	var x, y float64
	if logicalX, logicalY, ok := sampler.sample(true); ok {
		tracker.resync(logicalX, logicalY)
		x, y = space.toCapture(logicalX, logicalY)
	} else {
		logicalX, logicalY := tracker.position()
		x, y = space.toCapture(logicalX, logicalY)
	}
	inside := space.containsCaptured(x, y)
	p.visibility.setInside(writer, inside)
	if inside {
		writer.write(moveValue(writer.t(), x, y))
	}
	return x, y, true
}

func (p *pendingInput) flushScroll(
	tracker *pointerTracker,
	space *CaptureSpace,
	sampler *pointerSampler,
	writer *telemetryWriter,
) {
	if p.wheel == 0 && p.wheelHi == 0 {
		return
	}
	delta := p.wheel
	if p.wheelHi != 0 {
		delta = p.wheelHi / 120
	}
	p.wheel, p.wheelHi = 0, 0
	x, y := pointerPosition(tracker, space, sampler, false)
	inside := space.containsCaptured(x, y)
	p.visibility.setInside(writer, inside)
	if !inside {
		// A wheel event on another monitor is not part of this take.
		return
	}
	writer.write(scrollValue(writer.t(), x, y, delta))
}

// runListener reads pointer events until stopped.
func runListener(
	devices []*inputDevice,
	space CaptureSpace,
	zoomFile string,
	cursorHiddenMarker string,
	writer *telemetryWriter,
	stop <-chan struct{},
) {
	defer func() {
		for _, device := range devices {
			_ = device.file.Close()
		}
	}()
	zoomNow := func() float64 { return readTelemetryZoom(zoomFile) }
	sampler := newPointerSampler(cursorPosition, moveSampleInterval)

	var visibility cursorVisibilityTracker
	pollCursorVisibility(cursorHiddenMarker, &visibility, writer)

	// The initial position is not a movement; record one sync so consumers can
	// distinguish a fresh start from a corrected drift.
	var tracker *pointerTracker
	initialSync := false
	if x, y, ok := sampler.sample(true); ok {
		tracker = knownTracker(x, y)
		initialSync = true
	} else {
		x, y := space.centreLogical()
		tracker = knownTracker(x, y)
	}
	if initialSync {
		x, y := tracker.position()
		x, y = space.toCapture(x, y)
		inside := space.containsCaptured(x, y)
		visibility.setInside(writer, inside)
		if inside {
			writer.write(syncValue(writer.t(), x, y, "hyprctl", zoomNow()))
		}
	}

	nextSync := time.Now()
	input := pendingInput{visibility: &visibility}
	// Taps are synthesized above evdev by the compositor, so only look for
	// them when the compositor turns taps into clicks.
	tapsEnabled := tapToClick()

	for len(devices) > 0 {
		select {
		case <-stop:
			return
		default:
		}
		fds := make([]unix.PollFd, len(devices))
		for index, device := range devices {
			fds[index] = unix.PollFd{Fd: int32(device.file.Fd()), Events: unix.POLLIN}
		}
		_, err := unix.Poll(fds, pollTimeoutMS)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return
		}

		var dead []int
		for index, fd := range fds {
			if fd.Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
				dead = append(dead, index)
				continue
			}
			if fd.Revents&unix.POLLIN == 0 {
				continue
			}
			events, count, err := readInputEvents(devices[index])
			if err == nil {
				caps := devices[index].caps
				tap := &devices[index].tap
				for eventIndex := 0; eventIndex < count; eventIndex++ {
					handleInputEvent(
						events[eventIndex], &space, tracker, tap, caps, tapsEnabled,
						writer, sampler, zoomNow, &input,
					)
				}
			} else if !errors.Is(err, syscall.EAGAIN) &&
				!errors.Is(err, syscall.EWOULDBLOCK) &&
				!errors.Is(err, syscall.EINTR) {
				dead = append(dead, index)
			}
		}
		sort.Ints(dead)
		for index := len(dead) - 1; index >= 0; index-- {
			deviceIndex := dead[index]
			_ = devices[deviceIndex].file.Close()
			devices = append(devices[:deviceIndex], devices[deviceIndex+1:]...)
		}

		// A throttled movement report waits for the next sampling allowance;
		// poll's timeout wakes this even when the mouse stopped moving so the
		// final position is still recorded.
		input.flushMove(tracker, &space, sampler, writer, false)

		// Periodic sync anchors the still pointer, the live zoom, and cursor
		// visibility at about 10 Hz. Movement samples already use the
		// compositor-reported position.
		if !time.Now().Before(nextSync) {
			if x, y, ok := sampler.sample(true); ok {
				tracker.resync(x, y)
				x, y = space.toCapture(x, y)
				inside := space.containsCaptured(x, y)
				visibility.setInside(writer, inside)
				if inside {
					writer.write(syncValue(writer.t(), x, y, "hyprctl", zoomNow()))
				}
			}
			pollCursorVisibility(cursorHiddenMarker, &visibility, writer)
			nextSync = time.Now().Add(syncInterval)
		}
	}
}

func readInputEvents(device *inputDevice) ([]inputEvent, int, error) {
	buffer := make([]byte, inputEventSize*inputEventBatch)
	read, err := device.file.Read(buffer)
	if err != nil {
		return nil, 0, err
	}
	count := read / inputEventSize
	if count > inputEventBatch {
		count = inputEventBatch
	}
	events := make([]inputEvent, count)
	for index := 0; index < count; index++ {
		events[index] = decodeInputEvent(buffer[index*inputEventSize:])
	}
	return events, count, nil
}

func handleInputEvent(
	event inputEvent,
	space *CaptureSpace,
	tracker *pointerTracker,
	tap *tapState,
	caps pointerCaps,
	tapsEnabled bool,
	writer *telemetryWriter,
	sampler *pointerSampler,
	zoom func() float64,
	input *pendingInput,
) {
	switch event.Type {
	case evRel:
		switch event.Code {
		case relX:
			input.dx += float64(event.Value)
			if event.Value != 0 {
				input.moved = true
			}
		case relY:
			input.dy += float64(event.Value)
			if event.Value != 0 {
				input.moved = true
			}
		case relWheel:
			input.wheel += float64(event.Value)
		case relWheelHi:
			input.wheelHi += float64(event.Value)
		}
	case evAbs:
		if event.Code == absX || event.Code == absMTPosX {
			tap.trackX(float64(event.Value))
		} else if event.Code == absY || event.Code == absMTPosY {
			tap.trackY(float64(event.Value))
		}
	case evKey:
		// A tap only exists as a contact: libinput turns it into a button
		// press above evdev, so watch BTN_TOUCH and synthesize the click.
		if event.Code == btnTouch {
			if event.Value == 1 {
				tap.begin()
			} else if event.Value == 0 {
				if tap.hasDown {
					click := tapsEnabled && caps.touch && tap.isTap()
					tap.hasDown = false
					if click {
						emitTap(writer, space, tracker, sampler, zoom, input.visibility)
					}
				}
			}
			return
		}
		if event.Code == btnToolTwo || event.Code == btnToolThree ||
			event.Code == btnToolFour || event.Code == btnToolFive {
			if event.Value >= 1 {
				tap.multi = true
			}
			return
		}
		button, ok := buttonName(event.Code)
		if !ok {
			return
		}
		slot := 2
		if button == "left" {
			slot = 0
		} else if button == "right" {
			slot = 1
		}
		var state string
		if event.Value == 0 {
			state = "up"
		} else if event.Value == 1 {
			state = "down"
		} else {
			return
		}
		if state == "down" {
			tap.physical = true
		}
		x, y, sampled := input.flushMove(tracker, space, sampler, writer, true)
		if !sampled {
			x, y = pointerPosition(tracker, space, sampler, true)
		}
		inside := space.containsCaptured(x, y)
		input.visibility.setInside(writer, inside)
		if state == "down" {
			// A press outside a window/area take, or on another monitor, must
			// never become a zoom target inside the recorded frame.
			if !inside {
				return
			}
			input.pressed[slot] = true
		} else if !input.pressed[slot] {
			// An orphan release (the press was outside the capture).
			return
		} else {
			input.pressed[slot] = false
		}
		var factor *float64
		if state == "down" {
			value := zoom()
			factor = &value
		}
		writer.write(buttonValue(writer.t(), button, state, x, y, factor))
	case evSyn:
		if event.Code == synReport {
			input.flushMove(tracker, space, sampler, writer, false)
			input.flushScroll(tracker, space, sampler, writer)
		}
	}
}

// pointerPosition is where the pointer is right now, in capture pixels. The
// compositor-reported position is authoritative; the integrated tracker is
// only a fallback when it cannot be reached.
func pointerPosition(
	tracker *pointerTracker,
	space *CaptureSpace,
	sampler *pointerSampler,
	force bool,
) (float64, float64) {
	if x, y, ok := sampler.sample(force); ok {
		tracker.resync(x, y)
		return space.toCapture(x, y)
	}
	x, y := tracker.position()
	return space.toCapture(x, y)
}

// emitTap emits one left click for a tap. The contact had no evdev button
// event, so the compositor is asked for the cursor position.
func emitTap(
	writer *telemetryWriter,
	space *CaptureSpace,
	tracker *pointerTracker,
	sampler *pointerSampler,
	zoom func() float64,
	visibility *cursorVisibilityTracker,
) {
	clickT := writer.t()
	// The zoom at the contact, before the settle wait can see a later step.
	factor := zoom()
	// The compositor sees the same kernel event after this process; give it a
	// moment to move the cursor onto the tap.
	time.Sleep(tapSettle)
	x, y := pointerPosition(tracker, space, sampler, true)
	inside := space.containsCaptured(x, y)
	visibility.setInside(writer, inside)
	if !inside {
		return
	}
	writer.write(buttonValue(clickT, "left", "down", x, y, &factor))
	writer.write(buttonValue(clickT, "left", "up", x, y, nil))
}

// tapToClick reports whether the compositor turns touchpad taps into clicks.
func tapToClick() bool {
	out, err := platform.RunStdoutWithin(300*time.Millisecond, "hyprctl", "getoption", "input:touchpad:tap-to-click")
	return err == nil && strings.Contains(out, "bool: true")
}

func buttonName(code uint16) (string, bool) {
	switch code {
	case btnLeft:
		return "left", true
	case btnRight:
		return "right", true
	case btnMiddle:
		return "middle", true
	default:
		return "", false
	}
}

// cursorPosition is the pointer position in compositor coordinates. The
// command socket is queried directly so pointer samples can use the
// compositor's own position at event rate without spawning hyprctl for each
// move.
func cursorPosition() (float64, float64, bool) {
	if x, y, ok := socketCursorPosition(); ok {
		return x, y, true
	}
	text, err := platform.RunStdoutWithin(300*time.Millisecond, "hyprctl", "cursorpos")
	if err != nil {
		return 0, 0, false
	}
	return parseCursorPosition(text)
}

// socketCursorPosition asks Hyprland's command socket for the pointer. It
// gives up quickly so an unresponsive compositor cannot stall the listener.
func socketCursorPosition() (float64, float64, bool) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	signature := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if runtimeDir == "" || signature == "" {
		return 0, 0, false
	}
	path := filepath.Join(runtimeDir, "hypr", signature, ".socket.sock")
	conn, err := net.DialTimeout("unix", path, cursorQueryTimeout)
	if err != nil {
		return 0, 0, false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(cursorQueryTimeout))
	if _, err := conn.Write([]byte("cursorpos")); err != nil {
		return 0, 0, false
	}
	reply, err := io.ReadAll(conn)
	if err != nil {
		return 0, 0, false
	}
	return parseCursorPosition(string(reply))
}

func parseCursorPosition(text string) (float64, float64, bool) {
	xText, yText, found := strings.Cut(strings.TrimSpace(text), ",")
	if !found {
		return 0, 0, false
	}
	x, errX := strconv.ParseFloat(strings.TrimSpace(xText), 64)
	y, errY := strconv.ParseFloat(strings.TrimSpace(yText), 64)
	if errX != nil || errY != nil || !platform.Finite(x) || !platform.Finite(y) {
		return 0, 0, false
	}
	return x, y, true
}
