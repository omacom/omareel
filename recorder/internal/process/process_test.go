package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omacom/reel/internal/platform"
)

func TestHyprlandCursorVisibleInvertsInvisibleOption(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		visible bool
		ok      bool
	}{
		{"visible cursor", `{"option":"cursor:invisible","bool":false,"set":false}`, true, true},
		{"hidden cursor", `{"option":"cursor:invisible","bool":true,"set":false}`, false, true},
		{"missing bool", `{"option":"cursor:invisible"}`, false, false},
		{"null bool", `{"option":"cursor:invisible","bool":null}`, false, false},
		{"invalid json", `not json`, false, false},
	}
	for _, test := range cases {
		visible, ok := cursorVisibleFromHyprOption(test.text)
		if visible != test.visible || ok != test.ok {
			t.Errorf("%s: cursorVisibleFromHyprOption = (%t, %t), want (%t, %t)",
				test.name, visible, ok, test.visible, test.ok)
		}
	}
}

func TestHideHyprlandCursorHidesWhenOptionIsVisible(t *testing.T) {
	paths, logPath := fakeHyprctl(t, "false")
	if !HideHyprlandCursor(paths) {
		t.Fatal("HideHyprlandCursor returned false")
	}
	if !platform.PathExists(CursorInvisibleMarker(paths)) {
		t.Fatal("HideHyprlandCursor did not write the restore marker")
	}
	calls := readFakeHyprctlLog(t, logPath)
	if !strings.Contains(calls, "eval hl.config({ cursor = { invisible = true } })") {
		t.Fatalf("hyprctl calls = %q, want cursor hidden through eval", calls)
	}
	if strings.Contains(calls, "keyword cursor:invisible") {
		t.Fatalf("accepted eval still tried the keyword fallback: %q", calls)
	}
}

func TestHideHyprlandCursorFallsBackWhenEvalIsRefused(t *testing.T) {
	paths, logPath := fakeHyprctl(t, "false")
	t.Setenv("REEL_HYPRCTL_EVAL_REFUSED", "1")
	if !HideHyprlandCursor(paths) {
		t.Fatal("HideHyprlandCursor returned false after a keyword fallback")
	}
	if !platform.PathExists(CursorInvisibleMarker(paths)) {
		t.Fatal("keyword fallback did not write the restore marker")
	}
	calls := readFakeHyprctlLog(t, logPath)
	for _, want := range []string{
		"eval hl.config({ cursor = { invisible = true } })",
		"keyword cursor:invisible 1",
	} {
		if !strings.Contains(calls, want) {
			t.Fatalf("hyprctl calls = %q, missing %q", calls, want)
		}
	}
}

func TestHideHyprlandCursorReportsRefusedKeyword(t *testing.T) {
	paths, _ := fakeHyprctl(t, "false")
	t.Setenv("REEL_HYPRCTL_EVAL_REFUSED", "1")
	t.Setenv("REEL_HYPRCTL_KEYWORD_REFUSED", "1")
	if HideHyprlandCursor(paths) {
		t.Fatal("HideHyprlandCursor reported success when both commands were refused")
	}
	if platform.PathExists(CursorInvisibleMarker(paths)) {
		t.Fatal("a refused cursor hide left its restore marker")
	}
}

func TestSetHyprlandCursorModeFallsBackWhenEvalIsRefused(t *testing.T) {
	_, logPath := fakeHyprctl(t, "false")
	t.Setenv("REEL_HYPRCTL_EVAL_REFUSED", "1")
	if !SetHyprlandCursorMode(0) {
		t.Fatal("SetHyprlandCursorMode returned false after a keyword fallback")
	}
	calls := readFakeHyprctlLog(t, logPath)
	if !strings.Contains(calls, "keyword cursor:no_hardware_cursors 0") {
		t.Fatalf("hyprctl calls = %q, want the cursor mode keyword", calls)
	}
}

func TestHideHyprlandCursorKeepsAlreadyHiddenCursor(t *testing.T) {
	paths, logPath := fakeHyprctl(t, "true")
	if !HideHyprlandCursor(paths) {
		t.Fatal("HideHyprlandCursor returned false for an already hidden cursor")
	}
	if platform.PathExists(CursorInvisibleMarker(paths)) {
		t.Fatal("already hidden cursor wrote a restore marker")
	}
	if calls := readFakeHyprctlLog(t, logPath); strings.Contains(calls, "eval ") {
		t.Fatalf("already hidden cursor called eval: %q", calls)
	}
}

func fakeHyprctl(t *testing.T, invisible string) (platform.Paths, string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "hyprctl.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$REEL_HYPRCTL_LOG"
if [ "$1" = "getoption" ]; then
  if [ "$2" = "cursor:no_hardware_cursors" ]; then
    printf '{"option":"cursor:no_hardware_cursors","int":%s,"set":true}\n' "${REEL_HYPRCTL_CURSOR_MODE:-0}"
  else
    printf '{"option":"cursor:invisible","bool":%s,"set":false}\n' "$REEL_HYPRCTL_INVISIBLE"
  fi
  exit 0
fi
if [ "$1" = "eval" ] && [ "$REEL_HYPRCTL_EVAL_REFUSED" = "1" ]; then
  printf 'eval is only supported with the lua config manager\n'
  exit 0
fi
if [ "$1" = "keyword" ] && [ "$REEL_HYPRCTL_KEYWORD_REFUSED" = "1" ]; then
  printf 'error: refused\n'
  exit 0
fi
printf 'ok\n'
exit 0
`
	path := filepath.Join(bin, "hyprctl")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test-instance")
	t.Setenv("REEL_HYPRCTL_LOG", logPath)
	t.Setenv("REEL_HYPRCTL_INVISIBLE", invisible)
	paths := platform.ForTest(root)
	if err := os.MkdirAll(paths.Runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	return paths, logPath
}

func readFakeHyprctlLog(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
