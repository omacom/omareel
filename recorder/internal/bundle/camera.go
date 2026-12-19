package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// CameraSizeFraction maps the panel's corner-size names to the fraction of the
// output height the editor's camera bubble starts at. It mirrors the live
// overlay's overlayRect: the editor must not start every take at one size.
func CameraSizeFraction(size string) float64 {
	switch size {
	case "small":
		return 0.18
	case "large":
		return 0.3375
	default:
		return 0.25
	}
}

// cameraPosition is the corner the recorder puts the live overlay in. The
// editor starts its bubble in the same corner.
const cameraPosition = "bottom-right"

// CameraSpec describes the optional camera track.
type CameraSpec struct {
	Dir      string
	Device   string
	Height   int
	FPS      int
	Rotation int
	Flip     bool
	Shape    string
	Radius   float64
	Size     float64
	PIDPath  string
}

// CameraRecorder owns one ffmpeg camera process. It records beside the screen
// so the editor can place the bubble itself; the live overlay must not be part
// of screen.mp4.
type CameraRecorder struct {
	spec      CameraSpec
	width     int
	height    int
	video     string
	marker    string
	meta      string
	command   *exec.Cmd
	done      chan struct{}
	stopWatch chan struct{}
	once      sync.Once
	mu        sync.Mutex
	firstUS   int64
	exited    bool
}

// StartCamera begins the camera track when a camera and a bundle are present.
// A failure is logged and the recording continues without the camera.
func StartCamera(spec CameraSpec, logf func(string, ...any)) *CameraRecorder {
	if spec.Device == "" || spec.Dir == "" {
		return nil
	}
	if spec.Height != 720 {
		spec.Height = 1080
	}
	if spec.FPS <= 0 {
		spec.FPS = 30
	}
	if spec.Shape == "" {
		spec.Shape = "round"
	}
	if spec.Radius <= 0 {
		spec.Radius = 16
	}
	width, height := 1280, 720
	if spec.Height == 1080 {
		width, height = 1920, 1080
	}
	recorder := &CameraRecorder{
		spec:      spec,
		width:     width,
		height:    height,
		video:     filepath.Join(spec.Dir, "camera.mp4"),
		marker:    filepath.Join(spec.Dir, "camera.mp4.ts"),
		meta:      filepath.Join(spec.Dir, "camera.meta.json"),
		done:      make(chan struct{}),
		stopWatch: make(chan struct{}),
	}
	if err := recorder.start(); err != nil {
		if logf != nil {
			logf("camera: %v", err)
		}
		return nil
	}
	_ = writeCameraMeta(recorder)
	go recorder.watchFirstFrame()
	return recorder
}

func (c *CameraRecorder) start() error {
	args := []string{
		"-y", "-loglevel", "error",
		"-f", "v4l2",
		"-framerate", strconv.Itoa(c.spec.FPS),
		"-video_size", fmt.Sprintf("%dx%d", c.width, c.height),
		"-i", c.spec.Device,
		"-an",
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "23",
		"-pix_fmt", "yuv420p",
	}
	if filter := cameraFilter(c.spec.Rotation, c.spec.Flip); filter != "" {
		args = append(args, "-vf", filter)
	}
	args = append(args, "-movflags", "+frag_keyframe+empty_moov+default_base_moof", c.video)
	c.command = exec.Command("ffmpeg", args...)
	c.command.Stdin = nil
	c.command.Stdout = nil
	c.command.Stderr = nil
	if err := c.command.Start(); err != nil {
		return err
	}
	if c.spec.PIDPath != "" && c.command.Process != nil {
		_ = platform.WritePID(c.spec.PIDPath, c.command.Process.Pid)
	}
	go func() {
		_ = c.command.Wait()
		c.mu.Lock()
		c.exited = true
		c.mu.Unlock()
		close(c.done)
	}()
	return nil
}

func cameraFilter(rotation int, flip bool) string {
	parts := make([]string, 0, 2)
	switch rotation {
	case 90:
		parts = append(parts, "transpose=1")
	case 180:
		parts = append(parts, "transpose=1,transpose=1")
	case 270:
		parts = append(parts, "transpose=2")
	}
	if flip {
		parts = append(parts, "hflip")
	}
	if len(parts) == 0 {
		return ""
	}
	result := ""
	for index, part := range parts {
		if index > 0 {
			result += ","
		}
		result += part
	}
	return result
}

func (c *CameraRecorder) watchFirstFrame() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopWatch:
			return
		case <-ticker.C:
			info, err := os.Stat(c.video)
			if err != nil || info.Size() == 0 {
				continue
			}
			c.mu.Lock()
			if c.firstUS == 0 {
				c.firstUS = platform.MonotonicUS()
				_ = platform.WriteAtomic(c.marker, fmt.Sprintf(
					"monotonic_microsec\trealtime_microsec\n%d\t%d\n",
					c.firstUS, time.Now().UnixMicro(),
				))
			}
			c.mu.Unlock()
			return
		}
	}
}

// FirstFrameUS is the camera's first frame, or 0 when it never produced one.
func (c *CameraRecorder) FirstFrameUS() int64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.firstUS
}

// Stop ends the camera process and removes an empty track.
func (c *CameraRecorder) Stop() {
	if c == nil {
		return
	}
	c.once.Do(func() {
		close(c.stopWatch)
		if c.spec.PIDPath != "" {
			platform.RemoveQuiet(c.spec.PIDPath)
		}
		if c.command != nil && c.command.Process != nil {
			_ = c.command.Process.Signal(os.Interrupt)
			select {
			case <-c.done:
			case <-time.After(5 * time.Second):
				_ = c.command.Process.Kill()
				<-c.done
			}
		}
		info, err := os.Stat(c.video)
		if err != nil || info.Size() == 0 {
			platform.RemoveQuiet(c.video)
			platform.RemoveQuiet(c.marker)
			platform.RemoveQuiet(c.meta)
			return
		}
		if _, ok := readFirstFrame(c.marker); !ok {
			_ = platform.WriteAtomic(c.marker, fmt.Sprintf(
				"monotonic_microsec\trealtime_microsec\n%d\t%d\n",
				platform.MonotonicUS(), time.Now().UnixMicro(),
			))
		}
		c.mu.Lock()
		c.firstUS, _ = readFirstFrame(c.marker)
		c.mu.Unlock()
		_ = writeCameraMeta(c)
	})
}

type cameraMeta struct {
	Device          string  `json:"device"`
	RequestedHeight int     `json:"requestedHeight"`
	Width           int     `json:"width"`
	Height          int     `json:"height"`
	FPS             int     `json:"fps"`
	FirstFrameUS    int64   `json:"first_frame_us"`
	Backend         string  `json:"backend"`
	Rotation        int     `json:"rotation"`
	FlipHorizontal  bool    `json:"flipHorizontal"`
	Shape           string  `json:"shape"`
	Radius          float64 `json:"radius"`
	Size            float64 `json:"size"`
	Position        string  `json:"position"`
}

func writeCameraMeta(c *CameraRecorder) error {
	meta := cameraMeta{
		Device:          c.spec.Device,
		RequestedHeight: c.spec.Height,
		Width:           c.width,
		Height:          c.height,
		FPS:             c.spec.FPS,
		FirstFrameUS:    c.FirstFrameUS(),
		Backend:         "ffmpeg-pipe",
		Rotation:        c.spec.Rotation,
		FlipHorizontal:  c.spec.Flip,
		Shape:           c.spec.Shape,
		Radius:          c.spec.Radius,
		Size:            c.spec.Size,
		Position:        cameraPosition,
	}
	body, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return platform.WriteAtomic(c.meta, string(body))
}

// readCameraMeta reads the sidecar the recorder leaves beside camera.mp4.
func readCameraMeta(dir string) (cameraMeta, bool) {
	body, err := os.ReadFile(filepath.Join(dir, "camera.meta.json"))
	if err != nil {
		return cameraMeta{}, false
	}
	var meta cameraMeta
	if err := json.Unmarshal(body, &meta); err != nil {
		return cameraMeta{}, false
	}
	return meta, true
}
