package recorder

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

func TestTelemetryResolutionFollowsTheSelectedBackend(t *testing.T) {
	cases := []struct {
		name       string
		backend    encBackend
		configured string
		want       string
	}{
		{"GPU applies the configured cap", backendGPU, "1920x1080", "1920x1080"},
		{"GPU native keeps 0x0", backendGPU, "0x0", "0x0"},
		{"CPU fallback records native size", backendWF, "1920x1080", "0x0"},
		{"CPU fallback with native setting", backendWF, "0x0", "0x0"},
	}
	for _, test := range cases {
		if got := telemetryResolution(test.backend, test.configured); got != test.want {
			t.Errorf("%s: telemetryResolution(%v, %q) = %q, want %q",
				test.name, test.backend, test.configured, got, test.want)
		}
	}
}

func TestCPUFallbackDisablesManualZoomInsteadOfSkipping(t *testing.T) {
	settings := config.DefaultSettings()
	settings.ManualZoom = true
	portal := true
	if !disablePortalZoomForCPU("monitor:DP-1", &settings, &portal) {
		t.Fatal("manual zoom and portal capture were not disabled for the CPU fallback")
	}
	if settings.ManualZoom || portal {
		t.Fatalf("after CPU fallback disable: ManualZoom=%t portalCapture=%t, want false/false", settings.ManualZoom, portal)
	}
	// The explicit portal target still belongs to the GPU recorder only.
	settings.ManualZoom = true
	portal = true
	if disablePortalZoomForCPU("portal", &settings, &portal) {
		t.Fatal("explicit portal target was changed for the CPU fallback")
	}
	if !settings.ManualZoom || !portal {
		t.Fatalf("explicit portal target mutated: ManualZoom=%t portalCapture=%t", settings.ManualZoom, portal)
	}
	// Once disabled, another CPU attempt does not change it again.
	portal = false
	if disablePortalZoomForCPU("monitor:DP-1", &settings, &portal) {
		t.Fatal("already disabled manual zoom changed again")
	}
}

func TestLegacyPortalTokenIsNotMigratedToAMonitor(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	if err := os.MkdirAll(filepath.Dir(paths.PortalToken), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.PortalToken, []byte("legacy-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newRecorderService(paths)

	// The old shared token does not record which output it selected, so a
	// monitor take must not inherit it and later restore a different screen.
	monitor := paths.PortalTokenFor("eDP-2")
	if got := s.paths.PortalTokenFor("eDP-2"); got != monitor {
		t.Fatalf("monitor token = %q, want %q", got, monitor)
	}
	if platform.PathExists(monitor) {
		t.Fatal("the legacy token was copied to a monitor")
	}
	if body, err := os.ReadFile(paths.PortalToken); err != nil || string(body) != "legacy-token" {
		t.Fatalf("legacy token = %q, %v; want it left untouched", body, err)
	}
	if got := s.paths.PortalTokenFor(""); got != paths.PortalToken {
		t.Fatalf("explicit portal token = %q, want legacy %q", got, paths.PortalToken)
	}
}

func TestPortalTokenWithoutLegacyStaysPerMonitor(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	token := paths.PortalTokenFor("DP-1")
	if token != paths.PortalTokenFor("DP-1") {
		t.Fatalf("token = %q, want %q", token, paths.PortalTokenFor("DP-1"))
	}
	if platform.PathExists(token) || platform.PathExists(paths.PortalToken+".monitor") {
		t.Fatal("opening a fresh monitor created a token or claim")
	}
}

func TestBeginCountdownResetsStartedAt(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	now := platform.NowSecs()
	takeState := state.TakeState{
		Status:    state.StatusStarting,
		Stage:     "prepare",
		StartedAt: now - 30,
	}
	beginCountdown(paths, &takeState)
	saved, ok := state.LoadState(paths)
	if !ok {
		t.Fatal("countdown state was not written")
	}
	if saved.Stage != "countdown" {
		t.Fatalf("stage = %q, want countdown", saved.Stage)
	}
	if saved.StartedAt < now || saved.StartedAt > now+2 {
		t.Fatalf("countdown startedAt = %d, want a fresh time near %d", saved.StartedAt, now)
	}
}
