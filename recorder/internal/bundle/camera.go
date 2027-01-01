package bundle

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/omacom/reel/internal/platform"
)

// CameraSizeFraction maps the panel's corner-size names to the fraction of the
// output height the editor's camera bubble starts at. The live preview uses
// the same fraction so the recorder and the editor show the same bubble.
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
	// Preview encodes a live MJPEG stream to stdout beside camera.mp4.
	Preview bool
}

// CameraRecorder owns one ffmpeg camera process. It records beside the screen
// so the editor can place the bubble itself; the live overlay must not be part
// of screen.mp4. When Preview is on, the same V4L2 capture also produces a
// scaled MJPEG stream for the shell's live bubble.
type CameraRecorder struct {
	spec        CameraSpec
	width       int
	height      int
	inputFormat string
	video       string
	marker      string
	meta        string
	command     *exec.Cmd
	preview     *PreviewStream
	done        chan struct{}
	scanDone    chan struct{}
	once        sync.Once
	mu          sync.Mutex
	firstUS     int64
	exited      bool
	errorTail   string
	logf        func(string, ...any)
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
	switch spec.Shape {
	case "round", "square", "rectangle":
	default:
		spec.Shape = "round"
	}
	if spec.Radius <= 0 {
		spec.Radius = 16
	}
	if spec.Size <= 0 {
		spec.Size = CameraSizeFraction("")
	}
	capture := cameraCaptureFor(spec.Device, spec.Height, spec.FPS)
	spec.FPS = capture.fps
	recorder := &CameraRecorder{
		spec:        spec,
		width:       capture.width,
		height:      capture.height,
		inputFormat: capture.inputFormat,
		video:       filepath.Join(spec.Dir, "camera.mp4"),
		marker:      filepath.Join(spec.Dir, "camera.mp4.ts"),
		meta:        filepath.Join(spec.Dir, "camera.meta.json"),
		done:        make(chan struct{}),
		scanDone:    make(chan struct{}),
		logf:        logf,
	}
	if spec.Preview {
		recorder.preview = newPreviewStream()
	}
	if err := recorder.start(); err != nil {
		if recorder.preview != nil {
			recorder.preview.Close()
		}
		if logf != nil {
			logf("camera: %v", err)
		}
		return nil
	}
	_ = writeCameraMeta(recorder)
	return recorder
}

func (c *CameraRecorder) captureArgs() []string {
	args := []string{
		"-y", "-nostats", "-loglevel", "info",
		// Preserve the V4L2 buffer timestamp through the filter graph so the
		// showinfo line can report when the frame was actually captured.
		"-copyts",
		"-f", "v4l2",
	}
	if c.inputFormat != "" {
		args = append(args, "-input_format", c.inputFormat)
	}
	args = append(args,
		"-framerate", strconv.Itoa(c.spec.FPS),
		"-video_size", fmt.Sprintf("%dx%d", c.width, c.height),
		"-i", c.spec.Device,
	)
	// showinfo emits one line as soon as the first decoded frame reaches the
	// filter graph. With -copyts its pts is the V4L2 kernel buffer timestamp in
	// CLOCK_MONOTONIC microseconds, so the marker records capture time rather
	// than when Go reads the stderr line. Rotation and flip stay as editable
	// editor choices in capture.json; the recorded camera.mp4 stays
	// untransformed so they are applied exactly once.
	filters := []string{"showinfo"}
	if c.preview != nil {
		// One V4L2 reader feeds both the camera track and the live preview.
		// The preview is deliberately small; the editor still gets full size.
		filter := fmt.Sprintf("[0:v]%s,split=2[record][live];[live]scale=%d:-2[liveout]",
			strings.Join(filters, ","), previewWidth)
		args = append(args,
			"-filter_complex", filter,
			"-map", "[record]", "-an",
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "23",
			"-pix_fmt", "yuv420p",
			"-movflags", "+frag_every_frame+empty_moov+default_base_moof",
			c.video,
			"-map", "[liveout]", "-an",
			"-c:v", "mjpeg",
			"-q:v", "5",
			"-f", "mpjpeg",
			"pipe:1",
		)
	} else {
		args = append(args,
			"-an",
			"-c:v", "libx264",
			"-preset", "veryfast",
			"-crf", "23",
			"-pix_fmt", "yuv420p",
			"-vf", strings.Join(filters, ","),
			"-movflags", "+frag_every_frame+empty_moov+default_base_moof",
			c.video,
		)
	}
	return args
}

func (c *CameraRecorder) start() error {
	args := c.captureArgs()
	c.command = exec.Command("ffmpeg", args...)
	c.command.Stdin = nil
	c.command.Stdout = nil
	if c.preview != nil {
		c.command.Stdout = c.preview
	}
	stderr, err := c.command.StderrPipe()
	if err != nil {
		return err
	}
	if err := c.command.Start(); err != nil {
		return err
	}
	if c.spec.PIDPath != "" && c.command.Process != nil {
		_ = platform.WritePID(c.spec.PIDPath, c.command.Process.Pid)
	}
	go c.readStderr(stderr)
	go func() {
		_ = c.command.Wait()
		if c.preview != nil {
			c.preview.Close()
		}
		c.mu.Lock()
		c.exited = true
		c.mu.Unlock()
		close(c.done)
	}()
	return nil
}

// Preview returns the live frame stream, or nil when preview was not asked
// for or the recorder could not start.
func (c *CameraRecorder) Preview() *PreviewStream {
	if c == nil {
		return nil
	}
	return c.preview
}

// CameraPreviewInfo is the camera's bubble style and source geometry for the
// live preview, matching what the editor reads from capture.json.
type CameraPreviewInfo struct {
	Size           float64
	Shape          string
	Radius         float64
	Rotation       int
	FlipHorizontal bool
	Width          int
	Height         int
	Position       string
}

// PreviewInfo reports the normalized style and the raw camera.mp4 dimensions
// the editor will see. Rotation and flip are applied by the preview and editor
// from this style, so the source dimensions stay untransformed.
func (c *CameraRecorder) PreviewInfo() CameraPreviewInfo {
	if c == nil {
		return CameraPreviewInfo{}
	}
	rotation := c.spec.Rotation
	if rotation != 90 && rotation != 180 && rotation != 270 {
		rotation = 0
	}
	shape := c.spec.Shape
	if shape != "square" && shape != "rectangle" {
		shape = "round"
	}
	return CameraPreviewInfo{
		Size:           c.spec.Size,
		Shape:          shape,
		Radius:         c.spec.Radius,
		Rotation:       rotation,
		FlipHorizontal: c.spec.Flip,
		Width:          c.width,
		Height:         c.height,
		Position:       cameraPosition,
	}
}

var (
	cameraShowInfoFirst = regexp.MustCompile(`\bn:\s*0\s+pts:\s*(\S+)`)
	cameraFormatHeader  = regexp.MustCompile(`^\s*\[\d+\]:\s+'([^']+)'\s+\(([^)]*)\)`)
	cameraDiscreteSize  = regexp.MustCompile(`^\s*Size:\s+Discrete\s+(\d+)x(\d+)`)
	cameraIntervalFPS   = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*fps`)
	cameraFFmpegList    = regexp.MustCompile(`\]\s*(?:Compressed|Raw)\s*:\s*(\S+)\s*:\s*[^:]*:\s*(.*)$`)
	cameraFFmpegSize    = regexp.MustCompile(`(\d+)x(\d+)`)
)

func (c *CameraRecorder) readStderr(r io.Reader) {
	defer close(c.scanDone)
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		var markedMono, markedReal int64
		c.mu.Lock()
		if c.firstUS == 0 {
			if pts, ok := cameraShowInfoFirstPTS(line); ok {
				nowMono := platform.MonotonicUS()
				nowReal := time.Now().UnixMicro()
				markedMono = cameraMonotonicUS(pts, nowMono, nowReal)
				markedReal = nowReal - (nowMono - markedMono)
				c.firstUS = markedMono
				c.errorTail = ""
			}
			if c.firstUS == 0 && (strings.Contains(lower, "error") || strings.Contains(lower, "invalid") ||
				strings.Contains(lower, "busy") || strings.Contains(lower, "cannot") || strings.Contains(lower, "failed")) {
				c.errorTail = line
			}
		}
		c.mu.Unlock()
		if markedMono > 0 {
			_ = platform.WriteAtomic(c.marker, fmt.Sprintf(
				"monotonic_microsec\trealtime_microsec\n%d\t%d\n",
				markedMono, markedReal,
			))
		}
	}
}

// cameraShowInfoFirstPTS reads the first frame's pts from a showinfo line.
// ok is true for the n: 0 line even when pts is missing, so the fallback time
// still marks the frame that opened the track.
func cameraShowInfoFirstPTS(line string) (int64, bool) {
	match := cameraShowInfoFirst.FindStringSubmatch(line)
	if match == nil {
		return 0, false
	}
	pts, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil || pts <= 0 {
		return 0, true
	}
	return pts, true
}

// cameraMonotonicUS puts a V4L2 buffer timestamp on CLOCK_MONOTONIC. Most
// drivers report monotonic microseconds already; drivers that report wall-clock
// microseconds are converted with the current clock offset. A missing or zero
// timestamp falls back to the current monotonic clock.
func cameraMonotonicUS(pts, nowMono, nowReal int64) int64 {
	if pts <= 0 {
		return nowMono
	}
	if absInt64(pts-nowReal) < absInt64(pts-nowMono) {
		return pts - (nowReal - nowMono)
	}
	return pts
}

func absInt64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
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
		if c.command != nil && c.command.Process != nil {
			_ = c.command.Process.Signal(os.Interrupt)
			select {
			case <-c.done:
			case <-time.After(5 * time.Second):
				_ = c.command.Process.Kill()
				<-c.done
			}
		}
		if c.scanDone != nil {
			select {
			case <-c.scanDone:
			case <-time.After(time.Second):
			}
		}
		if c.spec.PIDPath != "" {
			platform.RemoveQuiet(c.spec.PIDPath)
		}
		first := c.FirstFrameUS()
		if first == 0 {
			c.removeEmptyTrack()
			return
		}
		width, height := ProbeSize(c.video)
		if width <= 0 || height <= 0 {
			c.removeEmptyTrack()
			return
		}
		c.mu.Lock()
		c.width, c.height = width, height
		c.mu.Unlock()
		_ = writeCameraMeta(c)
	})
}

func (c *CameraRecorder) removeEmptyTrack() {
	platform.RemoveQuiet(c.video)
	platform.RemoveQuiet(c.marker)
	platform.RemoveQuiet(c.meta)
	if c.logf != nil {
		c.mu.Lock()
		tail := c.errorTail
		c.mu.Unlock()
		if tail != "" {
			c.logf("camera: %s", tail)
		} else {
			c.logf("camera: capture produced no frames; recording without the camera track")
		}
	}
}

type cameraSizeFormat struct {
	width  int
	height int
	fps    []int
}

type cameraFormatInfo struct {
	code  string
	sizes []cameraSizeFormat
}

type cameraCapture struct {
	width       int
	height      int
	fps         int
	inputFormat string
}

// cameraInputFormat maps a v4l2 fourcc or ffmpeg input format name onto the
// ffmpeg v4l2 demuxer's -input_format value.
func cameraInputFormat(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "MJPG":
		return "mjpeg"
	case "YUYV":
		return "yuyv422"
	case "UYVY":
		return "uyvy422"
	case "NV12":
		return "nv12"
	case "YVYU":
		return "yvyu422"
	case "H264":
		return "h264"
	case "HEVC", "H265":
		return "hevc"
	}
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "mjpeg", "yuyv422", "uyvy422", "nv12", "yvyu422", "h264", "hevc":
		return strings.ToLower(strings.TrimSpace(code))
	}
	return ""
}

func cameraFormatPreference(code string) int {
	switch cameraInputFormat(code) {
	case "mjpeg":
		return 0
	case "yuyv422", "uyvy422", "yvyu422":
		return 1
	default:
		return 2
	}
}

func parseV4L2Formats(text string) []cameraFormatInfo {
	var formats []cameraFormatInfo
	formatIndex, sizeIndex := -1, -1
	for _, line := range strings.Split(text, "\n") {
		if match := cameraFormatHeader.FindStringSubmatch(line); len(match) == 3 {
			formats = append(formats, cameraFormatInfo{code: match[1]})
			formatIndex = len(formats) - 1
			sizeIndex = -1
			continue
		}
		if formatIndex < 0 {
			continue
		}
		if match := cameraDiscreteSize.FindStringSubmatch(line); len(match) == 3 {
			width, _ := strconv.Atoi(match[1])
			height, _ := strconv.Atoi(match[2])
			formats[formatIndex].sizes = append(formats[formatIndex].sizes, cameraSizeFormat{width: width, height: height})
			sizeIndex = len(formats[formatIndex].sizes) - 1
			continue
		}
		if sizeIndex >= 0 {
			for _, match := range cameraIntervalFPS.FindAllStringSubmatch(line, -1) {
				if len(match) != 2 {
					continue
				}
				value, err := strconv.ParseFloat(match[1], 64)
				if err != nil || value <= 0 {
					continue
				}
				fps := int(math.Round(value))
				if fps <= 0 {
					continue
				}
				formats[formatIndex].sizes[sizeIndex].fps = appendUniqueInt(formats[formatIndex].sizes[sizeIndex].fps, fps)
			}
		}
	}
	return formats
}

func parseFFmpegFormats(text string) []cameraFormatInfo {
	var formats []cameraFormatInfo
	for _, line := range strings.Split(text, "\n") {
		match := cameraFFmpegList.FindStringSubmatch(line)
		if len(match) != 3 {
			continue
		}
		code := strings.TrimSpace(match[1])
		if cameraInputFormat(code) == "" {
			continue
		}
		format := cameraFormatInfo{code: code}
		for _, size := range cameraFFmpegSize.FindAllStringSubmatch(match[2], -1) {
			width, _ := strconv.Atoi(size[1])
			height, _ := strconv.Atoi(size[2])
			if width > 0 && height > 0 {
				format.sizes = append(format.sizes, cameraSizeFormat{width: width, height: height})
			}
		}
		if len(format.sizes) > 0 {
			formats = append(formats, format)
		}
	}
	return formats
}

func appendUniqueInt(values []int, value int) []int {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func probeCameraFormats(device string) []cameraFormatInfo {
	if platform.ToolAvailable("v4l2-ctl") {
		if output, err := platform.RunStdoutWithin(2*time.Second, "v4l2-ctl", "--list-formats-ext", "-d", device); err == nil {
			if formats := parseV4L2Formats(output); len(formats) > 0 {
				return formats
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner", "-f", "v4l2", "-list_formats", "all", "-i", device,
	).CombinedOutput()
	if err != nil && len(output) == 0 {
		return nil
	}
	return parseFFmpegFormats(string(output))
}

func chooseCameraFPS(rates []int, requested int) int {
	if len(rates) == 0 {
		if requested > 0 {
			return requested
		}
		return 30
	}
	unique := append([]int(nil), rates...)
	sort.Ints(unique)
	chosen := 0
	for _, rate := range unique {
		if rate <= requested && rate > chosen {
			chosen = rate
		}
	}
	if chosen > 0 {
		return chosen
	}
	for _, rate := range unique {
		if rate > requested {
			return rate
		}
	}
	return unique[len(unique)-1]
}

func selectCameraFormat(formats []cameraFormatInfo, requestedHeight, requestedFPS int) (cameraCapture, bool) {
	if requestedHeight <= 0 {
		requestedHeight = 1080
	}
	if requestedFPS <= 0 {
		requestedFPS = 30
	}
	type candidate struct {
		capture cameraCapture
		aspect  int
		pref    int
	}
	var candidates []candidate
	for _, format := range formats {
		input := cameraInputFormat(format.code)
		if input == "" {
			continue
		}
		pref := cameraFormatPreference(format.code)
		for _, size := range format.sizes {
			if size.width <= 0 || size.height <= 0 {
				continue
			}
			fps := chooseCameraFPS(size.fps, requestedFPS)
			candidates = append(candidates, candidate{
				capture: cameraCapture{width: size.width, height: size.height, fps: fps, inputFormat: input},
				aspect:  int(math.Abs(float64(size.width*9 - size.height*16))),
				pref:    pref,
			})
		}
	}
	if len(candidates) == 0 {
		return cameraCapture{}, false
	}
	smooth := min(requestedFPS, 24)
	var smoothCandidates []candidate
	for _, item := range candidates {
		if item.capture.fps >= smooth {
			smoothCandidates = append(smoothCandidates, item)
		}
	}
	if len(smoothCandidates) > 0 {
		candidates = smoothCandidates
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		left, right := candidates[i], candidates[j]
		leftDiff := absInt(left.capture.height - requestedHeight)
		rightDiff := absInt(right.capture.height - requestedHeight)
		if leftDiff != rightDiff {
			return leftDiff < rightDiff
		}
		if left.aspect != right.aspect {
			return left.aspect < right.aspect
		}
		if left.pref != right.pref {
			return left.pref < right.pref
		}
		if left.capture.fps != right.capture.fps {
			return left.capture.fps > right.capture.fps
		}
		if left.capture.height != right.capture.height {
			return left.capture.height > right.capture.height
		}
		return left.capture.inputFormat < right.capture.inputFormat
	})
	return candidates[0].capture, true
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func cameraCaptureFor(device string, requestedHeight, requestedFPS int) cameraCapture {
	fallback := cameraCapture{fps: requestedFPS}
	if fallback.fps <= 0 {
		fallback.fps = 30
	}
	if requestedHeight == 720 {
		fallback.width, fallback.height = 1280, 720
	} else {
		fallback.width, fallback.height = 1920, 1080
	}
	if formats := probeCameraFormats(device); len(formats) > 0 {
		if selected, ok := selectCameraFormat(formats, requestedHeight, requestedFPS); ok {
			return selected
		}
	}
	return fallback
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
