package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

func writeTestSettings(t *testing.T, paths platform.Paths, settings map[string]any) {
	t.Helper()
	body, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Config, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRecentTakesSkipUntrimmedPartialAndQuarantined(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	for _, name := range []string{
		"reel-1.mp4",
		"reel-2-untrimmed.mp4",
		"reel-3.part.4242.mp4",
		"reel-4.capture.99.mp4",
		"reel-5.gif",
		"notes.txt",
	} {
		if err := os.WriteFile(filepath.Join(videos, name), []byte("take"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	app := New(paths)
	takes := app.recentTakes(10)
	if len(takes) != 2 {
		t.Fatalf("recent takes = %d, want 2: %+v", len(takes), takes)
	}
	seen := map[string]string{}
	for _, take := range takes {
		seen[filepath.Base(take.path)] = take.variant
	}
	if _, ok := seen["reel-1.mp4"]; !ok {
		t.Fatalf("ordinary take missing: %+v", seen)
	}
	if variant := seen["reel-5.gif"]; variant != "gif" {
		t.Fatalf("gif variant = %q, want gif", variant)
	}

	blocked := filepath.Join(videos, "reel-1.mp4")
	state.RecordQuarantine(paths, blocked, "countdown")
	if takes := app.recentTakes(10); len(takes) != 1 {
		t.Fatalf("quarantined take still listed: %+v", takes)
	}
	state.ClearQuarantine(paths, blocked)
	if takes := app.recentTakes(10); len(takes) != 2 {
		t.Fatalf("cleared quarantine did not restore the take: %+v", takes)
	}
}

func TestRecentLimitIsAppliedBeforeProbingOrPreviews(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "ffprobe.log")
	script := filepath.Join(bin, "ffprobe")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho probe >> \"$PROBE_LOG\"\nprintf '1.0\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROBE_LOG", log)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	for index := 0; index < 6; index++ {
		dir := filepath.Join(videos, fmt.Sprintf("take-%d.reel", index))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		screen := filepath.Join(dir, "screen.mp4")
		if err := os.WriteFile(screen, []byte("screen"), 0o600); err != nil {
			t.Fatal(err)
		}
		rendered := filepath.Join(videos, fmt.Sprintf("take-%d.mp4", index))
		if err := os.WriteFile(rendered, []byte("render"), 0o600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(1_700_000_000+int64(index)*60, 0)
		if err := os.Chtimes(screen, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if err := bundle.WriteRender(dir, rendered); err != nil {
			t.Fatal(err)
		}
	}

	app := New(paths)
	takes := app.recentTakes(2)
	if len(takes) != 2 {
		t.Fatalf("recentTakes(2) = %d takes, want 2", len(takes))
	}
	if filepath.Base(takes[0].path) != "take-5.reel" || filepath.Base(takes[1].path) != "take-4.reel" {
		t.Fatalf("takes = %s, %s; want newest first", filepath.Base(takes[0].path), filepath.Base(takes[1].path))
	}
	body, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	probes := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(probes) != 4 {
		t.Fatalf("ffprobe ran %d times, want 4 (two top takes and their two renders): %q", len(probes), body)
	}
}

func TestRecentJSONShape(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})
	if err := os.WriteFile(filepath.Join(videos, "reel-1.mp4"), []byte("take"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := New(paths)
	result := app.Recent(true, 10)
	document, ok := result.JSON.(map[string]any)
	if !ok {
		t.Fatalf("JSON = %#v, want object", result.JSON)
	}
	recordings, ok := document["recordings"].([]map[string]any)
	if !ok || len(recordings) != 1 {
		t.Fatalf("recordings = %#v", document["recordings"])
	}
	for _, key := range []string{"path", "preview", "duration", "size", "mtime", "variant", "exports"} {
		if _, ok := recordings[0][key]; !ok {
			t.Fatalf("recording missing %q: %#v", key, recordings[0])
		}
	}
}

func TestTakePreviewAdoptsTheOldCache(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	if err := os.MkdirAll(paths.Previews, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(videos, "reel-1.mp4")
	if err := os.WriteFile(file, []byte("take"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldCache := paths.CachePreviewPath(file)
	if err := os.MkdirAll(filepath.Dir(oldCache), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldCache, []byte("jpg"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := New(paths)
	adopted, ok := app.takePreview(file)
	if !ok {
		t.Fatal("preview was not adopted")
	}
	if adopted != paths.PreviewPath(file) {
		t.Fatalf("adopted = %q, want %q", adopted, paths.PreviewPath(file))
	}
	if _, err := os.Stat(paths.PreviewPath(file)); err != nil {
		t.Fatalf("cached preview missing: %v", err)
	}
	if _, err := os.Stat(oldCache); !os.IsNotExist(err) {
		t.Fatalf("old cache preview still exists: %v", err)
	}
}

func TestInsideDir(t *testing.T) {
	cases := []struct {
		path string
		dir  string
		want bool
	}{
		{"/videos/reel.mp4", "/videos", true},
		{"/videos", "/videos", true},
		{"/videos-old/reel.mp4", "/videos", false},
		{"/other/reel.mp4", "/videos", false},
	}
	for _, test := range cases {
		if got := platform.InsideDir(test.path, test.dir); got != test.want {
			t.Errorf("platform.InsideDir(%q, %q) = %v, want %v", test.path, test.dir, got, test.want)
		}
	}
}

func TestRecentTakesAttachTheRenderedVideoToItsBundle(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	bundleDir := filepath.Join(videos, "take.reel")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "screen.mp4"), []byte("screen"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := New(paths)

	takes := app.recentTakes(10)
	if len(takes) != 1 || takes[0].video != "" || !takes[0].bundle || len(takes[0].renders) != 0 {
		t.Fatalf("bundle before render = %+v", takes)
	}

	rendered := filepath.Join(videos, "take.mp4")
	if err := os.WriteFile(rendered, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := bundle.WriteRender(bundleDir, rendered); err != nil {
		t.Fatal(err)
	}
	gif := filepath.Join(videos, "take.gif")
	if err := os.WriteFile(gif, []byte("gif"), 0o600); err != nil {
		t.Fatal(err)
	}
	takes = app.recentTakes(10)
	if len(takes) != 1 {
		t.Fatalf("rendered bundle listed as %d top-level rows: %+v", len(takes), takes)
	}
	if takes[0].path != bundleDir || takes[0].video != "" || !takes[0].bundle {
		t.Fatalf("take = %+v, want the source bundle with its renders attached", takes[0])
	}
	if len(takes[0].renders) != 2 {
		t.Fatalf("renders = %+v, want the mp4 and gif children", takes[0].renders)
	}
	children := map[string]recentTake{}
	for _, child := range takes[0].renders {
		children[filepath.Base(child.path)] = child
		if child.bundlePath != bundleDir || child.video != child.path || child.bundle {
			t.Fatalf("child = %+v, want a rendered file linked to %s", child, bundleDir)
		}
	}
	if children["take.mp4"].path != rendered || children["take.gif"].path != gif {
		t.Fatalf("children = %+v, want take.mp4 and take.gif", children)
	}
	encoded, err := json.Marshal(app.Recent(true, 10).JSON)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"renders":[`) || !strings.Contains(string(encoded), rendered) {
		t.Fatalf("recent JSON lost the rendered children: %s", encoded)
	}

	job, err := CreateRender(paths, bundleDir, rendered, 1)
	if err != nil {
		t.Fatal(err)
	}
	takes = app.recentTakes(10)
	if len(takes) != 1 || len(takes[0].renders) != 1 || takes[0].renders[0].path != gif {
		t.Fatalf("rendering job should hide only the active output: %+v", takes)
	}
	RemoveJob(paths, job)
	if takes := app.recentTakes(10); len(takes) != 1 || len(takes[0].renders) != 2 {
		t.Fatalf("the render did not return after the render job: %+v", takes)
	}
}

func TestRecentTakesHideBundlesWhileSaving(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})
	bundleDir := filepath.Join(videos, "take.reel")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "screen.mp4"), []byte("screen"), 0o600); err != nil {
		t.Fatal(err)
	}
	job, err := CreateSave(paths, filepath.Join(bundleDir, "screen.capture.mp4"), bundleDir, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	app := New(paths)
	if takes := app.recentTakes(10); len(takes) != 0 {
		t.Fatalf("a saving bundle is still listed: %+v", takes)
	}
	RemoveJob(paths, job)
	if takes := app.recentTakes(10); len(takes) != 1 {
		t.Fatalf("the take did not return after the save job: %+v", takes)
	}
}
