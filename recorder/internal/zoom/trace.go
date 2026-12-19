package zoom

import (
	"bufio"
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// TraceSample is one live zoom position on the monotonic clock. X and Y are
// compositor coordinates, the same space Hyprland reports the pointer in.
type TraceSample struct {
	TUS  int64   `json:"t_us"`
	Zoom float64 `json:"zoom"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

// Trace records the live manual zoom while a take runs, independently of the
// pointer telemetry device. The recorder copies it into the bundle so the
// editor can see the manual zoom intervals even when evdev was unavailable.
type Trace struct {
	paths platform.Paths
	stop  chan struct{}
	done  chan struct{}
	once  sync.Once
}

// StartTrace begins sampling the compositor zoom at 30 Hz. It is best-effort:
// a failed trace never fails a take.
func StartTrace(paths platform.Paths) *Trace {
	trace := &Trace{
		paths: paths,
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	go trace.run()
	return trace
}

type traceWriter struct {
	file   *os.File
	buffer *bufio.Writer
	last   TraceSample
	wrote  bool
}

func (w *traceWriter) write(sample TraceSample) {
	if w.file == nil {
		return
	}
	line, err := json.Marshal(sample)
	if err != nil {
		return
	}
	_, _ = w.buffer.Write(line)
	_ = w.buffer.WriteByte('\n')
	_ = w.buffer.Flush()
	w.last = sample
	w.wrote = true
}

func (w *traceWriter) close() {
	if w.file == nil {
		return
	}
	if !w.wrote {
		w.write(w.last)
	}
	_ = w.buffer.Flush()
	_ = w.file.Close()
	w.file = nil
}

func (t *Trace) run() {
	defer close(t.done)
	platform.RemoveQuiet(t.paths.SessionZoom)
	file, err := os.OpenFile(t.paths.SessionZoom, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	writer := &traceWriter{file: file, buffer: bufio.NewWriter(file)}
	defer writer.close()

	sample := func(needCursor bool) (TraceSample, bool) {
		zoom := zoomReadMirror(t.paths.ZoomFactor)
		x, y, ok := writer.last.X, writer.last.Y, writer.wrote
		if needCursor {
			x, y, ok = zoomCursorPosition()
			if !ok {
				x, y = writer.last.X, writer.last.Y
			}
		}
		return TraceSample{TUS: platform.MonotonicUS(), Zoom: zoom, X: x, Y: y}, ok || writer.wrote
	}

	initial, ok := sample(true)
	if ok {
		writer.write(initial)
	}

	ticker := time.NewTicker(33 * time.Millisecond)
	defer ticker.Stop()
	lastWrite := time.Now()
	active := initial.Zoom > 1.01
	seenZoom := active
	for {
		select {
		case <-t.stop:
			final, ok := sample(seenZoom)
			if ok {
				writer.write(final)
			}
			return
		case <-ticker.C:
			zoom := zoomReadMirror(t.paths.ZoomFactor)
			if zoom > 1.01 {
				seenZoom = true
			}
			// Once the take has been magnified, keep sampling the pointer to
			// the end: the scrub must follow movement after zoom-out too.
			next, gotCursor := sample(seenZoom)
			changed := next.Zoom != writer.last.Zoom
			due := time.Since(lastWrite) >= 33*time.Millisecond
			if gotCursor && (changed || (seenZoom && due)) {
				writer.write(next)
				lastWrite = time.Now()
			}
			active = next.Zoom > 1.01
		}
	}
}

// Stop ends the trace and waits for the last sample to be written.
func (t *Trace) Stop() {
	if t == nil {
		return
	}
	t.once.Do(func() {
		close(t.stop)
		<-t.done
	})
}
