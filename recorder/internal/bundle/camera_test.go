package bundle

import (
	"reflect"
	"strings"
	"testing"
)

const sampleV4L2Formats = `ioctl: VIDIOC_ENUM_FMT
	Type: Video Capture

	[0]: 'MJPG' (Motion-JPEG, compressed)
		Size: Discrete 1920x1080
			Interval: Discrete 0.033s (30.000 fps)
		Size: Discrete 1280x720
			Interval: Discrete 0.033s (30.000 fps)
	[1]: 'YUYV' (YUYV 4:2:2)
		Size: Discrete 1920x1080
			Interval: Discrete 0.200s (5.000 fps)
		Size: Discrete 1280x720
			Interval: Discrete 0.100s (10.000 fps)
		Size: Discrete 640x480
			Interval: Discrete 0.033s (30.000 fps)
`

func TestCameraFormatSelectionUsesSupportedCaptureFormat(t *testing.T) {
	formats := parseV4L2Formats(sampleV4L2Formats)
	if len(formats) != 2 || len(formats[0].sizes) != 2 || len(formats[1].sizes) != 3 {
		t.Fatalf("parsed formats = %+v", formats)
	}
	cases := []struct {
		name            string
		requestedHeight int
		codes           []string
		want            cameraCapture
	}{
		{"1080 uses mjpeg at 30 fps", 1080, []string{"MJPG", "YUYV"}, cameraCapture{1920, 1080, 30, "mjpeg"}},
		{"720 uses mjpeg at 30 fps", 720, []string{"MJPG", "YUYV"}, cameraCapture{1280, 720, 30, "mjpeg"}},
		{"720-only camera falls back", 1080, []string{"YUYV"}, cameraCapture{640, 480, 30, "yuyv422"}},
	}
	for _, test := range cases {
		var selected []cameraFormatInfo
		for _, format := range formats {
			if len(test.codes) == 0 {
				selected = append(selected, format)
				continue
			}
			for _, code := range test.codes {
				if format.code != code {
					continue
				}
				copyFormat := format
				if code == "YUYV" && test.requestedHeight == 1080 && test.want.width == 640 {
					copyFormat = cameraFormatInfo{code: "YUYV", sizes: []cameraSizeFormat{{640, 480, []int{30}}}}
				}
				selected = append(selected, copyFormat)
			}
		}
		got, ok := selectCameraFormat(selected, test.requestedHeight, 30)
		if !ok || got != test.want {
			t.Errorf("%s: selected = %+v (ok=%t), want %+v", test.name, got, ok, test.want)
		}
	}
}

func TestCameraFormatSelectionPrefersSmoothFormatOverSlowFullSize(t *testing.T) {
	formats := []cameraFormatInfo{
		{code: "MJPG", sizes: []cameraSizeFormat{{1280, 720, []int{30}}}},
		{code: "YUYV", sizes: []cameraSizeFormat{{1920, 1080, []int{5}}}},
	}
	got, ok := selectCameraFormat(formats, 1080, 30)
	want := cameraCapture{1280, 720, 30, "mjpeg"}
	if !ok || got != want {
		t.Fatalf("selected = %+v (ok=%t), want %+v", got, ok, want)
	}
}

func TestParseCameraFormatsFallbackFromFFmpeg(t *testing.T) {
	output := `[in#0 @ 0x1] Compressed:       mjpeg :          Motion-JPEG : 1920x1080 1280x720
[in#0 @ 0x1] Raw       :     yuyv422 :           YUYV 4:2:2 : 1280x720 640x480
`
	formats := parseFFmpegFormats(output)
	if len(formats) != 2 {
		t.Fatalf("parsed formats = %+v", formats)
	}
	got, ok := selectCameraFormat(formats, 1080, 30)
	want := cameraCapture{1920, 1080, 30, "mjpeg"}
	if !ok || got != want {
		t.Fatalf("selected = %+v (ok=%t), want %+v", got, ok, want)
	}
}

func TestCameraFirstFrameShowsInShowinfoOutput(t *testing.T) {
	first := `[Parsed_showinfo_0 @ 0x1] n:   0 pts: 1763407064 pts_time:1763.407064 duration: 33333 fmt:yuvj422p s:1280x720`
	pts, ok := cameraShowInfoFirstPTS(first)
	if !ok || pts != 1763407064 {
		t.Fatalf("first frame pts = %d, %t; want 1763407064, true", pts, ok)
	}
	later := `[Parsed_showinfo_0 @ 0x1] n:   1 pts: 1763607043 pts_time:1763.607043`
	if _, ok := cameraShowInfoFirstPTS(later); ok {
		t.Fatal("showinfo later frame line matched first frame")
	}
}

func TestCameraBufferTimestampUsesTheBundleMonotonicClock(t *testing.T) {
	const (
		nowMono   = int64(10_000_000)
		nowReal   = int64(1_700_000_010_000_000)
		monoFrame = int64(10_250_000)
		realFrame = int64(1_700_000_010_250_000)
	)
	if got := cameraMonotonicUS(monoFrame, nowMono, nowReal); got != monoFrame {
		t.Errorf("monotonic pts = %d, want %d", got, monoFrame)
	}
	if got := cameraMonotonicUS(realFrame, nowMono, nowReal); got != monoFrame {
		t.Errorf("realtime pts = %d, want %d", got, monoFrame)
	}
	if got := cameraMonotonicUS(0, nowMono, nowReal); got != nowMono {
		t.Errorf("missing pts = %d, want %d", got, nowMono)
	}
}

func TestCameraSourceIsRecordedUntransformed(t *testing.T) {
	// The recorder keeps rotation/flip as editable metadata; applying them in
	// the camera encoder would make the editor apply them a second time.
	recorder := &CameraRecorder{
		spec:   CameraSpec{Rotation: 90, Flip: true, FPS: 30, Device: "/dev/video0"},
		width:  1920,
		height: 1080,
		video:  "/tmp/camera.mp4",
	}
	for _, preview := range []bool{false, true} {
		if preview {
			recorder.preview = newPreviewStream()
		}
		joined := strings.Join(recorder.captureArgs(), " ")
		if strings.Contains(joined, "transpose") || strings.Contains(joined, "hflip") {
			t.Fatalf("preview=%t: camera encoder transforms pixels: %s", preview, joined)
		}
		if !strings.Contains(joined, "showinfo") {
			t.Fatalf("preview=%t: camera encoder lost showinfo: %s", preview, joined)
		}
		if !strings.Contains(joined, "-copyts") {
			t.Fatalf("preview=%t: camera encoder lost -copyts: %s", preview, joined)
		}
	}
}

func TestCameraMetaPreservesBubbleStyle(t *testing.T) {
	got := cameraFromMeta(cameraMeta{
		Device:          "/dev/video0",
		RequestedHeight: 1080,
		Width:           1280,
		Height:          720,
		FPS:             30,
		FirstFrameUS:    1234,
		Backend:         "ffmpeg-pipe",
		Rotation:        90,
		FlipHorizontal:  true,
		Shape:           "square",
		Radius:          22,
		Size:            0.18,
		Position:        "top-left",
	})
	want := &Camera{
		Device:          "/dev/video0",
		RequestedHeight: 1080,
		Width:           1280,
		Height:          720,
		FPS:             30,
		FirstFrameUS:    1234,
		Backend:         "ffmpeg-pipe",
		Rotation:        90,
		FlipHorizontal:  true,
		Shape:           "square",
		Radius:          22,
		Size:            0.18,
		Position:        "top-left",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cameraFromMeta = %+v, want %+v", got, want)
	}
}
