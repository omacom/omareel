package process

import "testing"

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

func TestParseCursorVisibleReadsThePluginReply(t *testing.T) {
	visible, ok := parseCursorVisible(`{"visible":true}`)
	if !ok || !visible {
		t.Errorf("visible reply = (%t, %t), want (true, true)", visible, ok)
	}
	visible, ok = parseCursorVisible(`{"visible":false}`)
	if !ok || visible {
		t.Errorf("hidden reply = (%t, %t), want (false, true)", visible, ok)
	}
	for _, output := range []string{"", "{}", `{"visible":null}`, `{"visible":"no"}`, "not json"} {
		if _, ok := parseCursorVisible(output); ok {
			t.Errorf("parseCursorVisible(%q) accepted an invalid reply", output)
		}
	}
}
