package webcam

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/omacom/reel/internal/capture"
	"github.com/omacom/reel/internal/platform"
)

func TestPreviewPlacementTracksTargetMonitor(t *testing.T) {
	monitors := []capture.Monitor{
		{Name: "eDP-2", X: 0, Y: 0, Width: 2880, Height: 1620, Scale: 2, Focused: true},
		{Name: "HDMI-A-1", X: 1440, Y: 0, Width: 1920, Height: 1080, Scale: 1},
	}
	name, target, ok := previewPlacement("monitor:eDP-2", "", monitors)
	if !ok || name != "eDP-2" || target != (previewTarget{Width: 1440, Height: 810}) {
		t.Fatalf("monitor placement = %q %+v %t", name, target, ok)
	}
	name, target, ok = previewPlacement("region:800x600+1600+100", "", monitors)
	if !ok || name != "HDMI-A-1" || target != (previewTarget{X: 160, Y: 100, Width: 800, Height: 600}) {
		t.Fatalf("region placement = %q %+v %t", name, target, ok)
	}
	// A portal pick has no recorded rectangle; it stays on the focused output.
	name, target, ok = previewPlacement("portal", "", monitors)
	if !ok || name != "eDP-2" || target != (previewTarget{Width: 1440, Height: 810}) {
		t.Fatalf("portal placement = %q %+v %t", name, target, ok)
	}
	if _, _, ok := previewPlacement("monitor:GONE-1", "", monitors); ok {
		t.Fatal("missing monitor got a placement")
	}
}

func TestNormalizePreviewStyleMatchesEditorDefaults(t *testing.T) {
	got := normalizePreviewStyle(PreviewStyle{Shape: "oval", Rotation: 45, Width: 1280})
	want := PreviewStyle{
		Size:     0.25,
		Shape:    "round",
		Radius:   16,
		Rotation: 0,
		Width:    1280,
		Height:   1080,
		Position: "bottom-right",
	}
	if got != want {
		t.Fatalf("normalizePreviewStyle = %+v, want %+v", got, want)
	}
}

type testFrames struct {
	frames chan []byte
	done   chan struct{}
}

func (f *testFrames) Subscribe() (<-chan []byte, func()) {
	return f.frames, func() {}
}

func (f *testFrames) Done() <-chan struct{} { return f.done }

func TestPreviewStreamRequiresItsToken(t *testing.T) {
	service := New(platform.ForTest(t.TempDir()))
	live := &livePreview{token: "secret-token"}

	for _, target := range []string{
		"http://127.0.0.1/preview.mjpg",
		"http://127.0.0.1/preview.mjpg?token=wrong",
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, target, nil)
		service.servePreview(live, recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403", target, recorder.Code)
		}
	}

	frames := &testFrames{frames: make(chan []byte, 1), done: make(chan struct{})}
	frames.frames <- []byte("jpeg-frame")
	close(frames.frames)
	allowed := &livePreview{token: "secret-token", stream: frames}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/preview.mjpg?token=secret-token", nil)
	service.servePreview(allowed, recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("allowed status = %d, want 200", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "jpeg-frame") {
		t.Fatalf("allowed body missing frame: %q", recorder.Body.String())
	}
}

func TestPreviewTokensAreRandomAndURLSafe(t *testing.T) {
	first, err := newPreviewToken()
	if err != nil {
		t.Fatal(err)
	}
	second, err := newPreviewToken()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) < 32 {
		t.Fatalf("tokens = %q, %q; want distinct long tokens", first, second)
	}
	for _, ch := range first {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			t.Fatalf("token %q contains unsafe character %q", first, ch)
		}
	}
}
