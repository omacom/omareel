package zoom

import (
	"bufio"
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// TraceRegion is the compositor rectangle a portal source covered at one
// sample, in global logical coordinates.
type TraceRegion struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	Scale  float64 `json:"scale,omitempty"`
}

// TraceRegionFunc reports the source rectangle when it can move during a take.
type TraceRegionFunc func() (TraceRegion, bool)

// TraceSample is one live zoom position on the monotonic clock. X and Y are
// compositor coordinates, the same space Hyprland reports the pointer in.
// Source records the rectangle when the source can move, such as a portal
// window, so save time maps each sample against where it actually was.
type TraceSample struct {
	TUS    int64        `json:"t_us"`
	Zoom   float64      `json:"zoom"`
	X      float64      `json:"x"`
	Y      float64      `json:"y"`
	Source *TraceRegion `json:"source,omitempty"`
}

// Trace records the live manual zoom while a take runs, independently of the
// pointer telemetry device. The recorder copies it into the bundle so the
// editor can see the manual zoom intervals even when evdev was unavailable.
type Trace struct {
	paths  platform.Paths
	region TraceRegionFunc
	stop   chan struct{}
	done   chan struct{}
	once   sync.Once
}

// StartTrace begins sampling the compositor zoom at 30 Hz. It is best-effort:
// a failed trace never fails a take.
func StartTrace(paths platform.Paths) *Trace {
	return startTrace(paths, nil)
}

// StartTraceWithRegion records the moving source rectangle beside each sample.
func StartTraceWithRegion(paths platform.Paths, region TraceRegionFunc) *Trace {
	return startTrace(paths, region)
}

func startTrace(paths platform.Paths, region TraceRegionFunc) *Trace {
	trace := &Trace{
		paths:  paths,
		region: region,
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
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

	sample := func(needCursor bool) TraceSample {
		zoom := zoomReadMirror(t.paths.ZoomFactor)
		x, y := writer.last.X, writer.last.Y
		if needCursor {
			if cx, cy, ok := zoomCursorPosition(); ok {
				x, y = cx, cy
			}
		}
		var source *TraceRegion
		if t.region != nil {
			if region, ok := t.region(); ok && platform.Finite(region.X) && platform.Finite(region.Y) &&
				platform.Finite(region.Width) && platform.Finite(region.Height) &&
				region.Width > 0 && region.Height > 0 {
				copy := region
				source = &copy
			} else if writer.last.Source != nil {
				copy := *writer.last.Source
				source = &copy
			}
		}
		return TraceSample{TUS: platform.MonotonicUS(), Zoom: zoom, X: x, Y: y, Source: source}
	}

	initial := sample(true)
	writer.write(initial)

	ticker := time.NewTicker(33 * time.Millisecond)
	defer ticker.Stop()
	lastWrite := time.Now()
	seenZoom := initial.Zoom > 1.01
	for {
		select {
		case <-t.stop:
			writer.write(sample(seenZoom))
			return
		case <-ticker.C:
			// Once the take has been magnified, keep sampling the pointer to
			// the end: the scrub must follow movement after zoom-out too.
			next := sample(seenZoom)
			if next.Zoom > 1.01 {
				seenZoom = true
			}
			changed := next.Zoom != writer.last.Zoom
			due := time.Since(lastWrite) >= 33*time.Millisecond
			if changed || (seenZoom && due) {
				writer.write(next)
				lastWrite = time.Now()
			}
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
