package recorder

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

func TestManualZoomRigidMatchesTheLiveCamera(t *testing.T) {
	settings := config.DefaultSettings()
	settings.ManualZoom = true
	settings.FollowPointer = true
	cases := []struct {
		name      string
		take      state.TakeState
		settings  config.Settings
		wantRigid bool
	}{
		{"monitor follow is rigid", state.TakeState{TargetKind: "monitor", Target: "monitor:DP-1"}, settings, true},
		{"portal stays detached", state.TakeState{TargetKind: "portal", Target: "portal"}, settings, false},
		{"portal monitor capture stays detached", state.TakeState{TargetKind: "portal", Target: "monitor:DP-1"}, settings, false},
		{"push camera is detached", state.TakeState{TargetKind: "monitor"}, func() config.Settings {
			s := settings
			s.FollowPointer = false
			return s
		}(), false},
		{"manual zoom off", state.TakeState{TargetKind: "monitor"}, func() config.Settings {
			s := settings
			s.ManualZoom = false
			return s
		}(), false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := manualZoomRigidForTake(&test.settings, test.take); got != test.wantRigid {
				t.Errorf("manualZoomRigidForTake = %t, want %t", got, test.wantRigid)
			}
		})
	}
}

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

func TestMonitorManualZoomUsesOnlyASavedPortalSource(t *testing.T) {
	settings := config.DefaultSettings()
	settings.ManualZoom = true
	missing := filepath.Join(t.TempDir(), "portal-eDP-1.token")
	if portalCaptureForMonitor("monitor:eDP-1", &settings, missing) {
		t.Fatal("manual zoom used portal capture without a saved source")
	}
	empty := filepath.Join(t.TempDir(), "portal-eDP-1.token")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if portalCaptureForMonitor("monitor:eDP-1", &settings, empty) {
		t.Fatal("manual zoom used an empty portal token")
	}
	token := filepath.Join(t.TempDir(), "portal-eDP-1.token")
	if err := os.WriteFile(token, []byte("saved-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !portalCaptureForMonitor("monitor:eDP-1", &settings, token) {
		t.Fatal("manual zoom did not use the saved portal source")
	}
	if portalCaptureForMonitor("region:100x100+0+0", &settings, token) {
		t.Fatal("a region take used portal capture")
	}
	settings.ManualZoom = false
	if portalCaptureForMonitor("monitor:eDP-1", &settings, token) {
		t.Fatal("portal capture was used with manual zoom off")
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
