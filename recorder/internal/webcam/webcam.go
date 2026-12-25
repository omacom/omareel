package webcam

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omacom/reel/internal/capture"
	"github.com/omacom/reel/internal/platform"
)

// Service owns the live webcam preview and the camera device list for one
// runtime layout.
type Service struct {
	paths   platform.Paths
	mu      sync.Mutex
	preview *livePreview
}

// FrameSource is the camera's live MJPEG frame stream. The bundle's camera
// recorder parses FFmpeg's stdout and implements this without a package cycle.
type FrameSource interface {
	Subscribe() (<-chan []byte, func())
	Done() <-chan struct{}
}

func New(paths platform.Paths) *Service {
	return &Service{paths: paths}
}

func (s *Service) logf(format string, args ...any) {
	platform.Log(s.paths, fmt.Sprintf(format, args...))
}

// PreviewStyle is the bubble style the editor starts a new project with.
type PreviewStyle struct {
	Size           float64
	Shape          string
	Radius         float64
	Rotation       int
	FlipHorizontal bool
	Width          int
	Height         int
	Position       string
}

type previewTarget struct {
	X      int64 `json:"x"`
	Y      int64 `json:"y"`
	Width  int64 `json:"width"`
	Height int64 `json:"height"`
}

// previewMeta is the runtime document the shell's layer overlay reads.
type previewMeta struct {
	ID             string        `json:"id"`
	PID            int           `json:"pid"`
	URL            string        `json:"url"`
	Token          string        `json:"token"`
	Monitor        string        `json:"monitor"`
	Target         previewTarget `json:"target"`
	Size           float64       `json:"size"`
	Shape          string        `json:"shape"`
	Radius         float64       `json:"radius"`
	Rotation       int           `json:"rotation"`
	FlipHorizontal bool          `json:"flipHorizontal"`
	Width          int           `json:"width"`
	Height         int           `json:"height"`
	Position       string        `json:"position"`
}

type livePreview struct {
	id     string
	token  string
	paths  platform.Paths
	server *http.Server
	stream FrameSource
	once   sync.Once
}

func newPreviewToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func previewTokenMatches(expected, supplied string) bool {
	if expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(supplied)) == 1
}

var previewSequence atomic.Uint64

// previewPlacement resolves a capture target to the monitor that shows the
// overlay and the recorded rectangle in that monitor's logical coordinates.
func previewPlacement(target, monitorName string, monitors []capture.Monitor) (string, previewTarget, bool) {
	find := func(name string) (capture.Monitor, bool) {
		if name == "" {
			return capture.Monitor{}, false
		}
		for _, monitor := range monitors {
			if monitor.Name == name {
				return monitor, true
			}
		}
		return capture.Monitor{}, false
	}
	fallback := func() (capture.Monitor, bool) {
		if monitor, ok := find(monitorName); ok {
			return monitor, true
		}
		for _, monitor := range monitors {
			if monitor.Focused && monitor.Name != "" {
				return monitor, true
			}
		}
		if len(monitors) > 0 && monitors[0].Name != "" {
			return monitors[0], true
		}
		return capture.Monitor{}, false
	}
	monitorRect := func(monitor capture.Monitor) (previewTarget, bool) {
		width, height := capture.MonitorSize(monitor)
		if width <= 0 || height <= 0 {
			return previewTarget{}, false
		}
		return previewTarget{Width: width, Height: height}, true
	}
	if name, ok := strings.CutPrefix(target, "monitor:"); ok {
		monitor, found := find(name)
		if !found || monitor.Name == "" {
			return "", previewTarget{}, false
		}
		rect, valid := monitorRect(monitor)
		if !valid {
			return "", previewTarget{}, false
		}
		return monitor.Name, rect, true
	}
	if body, ok := strings.CutPrefix(target, "region:"); ok {
		width, height, x, y, valid := capture.ParseGeometry(body)
		if !valid || width == 0 || height == 0 {
			return "", previewTarget{}, false
		}
		centreX, centreY := x+int64(width)/2, y+int64(height)/2
		var chosen capture.Monitor
		found := false
		for _, monitor := range monitors {
			monitorWidth, monitorHeight := capture.MonitorSize(monitor)
			if centreX >= monitor.X && centreX < monitor.X+monitorWidth &&
				centreY >= monitor.Y && centreY < monitor.Y+monitorHeight {
				chosen, found = monitor, true
				break
			}
		}
		if !found {
			chosen, found = fallback()
		}
		if !found || chosen.Name == "" {
			return "", previewTarget{}, false
		}
		return chosen.Name, previewTarget{
			X:      x - chosen.X,
			Y:      y - chosen.Y,
			Width:  int64(width),
			Height: int64(height),
		}, true
	}
	// A portal capture has no recorded rectangle until the system picker
	// answers; the live preview stays on its known or focused monitor.
	chosen, found := fallback()
	if !found {
		return "", previewTarget{}, false
	}
	rect, valid := monitorRect(chosen)
	if !valid {
		return "", previewTarget{}, false
	}
	return chosen.Name, rect, true
}

func normalizePreviewStyle(style PreviewStyle) PreviewStyle {
	if style.Size <= 0 {
		style.Size = 0.25
	}
	switch style.Shape {
	case "round", "square", "rectangle":
	default:
		style.Shape = "round"
	}
	if style.Radius <= 0 {
		style.Radius = 16
	}
	if style.Rotation != 90 && style.Rotation != 180 && style.Rotation != 270 {
		style.Rotation = 0
	}
	if style.Width <= 0 {
		style.Width = 1920
	}
	if style.Height <= 0 {
		style.Height = 1080
	}
	switch style.Position {
	case "top-left", "top-right", "bottom-left", "bottom-right":
	default:
		style.Position = "bottom-right"
	}
	return style
}

// StartPreview serves the live camera stream on localhost and publishes the
// runtime metadata that places the shell's displayed-only bubble. The camera
// preview is a `reel-` layer surface, so the capture plugin keeps it out of
// screen.mp4 while the display still shows it.
func (s *Service) StartPreview(target, monitorName string, style PreviewStyle, frames FrameSource) bool {
	if frames == nil {
		return false
	}
	monitor, rect, ok := previewPlacement(target, monitorName, capture.Monitors())
	if !ok {
		s.logf("webcam: cannot place the live preview for %s", target)
		return false
	}
	style = normalizePreviewStyle(style)
	s.stopLocalPreview()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.logf("webcam: live preview listener failed: %v", err)
		return false
	}
	id := fmt.Sprintf("%d-%d", os.Getpid(), previewSequence.Add(1))
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		s.logf("webcam: live preview listener did not return a TCP address")
		return false
	}
	token, err := newPreviewToken()
	if err != nil {
		_ = listener.Close()
		s.logf("webcam: cannot generate the live preview token: %v", err)
		return false
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/preview.mjpg?token=%s", address.Port, token)
	meta := previewMeta{
		ID:             id,
		PID:            os.Getpid(),
		URL:            url,
		Token:          token,
		Monitor:        monitor,
		Target:         rect,
		Size:           style.Size,
		Shape:          style.Shape,
		Radius:         style.Radius,
		Rotation:       style.Rotation,
		FlipHorizontal: style.FlipHorizontal,
		Width:          style.Width,
		Height:         style.Height,
		Position:       style.Position,
	}
	body, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		_ = listener.Close()
		return false
	}
	if err := platform.WriteAtomic(s.paths.WebcamPreview, string(body)); err != nil {
		_ = listener.Close()
		s.logf("webcam: cannot write the live preview state: %v", err)
		return false
	}
	live := &livePreview{id: id, token: token, paths: s.paths, stream: frames}
	mux := http.NewServeMux()
	mux.HandleFunc("/preview.mjpg", func(w http.ResponseWriter, r *http.Request) {
		s.servePreview(live, w, r)
	})
	live.server = &http.Server{Handler: mux}
	s.mu.Lock()
	s.preview = live
	s.mu.Unlock()
	go func() {
		_ = live.server.Serve(listener)
		s.stopPreview(live)
	}()
	go func() {
		<-frames.Done()
		s.stopPreview(live)
	}()
	return true
}

func (s *Service) servePreview(live *livePreview, w http.ResponseWriter, r *http.Request) {
	if !previewTokenMatches(live.token, r.URL.Query().Get("token")) {
		http.Error(w, "preview token required", http.StatusForbidden)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=ffmpeg")
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	frames, cancel := live.stream.Subscribe()
	defer cancel()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-live.stream.Done():
			return
		case frame, open := <-frames:
			if !open {
				return
			}
			if len(frame) == 0 {
				continue
			}
			header := fmt.Sprintf("--ffmpeg\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(frame))
			if _, err := io.WriteString(w, header); err != nil {
				return
			}
			if _, err := w.Write(frame); err != nil {
				return
			}
			if _, err := io.WriteString(w, "\r\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Service) stopPreview(live *livePreview) {
	if live == nil {
		return
	}
	live.once.Do(func() {
		if live.server != nil {
			_ = live.server.Close()
		}
		s.mu.Lock()
		if s.preview == live {
			s.preview = nil
		}
		s.mu.Unlock()
		removePreviewMeta(live.paths.WebcamPreview, live.id)
	})
}

func (s *Service) stopLocalPreview() {
	s.mu.Lock()
	live := s.preview
	s.mu.Unlock()
	s.stopPreview(live)
}

func removePreviewMeta(path, id string) {
	body, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var meta previewMeta
	if json.Unmarshal(body, &meta) != nil || meta.ID != id {
		return
	}
	platform.RemoveQuiet(path)
}

// CleanupWebcam stops the preview the take owns and clears a preview record
// left behind by a dead recorder. It also ends an older mpv overlay process
// if an upgrade left one running.
func (s *Service) CleanupWebcam() {
	s.stopLocalPreview()
	if body, err := os.ReadFile(s.paths.WebcamPreview); err == nil {
		var meta previewMeta
		if json.Unmarshal(body, &meta) == nil && (meta.PID <= 0 || meta.PID == os.Getpid() || !platform.Alive(meta.PID)) {
			removePreviewMeta(s.paths.WebcamPreview, meta.ID)
		}
	}
	if pid, ok := platform.ReadPID(s.paths.WebcamPID); ok {
		platform.Kill(pid, platform.SIGTERM)
		for attempt := 0; attempt < 20; attempt++ {
			if !platform.Alive(pid) {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if platform.Alive(pid) {
			platform.Kill(pid, platform.SIGKILL)
		}
	}
	platform.RemoveQuiet(s.paths.WebcamPID)
}

// webcamDevice is the camera to open. A chosen camera that is not plugged in
// falls back to the first one found, with a notice.
// Device resolves the configured camera to a node today, falling back to the
// first camera when the chosen one is gone.
func (s *Service) Device(explicit string) (string, bool) {
	return s.webcamDevice(explicit)
}

func (s *Service) webcamDevice(explicit string) (string, bool) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit, true
		}
	}
	found := listWebcams()
	if len(found) == 0 {
		return "", false
	}
	first := found[0]
	if explicit != "" {
		platform.Notify("Reel", "normal", fmt.Sprintf("The chosen webcam is not connected, so Reel is using %s.", first.Label))
	}
	return first.ID, true
}
