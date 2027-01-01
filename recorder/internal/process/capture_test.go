package process

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseScreenCapturesKeepsValidSessions(t *testing.T) {
	raw := `{"version":1,"sessions":[
		{"id":"0x10","kind":"window","monitor":"DP-1","x":1920,"y":40,"source_width":1000,"source_height":600,"scale":1.5},
		{"id":"0x11","kind":"region","monitor":"eDP-1","x":0,"y":0,"source_width":0,"source_height":100,"scale":2},
		{"id":"0x12","kind":"monitor","monitor":"","x":0,"y":0,"source_width":2880,"source_height":1620,"scale":2}
	]}`
	sessions, ok := parseScreenCaptures(raw)
	if !ok {
		t.Fatal("valid capture reply was rejected")
	}
	if len(sessions) != 2 {
		t.Fatalf("sessions = %+v, want two valid sessions", sessions)
	}
	if sessions[0].ID != "0x10" || sessions[0].Kind != "window" || sessions[0].SourceWidth != 1000 ||
		sessions[0].SourceHeight != 600 || sessions[0].Scale != 1.5 {
		t.Errorf("window session = %+v", sessions[0])
	}
	if sessions[1].Kind != "monitor" || sessions[1].SourceWidth != 2880 || sessions[1].SourceHeight != 1620 {
		t.Errorf("monitor session = %+v", sessions[1])
	}
	for _, invalid := range []string{
		"not json",
		`{"version":2,"sessions":[{"id":"a","kind":"monitor","source_width":10,"source_height":10,"scale":1}]}`,
	} {
		if _, ok := parseScreenCaptures(invalid); ok {
			t.Errorf("invalid reply %q was accepted", invalid)
		}
	}
}

func TestScreenCapturesUsesTheCompositorSocket(t *testing.T) {
	runtime := t.TempDir()
	signature := "test-instance"
	socket := filepath.Join(runtime, "hypr", signature, ".socket.sock")
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", signature)
	commands := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buffer := make([]byte, 128)
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		n, _ := conn.Read(buffer)
		commands <- string(buffer[:n])
		_, _ = io.WriteString(conn, `{"version":1,"sessions":[{"id":"0x20","kind":"window","monitor":"DP-1","x":2220,"y":100,"source_width":1000,"source_height":600,"scale":1}]}`)
	}()
	sessions, ok := ScreenCaptures()
	if !ok || len(sessions) != 1 || sessions[0].ID != "0x20" || sessions[0].X != 2220 {
		t.Fatalf("socket captures = %+v, %t", sessions, ok)
	}
	if got := <-commands; got != "reel-exclude capture" {
		t.Errorf("socket command = %q", got)
	}
}

func TestNewScreenCaptureFindsTheStartedSession(t *testing.T) {
	old := ScreenCapture{ID: "0x10", Kind: "monitor", SourceWidth: 100, SourceHeight: 100, Scale: 1}
	opened := ScreenCapture{ID: "0x20", Kind: "window", SourceWidth: 200, SourceHeight: 100, Scale: 2}
	if got, ok := NewScreenCapture([]ScreenCapture{old}, []ScreenCapture{old, opened}); !ok || got.ID != "0x20" {
		t.Fatalf("new session = %+v, %t; want %+v", got, ok, opened)
	}
	if _, ok := NewScreenCapture([]ScreenCapture{old}, []ScreenCapture{old}); ok {
		t.Fatal("an existing session was reported as new")
	}
	if got, ok := NewScreenCapture([]ScreenCapture{}, []ScreenCapture{opened}); !ok || got.ID != "0x20" {
		t.Fatalf("baseline-less session = %+v, %t; want %+v", got, ok, opened)
	}
}
