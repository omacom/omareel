package bundle

import (
	"bytes"
	"fmt"
	"testing"
	"time"
)

func mpjpegFrame(frame []byte) []byte {
	var body bytes.Buffer
	fmt.Fprintf(&body, "--ffmpeg\r\nContent-type: image/jpeg\r\nContent-length: %d\r\n\r\n", len(frame))
	body.Write(frame)
	body.WriteString("\r\n")
	return body.Bytes()
}

func TestPreviewStreamParsesFragmentedMpjpeg(t *testing.T) {
	stream := newPreviewStream()
	first := []byte{0xff, 0xd8, 1, 2, 3, 0xff, 0xd9}
	second := []byte{0xff, 0xd8, 4, 5, 6, 7, 0xff, 0xd9}
	encoded := append(mpjpegFrame(first), mpjpegFrame(second)...)

	// Split the input across every header and frame boundary.
	for offset := 0; offset < len(encoded); {
		size := 1 + offset%7
		if offset+size > len(encoded) {
			size = len(encoded) - offset
		}
		if _, err := stream.Write(encoded[offset : offset+size]); err != nil {
			t.Fatal(err)
		}
		offset += size
	}
	if got := stream.Latest(); !bytes.Equal(got, second) {
		t.Fatalf("latest = %v, want %v", got, second)
	}
	// A viewer connecting later starts with the newest frame.
	frames, cancel := stream.Subscribe()
	defer cancel()
	select {
	case got := <-frames:
		if !bytes.Equal(got, second) {
			t.Fatalf("subscribed frame = %v, want %v", got, second)
		}
	case <-time.After(time.Second):
		t.Fatal("no initial frame for a new subscriber")
	}
	_, err := stream.Write(mpjpegFrame(first))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-frames:
		if !bytes.Equal(got, first) {
			t.Fatalf("next frame = %v, want %v", got, first)
		}
	case <-time.After(time.Second):
		t.Fatal("no frame after publish")
	}
	stream.Close()
	select {
	case <-stream.Done():
	case <-time.After(time.Second):
		t.Fatal("Done did not close")
	}
}

func TestCameraPreviewInfoNormalizesStyleAndKeepsRawSize(t *testing.T) {
	recorder := &CameraRecorder{
		spec: CameraSpec{
			Size:     0.18,
			Shape:    "oval",
			Radius:   22,
			Rotation: 90,
			Flip:     true,
		},
		width:  1920,
		height: 1080,
	}
	info := recorder.PreviewInfo()
	if info.Shape != "round" || info.Rotation != 90 || !info.FlipHorizontal ||
		info.Width != 1920 || info.Height != 1080 || info.Size != 0.18 ||
		info.Radius != 22 || info.Position != "bottom-right" {
		t.Fatalf("PreviewInfo = %+v", info)
	}
}
