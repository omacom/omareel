package process

import (
	"errors"
	"testing"
)

func TestParsePluginNamesKeepsTheLegacyPluginDistinct(t *testing.T) {
	names := parsePluginNames(`[{"name":"omareel-capture-exclude"},{"name":"other"}]`)
	if names[CapturePluginName] {
		t.Error("the legacy omareel plugin was mistaken for the Reel plugin")
	}
	if !names[legacyCapturePluginName] {
		t.Error("the legacy plugin was not recognised")
	}
	names = parsePluginNames(`[{"name":"reel-capture-exclude"}]`)
	if !names[CapturePluginName] || names[legacyCapturePluginName] {
		t.Errorf("Reel plugin names = %v", names)
	}
	if parsePluginNames("text output") != nil {
		t.Error("non-JSON plugin list was accepted")
	}
}

func TestCapturePluginLoadFailureKeepsHyprctlReply(t *testing.T) {
	loadErr := errors.New("hyprctl: exit status 1: plugin rejected")
	cases := []struct {
		name   string
		output string
		err    error
		loaded bool
		want   string
	}{
		{"command error", "", loadErr, false, loadErr.Error()},
		{"refusal output", "Cannot load plugin: commit mismatch", nil, false, "Cannot load plugin: commit mismatch"},
		{"ok but not listed", "ok", nil, false, "Hyprland did not list the plugin after loading it"},
		{"no output", "  ", nil, false, "hyprctl plugin load returned no confirmation"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := capturePluginLoadFailure(test.output, test.err, test.loaded); got != test.want {
				t.Errorf("capturePluginLoadFailure() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseCapturePluginStatusCursorExclusion(t *testing.T) {
	cases := []struct {
		name           string
		raw            string
		ok             bool
		unzoomed       bool
		excludesCursor bool
	}{
		{"new 0.57 build", `{"unzoomed_capture":true,"cursor_exclusion":true}`, true, true, true},
		{"new 0.56 build", `{"unzoomed_capture":false,"cursor_exclusion":false}`, true, false, false},
		{"explicit overrides legacy", `{"unzoomed_capture":true,"cursor_exclusion":false}`, true, true, false},
		{"explicit enables cursor exclusion", `{"unzoomed_capture":false,"cursor_exclusion":true}`, true, false, true},
		{"legacy 0.57 reply", `{"unzoomed_capture":true}`, true, true, true},
		{"legacy 0.56 reply", `{"unzoomed_capture":false}`, true, false, false},
		{"missing field", `{}`, true, false, false},
		{"invalid json", `not json`, false, false, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			status, ok := parseCapturePluginStatus(test.raw)
			if ok != test.ok {
				t.Fatalf("ok = %t, want %t", ok, test.ok)
			}
			if !ok {
				return
			}
			if status.UnzoomedCapture != test.unzoomed {
				t.Errorf("unzoomed = %t, want %t", status.UnzoomedCapture, test.unzoomed)
			}
			if got := status.excludesCursor(); got != test.excludesCursor {
				t.Errorf("excludesCursor = %t, want %t", got, test.excludesCursor)
			}
		})
	}
}

func TestParseCursorVisibilityKeepsSurfaceSeparate(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		ok      bool
		visible bool
		surface bool
		known   bool
	}{
		{"new reply visible surface", `{"version":2,"visible":true,"surface":true}`, true, true, true, true},
		{"recorder hidden surface", `{"version":2,"visible":false,"surface":true}`, true, false, true, true},
		{"game hidden pointer", `{"version":2,"visible":false,"surface":false}`, true, false, false, true},
		{"older reply without surface", `{"version":2,"visible":false}`, true, false, false, false},
		{"older reply visible", `{"version":2,"visible":true}`, true, true, false, false},
		{"old version", `{"version":1,"visible":true,"surface":true}`, false, false, false, false},
		{"missing visible", `{"version":2,"surface":true}`, false, false, false, false},
		{"invalid json", `not json`, false, false, false, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, ok := parseCursorVisibility(test.raw)
			if ok != test.ok {
				t.Fatalf("ok = %t, want %t", ok, test.ok)
			}
			if !ok {
				return
			}
			if got.Visible != test.visible || got.Surface != test.surface || got.SurfaceKnown != test.known {
				t.Errorf("status = %+v, want visible=%t surface=%t known=%t", got, test.visible, test.surface, test.known)
			}
		})
	}
}

func TestParseCursorVisibleReadsTheVersionedPluginReply(t *testing.T) {
	visible, ok := parseCursorVisible(`{"version":2,"visible":true}`)
	if !ok || !visible {
		t.Errorf("visible reply = (%t, %t), want (true, true)", visible, ok)
	}
	visible, ok = parseCursorVisible(`{"version":2,"visible":false}`)
	if !ok || visible {
		t.Errorf("hidden reply = (%t, %t), want (false, true)", visible, ok)
	}
	// The old reply had no version and followed Hyprland's own hide
	// conditions; ignore it so takes keep the cursor until the plugin reloads.
	for _, output := range []string{
		"",
		"{}",
		`{"visible":true}`,
		`{"visible":false}`,
		`{"version":1,"visible":true}`,
		`{"version":2}`,
		`{"version":2,"visible":null}`,
		`{"version":2,"visible":"no"}`,
		"not json",
	} {
		if _, ok := parseCursorVisible(output); ok {
			t.Errorf("parseCursorVisible(%q) accepted an invalid reply", output)
		}
	}
}
