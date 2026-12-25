package process

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// Waiter reaps one child exactly once and lets callers poll it.
type Waiter struct {
	cmd      *exec.Cmd
	finished chan struct{}
	mu       sync.Mutex
	err      error
}

func Start(cmd *exec.Cmd) (*Waiter, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	waiter := &Waiter{cmd: cmd, finished: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		waiter.mu.Lock()
		waiter.err = err
		waiter.mu.Unlock()
		close(waiter.finished)
	}()
	return waiter, nil
}

func (w *Waiter) PID() int {
	return w.cmd.Process.Pid
}

func (w *Waiter) Exited() bool {
	select {
	case <-w.finished:
		return true
	default:
		return false
	}
}

func (w *Waiter) Wait() error {
	<-w.finished
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// Done closes when the child exits.
func (w *Waiter) Done() <-chan struct{} {
	return w.finished
}

// WaitUntil polls with a short, backing-off delay until ready or the deadline.
func WaitUntil(timeout time.Duration, ready func() bool) bool {
	return waitUntilContext(context.Background(), timeout, ready)
}

// waitUntilContext is WaitUntil with cancellation.
func waitUntilContext(ctx context.Context, timeout time.Duration, ready func() bool) bool {
	deadline := time.Now().Add(timeout)
	delay := 5 * time.Millisecond
	for {
		if ready() {
			return true
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
		}
		delay *= 2
		if delay > 50*time.Millisecond {
			delay = 50 * time.Millisecond
		}
	}
}

// WaitForExit waits for a recorder this process did not spawn.
func WaitForExit(pid int, timeout time.Duration) bool {
	return WaitUntil(timeout, func() bool { return !platform.Alive(pid) })
}

func WaitForChild(waiter *Waiter, timeout time.Duration) bool {
	return WaitUntil(timeout, waiter.Exited)
}

// StopChild asks a recorder to stop, then insists, and reaps it.
func StopChild(waiter *Waiter, grace time.Duration) {
	pid := waiter.PID()
	platform.Kill(pid, platform.SIGINT)
	if WaitForChild(waiter, grace) {
		return
	}
	platform.Kill(pid, platform.SIGKILL)
	WaitForChild(waiter, time.Second)
}

// KillChild kills a recorder that never produced a frame.
func KillChild(waiter *Waiter) {
	platform.Kill(waiter.PID(), platform.SIGKILL)
	WaitForChild(waiter, time.Second)
}

func Cancelled(paths platform.Paths) bool {
	_, err := os.Stat(paths.Cancel)
	return err == nil
}

func CaptureReady(file, firstFrame string) bool {
	if firstFrame != "" {
		_, err := os.Stat(firstFrame)
		return err == nil
	}
	_, err := os.Stat(file)
	return err == nil
}

// ReadFirstFrameUS reads the monotonic microseconds of the first captured
// frame from the recorder's marker.
func ReadFirstFrameUS(marker string) (uint64, bool) {
	for attempt := 0; attempt < 20; attempt++ {
		if text, err := os.ReadFile(marker); err == nil {
			for _, line := range strings.Split(string(text), "\n") {
				fields := strings.Fields(line)
				if len(fields) == 0 {
					continue
				}
				value, err := strconv.ParseUint(fields[0], 10, 64)
				if err == nil {
					return value, true
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	return 0, false
}

// WaitForCaptureFile waits until the recorder captured its first frame,
// exited, or the take was Cancelled.
func WaitForCaptureFile(ctx context.Context, paths platform.Paths, file, firstFrame string, pid int, timeout time.Duration) (bool, uint64, bool) {
	waitUntilContext(ctx, timeout, func() bool {
		return CaptureReady(file, firstFrame) ||
			Cancelled(paths) ||
			!platform.Alive(pid)
	})
	ready := CaptureReady(file, firstFrame)
	var firstFrameUS uint64
	hasFirstFrame := false
	if ready && firstFrame != "" {
		firstFrameUS, hasFirstFrame = ReadFirstFrameUS(firstFrame)
	}
	if firstFrame != "" {
		platform.RemoveQuiet(firstFrame)
	}
	return ready, firstFrameUS, hasFirstFrame
}

// HardwareCursorState remembers the compositor cursor mode a take forced.
type HardwareCursorState struct {
	original int64
}

func HardwareCursorMarker(paths platform.Paths) string {
	return filepath.Join(paths.Runtime, "cursor-mode")
}

func HyprlandCursorMode() (int64, bool) {
	text, err := platform.RunStdout("hyprctl", "getoption", "cursor:no_hardware_cursors", "-j")
	if err != nil {
		return 0, false
	}
	var reply struct {
		Int *int64 `json:"int"`
	}
	if err := json.Unmarshal([]byte(text), &reply); err != nil || reply.Int == nil {
		return 0, false
	}
	return *reply.Int, true
}

func SetHyprlandCursorMode(mode int64) bool {
	lua := fmt.Sprintf("hl.config({ cursor = { no_hardware_cursors = %d } })", mode)
	if platform.HyprctlAccepted("eval", lua) {
		return true
	}
	return platform.HyprctlAccepted("keyword", "cursor:no_hardware_cursors", strconv.FormatInt(mode, 10))
}

func ForceHardwareCursor(paths platform.Paths) *HardwareCursorState {
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return nil
	}
	original, ok := HyprlandCursorMode()
	if !ok {
		return nil
	}
	var state *HardwareCursorState
	if original != 0 {
		marker := HardwareCursorMarker(paths)
		if err := platform.WriteAtomic(marker, strconv.FormatInt(original, 10)); err != nil {
			return nil
		}
		if !SetHyprlandCursorMode(0) {
			platform.RemoveQuiet(marker)
			platform.Log(paths, "cursor: could not switch Hyprland to a hardware cursor; the pointer may appear in this take")
			return nil
		}
		state = &HardwareCursorState{original: original}
	}
	if waitForHardwareCursor(500 * time.Millisecond) {
		// A live zoom can leave its last software cursor painted in the
		// framebuffer even after the switch succeeds. Force a full repaint
		// before the encoder starts.
		if flushCursor(paths) {
			platform.Log(paths, "capture: using a hardware cursor so the pointer is not baked into the frame")
		} else {
			platform.Log(paths, "cursor: the pointer may appear in this take")
		}
	} else {
		platform.Log(paths, "cursor: the compositor is still drawing a software cursor; the pointer may appear in this take")
	}
	return state
}

// HardwareCursorsInUse reports whether Hyprland scans out the cursor on every
// monitor. The second result is false when the compositor does not expose the
// state (older Hyprland builds).
func HardwareCursorsInUse() (bool, bool) {
	text, err := platform.RunStdout("hyprctl", "monitors", "-j")
	if err != nil {
		return false, false
	}
	var monitors []struct {
		HardwareCursorsInUse *bool `json:"hardwareCursorsInUse"`
	}
	if err := json.Unmarshal([]byte(text), &monitors); err != nil || len(monitors) == 0 {
		return false, false
	}
	known := false
	for _, monitor := range monitors {
		if monitor.HardwareCursorsInUse == nil {
			continue
		}
		known = true
		if !*monitor.HardwareCursorsInUse {
			return false, true
		}
	}
	return known, known
}

// waitForHardwareCursor waits for the compositor to move the cursor off the
// framebuffer. Switching modes is asynchronous; painting before it lands would
// simply draw the software cursor again.
func waitForHardwareCursor(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if inUse, known := HardwareCursorsInUse(); !known || inUse {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(16 * time.Millisecond)
	}
}

// cursorTheme is the active cursor theme and size. Hyprland syncs these from
// gsettings on Omarchy; the session environment wins when it is set.
func cursorTheme() (string, int, bool) {
	theme := strings.TrimSpace(os.Getenv("HYPRCURSOR_THEME"))
	if theme == "" {
		theme = strings.TrimSpace(os.Getenv("XCURSOR_THEME"))
	}
	if theme == "" {
		// Hyprland syncs the cursor theme from gsettings by default, but the
		// sync option is not a reliable signal: it is false on some Omarchy
		// sessions even when gsettings is the source. Ask gsettings anyway,
		// because without a theme the repaint below is skipped and the last
		// software cursor stays baked into the take.
		if out, err := platform.RunStdoutWithin(time.Second, "gsettings", "get", "org.gnome.desktop.interface", "cursor-theme"); err == nil {
			theme = strings.Trim(strings.TrimSpace(out), "'\"")
		}
	}
	if theme == "" {
		return "", 0, false
	}

	size := 0
	for _, key := range []string{"HYPRCURSOR_SIZE", "XCURSOR_SIZE"} {
		if value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil && value > 0 {
			size = value
			break
		}
	}
	if size == 0 {
		if out, err := platform.RunStdoutWithin(time.Second, "gsettings", "get", "org.gnome.desktop.interface", "cursor-size"); err == nil {
			if value, err := strconv.Atoi(strings.TrimSpace(out)); err == nil && value > 0 {
				size = value
			}
		}
	}
	if size == 0 {
		size = 24
	}
	return theme, size, true
}

// flushCursor forces a full repaint after switching from a software cursor to
// a hardware one. Hyprland does not damage the last software cursor box when
// the switch succeeds, so those pixels can stay in the framebuffer and be
// captured. Reloading the active theme makes Hyprland force five full frames.
func flushCursor(paths platform.Paths) bool {
	theme, size, ok := cursorTheme()
	if !ok {
		platform.Log(paths, "cursor: cannot determine the active theme; the pointer may remain in this take")
		return false
	}
	if err := platform.RunOK("hyprctl", "setcursor", theme, strconv.Itoa(size)); err != nil {
		platform.Log(paths, "cursor: could not refresh the cursor theme; the pointer may remain in this take")
		return false
	}
	// Five full frames cover a 60 Hz panel in 84 ms; slower panels clear on
	// the first frame, so a short fixed wait is enough.
	time.Sleep(120 * time.Millisecond)
	return true
}

func RestoreHardwareCursor(paths platform.Paths, original int64) {
	if SetHyprlandCursorMode(original) {
		platform.Log(paths, fmt.Sprintf("cursor: restored no_hardware_cursors=%d", original))
	}
	platform.RemoveQuiet(HardwareCursorMarker(paths))
}

func (h *HardwareCursorState) Restore(paths platform.Paths) {
	if h == nil {
		return
	}
	RestoreHardwareCursor(paths, h.original)
}

// CursorInvisibleMarker records that the CPU fallback hid the compositor
// cursor so a fallback take stays cursor-free.
func CursorInvisibleMarker(paths platform.Paths) string {
	return filepath.Join(paths.Runtime, "cursor-invisible")
}

func hyprlandCursorVisible() (bool, bool) {
	text, err := platform.RunStdout("hyprctl", "getoption", "cursor:invisible", "-j")
	if err != nil {
		return false, false
	}
	return cursorVisibleFromHyprOption(text)
}

// cursorVisibleFromHyprOption negates Hyprland's cursor:invisible option:
// the option is true when the pointer is hidden.
func cursorVisibleFromHyprOption(text string) (bool, bool) {
	var reply struct {
		Bool *bool `json:"bool"`
	}
	if err := json.Unmarshal([]byte(text), &reply); err != nil || reply.Bool == nil {
		return false, false
	}
	return !*reply.Bool, true
}

func setHyprlandCursorVisible(visible bool) bool {
	lua := fmt.Sprintf("hl.config({ cursor = { invisible = %t } })", !visible)
	if platform.HyprctlAccepted("eval", lua) {
		return true
	}
	return platform.HyprctlAccepted("keyword", "cursor:invisible", map[bool]string{true: "0", false: "1"}[visible])
}

// HideHyprlandCursor hides the compositor's own pointer for a take that cannot
// exclude it from the capture. The editor draws the synthetic pointer instead.
func HideHyprlandCursor(paths platform.Paths) bool {
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		return false
	}
	if platform.PathExists(CursorInvisibleMarker(paths)) {
		return true
	}
	visible, known := hyprlandCursorVisible()
	if known && !visible {
		return true
	}
	// The marker only needs to exist: the original state was visible.
	if err := platform.WriteAtomic(CursorInvisibleMarker(paths), "0"); err != nil {
		return false
	}
	if setHyprlandCursorVisible(false) {
		platform.Log(paths, "capture: hid the compositor pointer so the take stays cursor-free")
		return true
	}
	platform.RemoveQuiet(CursorInvisibleMarker(paths))
	return false
}

// RestoreCursorMode restores a mode left behind by a take that did not finish.
func RestoreCursorMode(paths platform.Paths) {
	marker := HardwareCursorMarker(paths)
	if text, err := os.ReadFile(marker); err == nil {
		if original, parseErr := strconv.ParseInt(strings.TrimSpace(string(text)), 10, 64); parseErr == nil {
			RestoreHardwareCursor(paths, original)
		} else {
			platform.RemoveQuiet(marker)
		}
	}
	if platform.PathExists(CursorInvisibleMarker(paths)) {
		setHyprlandCursorVisible(true)
		platform.RemoveQuiet(CursorInvisibleMarker(paths))
	}
}

// SyscallSignal turns a Wait error into the signal that ended a child.
func SyscallSignal(err error) (syscall.Signal, bool) {
	exit, ok := err.(*exec.ExitError)
	if !ok {
		return 0, false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		return 0, false
	}
	return status.Signal(), true
}
