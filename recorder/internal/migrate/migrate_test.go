package migrate

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/platform"
)

func testPaths(t *testing.T) (string, platform.Paths) {
	t.Helper()
	root := t.TempDir()
	paths := platform.ForTest(root)
	for _, dir := range []string{paths.Previews, paths.LegacyPreviews, paths.Saves} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root, paths
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readDocument(t *testing.T, path string) map[string]any {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.UseNumber()
	var document map[string]any
	if err := decoder.Decode(&document); err != nil {
		t.Fatal(err)
	}
	return document
}

func TestATakeMovesWithItsPreviewAndStatePaths(t *testing.T) {
	root, paths := testPaths(t)
	legacy := filepath.Join(root, "Videos", "Reel")
	current := filepath.Join(root, "Videos", "reel")

	take := filepath.Join(legacy, "reel-1.mp4")
	writeFile(t, take, "take")
	writeFile(t, filepath.Join(legacy, ".reel", "reel-1.project.json"), "{}")
	preview := paths.PreviewPath(take)
	writeFile(t, preview, "jpg")
	cachePreview := paths.CachePreviewPath(take)
	writeFile(t, cachePreview, "cache-jpg")
	canonical, ok := canonicalize(take)
	if !ok {
		t.Fatal("cannot canonicalize the take")
	}

	writeFile(t, paths.State, `{"status":"idle","file":`+quote(take)+`,"pendingCapture":`+quote(filepath.Join(legacy, "reel-missing.mp4"))+`}`)
	writeFile(t, paths.Last, `{"path":`+quote(take)+`,"preview":`+quote(preview)+`}`)
	writeFile(t, paths.Pending, `{"version":1,"captures":[{"path":`+quote(canonical)+`,"reason":"countdown"}]}`)
	writeFile(t, paths.Config, `{"outputDir":`+quote(legacy)+`,"fps":60}`)

	migrate(paths, legacy, current, legacy)

	if isDir(legacy) {
		t.Fatal("the old folder still exists")
	}
	if !platform.IsRegularFile(filepath.Join(current, "reel-1.mp4")) {
		t.Fatal("the take did not move")
	}
	if !platform.IsRegularFile(filepath.Join(current, ".reel", "reel-1.project.json")) {
		t.Fatal("the sidecar did not move")
	}
	movedTake := filepath.Join(current, "reel-1.mp4")
	movedPreview := paths.PreviewPath(movedTake)
	if !platform.IsRegularFile(movedPreview) {
		t.Fatal("the preview did not move to the new key")
	}
	if platform.IsRegularFile(preview) {
		t.Fatal("the old preview key still exists")
	}
	movedCache := paths.CachePreviewPath(movedTake)
	if !platform.IsRegularFile(movedCache) {
		t.Fatal("the cache preview did not move to the new key")
	}
	if platform.IsRegularFile(cachePreview) {
		t.Fatal("the old cache preview key still exists")
	}

	takeState := readDocument(t, paths.State)
	if takeState["file"] != movedTake {
		t.Fatalf("state file = %v, want %q", takeState["file"], movedTake)
	}
	if takeState["pendingCapture"] != filepath.Join(current, "reel-missing.mp4") {
		t.Fatalf("pendingCapture = %v", takeState["pendingCapture"])
	}
	last := readDocument(t, paths.Last)
	if last["path"] != movedTake {
		t.Fatalf("last path = %v, want %q", last["path"], movedTake)
	}
	if last["preview"] != movedPreview {
		t.Fatalf("last preview = %v, want %q", last["preview"], movedPreview)
	}
	pending := readDocument(t, paths.Pending)
	captures, ok := pending["captures"].([]any)
	if !ok || len(captures) != 1 {
		t.Fatalf("captures = %#v", pending["captures"])
	}
	capture, ok := captures[0].(map[string]any)
	if !ok {
		t.Fatalf("capture = %#v", captures[0])
	}
	movedCanonical, ok := canonicalize(movedTake)
	if !ok {
		t.Fatal("cannot canonicalize the moved take")
	}
	if capture["path"] != movedCanonical {
		t.Fatalf("pending path = %v, want %q", capture["path"], movedCanonical)
	}
	settings := readDocument(t, paths.Config)
	if settings["outputDir"] != "" {
		t.Fatalf("outputDir = %v, want empty", settings["outputDir"])
	}
	if settings["fps"] != json.Number("60") {
		t.Fatalf("fps = %v, want 60", settings["fps"])
	}
}

func TestACustomFolderIsLeftAlone(t *testing.T) {
	root, paths := testPaths(t)
	legacy := filepath.Join(root, "Videos", "Reel")
	current := filepath.Join(root, "Videos", "reel")
	take := filepath.Join(legacy, "reel-1.mp4")
	writeFile(t, take, "take")
	custom := filepath.Join(root, "Elsewhere")

	migrate(paths, legacy, current, custom)

	if !platform.IsRegularFile(take) {
		t.Fatal("the custom folder's take moved")
	}
	if pathExists(current) {
		t.Fatal("the default folder was created for a custom setting")
	}
}

func TestARecordingDefersTheMove(t *testing.T) {
	root, paths := testPaths(t)
	legacy := filepath.Join(root, "Videos", "Reel")
	current := filepath.Join(root, "Videos", "reel")
	take := filepath.Join(legacy, "reel-1.mp4")
	writeFile(t, take, "take")
	writeFile(t, paths.State, `{"status":"recording"}`)

	migrate(paths, legacy, current, "")

	if !platform.IsRegularFile(take) {
		t.Fatal("the take moved during a recording")
	}
	if pathExists(current) {
		t.Fatal("the new folder was created during a recording")
	}
}

func TestARunningSaveDefersTheMove(t *testing.T) {
	root, paths := testPaths(t)
	legacy := filepath.Join(root, "Videos", "Reel")
	current := filepath.Join(root, "Videos", "reel")
	take := filepath.Join(legacy, "reel-1.mp4")
	writeFile(t, take, "take")
	writeFile(t, filepath.Join(paths.Saves, "live.json"), "{}")

	migrate(paths, legacy, current, "")

	if !platform.IsRegularFile(take) {
		t.Fatal("the take moved during a save")
	}
	if pathExists(current) {
		t.Fatal("the new folder was created during a save")
	}
}

func TestAnExistingFolderMergesWithoutOverwriting(t *testing.T) {
	root, paths := testPaths(t)
	legacy := filepath.Join(root, "Videos", "Reel")
	current := filepath.Join(root, "Videos", "reel")
	writeFile(t, filepath.Join(legacy, "one.mp4"), "old-one")
	writeFile(t, filepath.Join(legacy, "dup.mp4"), "old-dup")
	writeFile(t, filepath.Join(current, "two.mp4"), "new-two")
	writeFile(t, filepath.Join(current, "dup.mp4"), "new-dup")

	migrate(paths, legacy, current, "")

	if body, err := os.ReadFile(filepath.Join(current, "one.mp4")); err != nil || string(body) != "old-one" {
		t.Fatalf("one.mp4 = %q, %v", body, err)
	}
	if body, err := os.ReadFile(filepath.Join(current, "two.mp4")); err != nil || string(body) != "new-two" {
		t.Fatalf("two.mp4 = %q, %v", body, err)
	}
	if body, err := os.ReadFile(filepath.Join(current, "dup.mp4")); err != nil || string(body) != "new-dup" {
		t.Fatalf("dup.mp4 = %q, %v", body, err)
	}
	if body, err := os.ReadFile(filepath.Join(legacy, "dup.mp4")); err != nil || string(body) != "old-dup" {
		t.Fatalf("legacy dup.mp4 = %q, %v", body, err)
	}
	if platform.IsRegularFile(filepath.Join(legacy, "one.mp4")) {
		t.Fatal("a merged take stayed in the old folder")
	}
}

func TestACollidingBundleIsLeftWholeInTheOldFolder(t *testing.T) {
	root, paths := testPaths(t)
	legacy := filepath.Join(root, "Videos", "Reel")
	current := filepath.Join(root, "Videos", "reel")
	oldBundle := filepath.Join(legacy, "Take.reel")
	newBundle := filepath.Join(current, "Take.reel")
	writeFile(t, filepath.Join(oldBundle, "screen.mp4"), "old-screen")
	writeFile(t, filepath.Join(oldBundle, "project.json"), `{"name":"old-project"}`)
	writeFile(t, filepath.Join(oldBundle, "camera.mp4"), "old-camera")
	writeFile(t, filepath.Join(legacy, "Unique.reel", "screen.mp4"), "unique-screen")
	writeFile(t, filepath.Join(newBundle, "screen.mp4"), "new-screen")
	writeFile(t, filepath.Join(newBundle, "project.json"), `{"name":"new-project"}`)

	migrate(paths, legacy, current, "")

	if body, err := os.ReadFile(filepath.Join(newBundle, "screen.mp4")); err != nil || string(body) != "new-screen" {
		t.Fatalf("new screen.mp4 = %q, %v; want new-screen", body, err)
	}
	if body, err := os.ReadFile(filepath.Join(newBundle, "project.json")); err != nil || string(body) != `{"name":"new-project"}` {
		t.Fatalf("new project.json = %q, %v; want new-project", body, err)
	}
	if platform.PathExists(filepath.Join(newBundle, "camera.mp4")) {
		t.Fatal("the old camera track was merged into the colliding bundle")
	}
	for name, want := range map[string]string{
		"screen.mp4":   "old-screen",
		"project.json": `{"name":"old-project"}`,
		"camera.mp4":   "old-camera",
	} {
		if body, err := os.ReadFile(filepath.Join(oldBundle, name)); err != nil || string(body) != want {
			t.Fatalf("old bundle %s = %q, %v; want %q", name, body, err, want)
		}
	}
	if body, err := os.ReadFile(filepath.Join(current, "Unique.reel", "screen.mp4")); err != nil || string(body) != "unique-screen" {
		t.Fatalf("non-colliding bundle did not move: %q, %v", body, err)
	}
}

func TestOmareelAndOmarecordFoldersMergeIntoTheCurrentFolder(t *testing.T) {
	root, paths := testPaths(t)
	t.Setenv("XDG_VIDEOS_DIR", filepath.Join(root, "Videos"))
	current := platform.DefaultOutputDir()
	omareel := filepath.Join(root, "Videos", "omareel")
	omarecord := filepath.Join(root, "Videos", "omarecord")
	writeFile(t, filepath.Join(omareel, "Old.omareel", "screen.mp4"), "screen")
	writeFile(t, filepath.Join(omarecord, "Older.omarecord", "screen.mp4"), "screen2")

	OutputFolder(paths)

	if !platform.IsRegularFile(filepath.Join(current, "Old.omareel", "screen.mp4")) {
		t.Fatal("omareel bundle did not move into the current folder")
	}
	if !platform.IsRegularFile(filepath.Join(current, "Older.omarecord", "screen.mp4")) {
		t.Fatal("omarecord bundle did not move into the current folder")
	}
	if pathExists(omareel) || pathExists(omarecord) {
		t.Fatal("a legacy recordings folder still exists")
	}
}

func TestClearingALegacyOutputDirPersistsWithoutACurrentFile(t *testing.T) {
	root, paths := testPaths(t)
	t.Setenv("XDG_VIDEOS_DIR", filepath.Join(root, "Videos"))
	current := platform.DefaultOutputDir()
	legacy := platform.LegacyOmareelOutputDir()
	writeFile(t, filepath.Join(legacy, "Old.omareel", "screen.mp4"), "screen")
	settings := filepath.Join(root, "omareel", "settings.json")
	writeFile(t, settings, `{"systemAudio":true,"outputDir":`+quote(legacy)+`}`)

	OutputFolder(paths)

	if !platform.IsRegularFile(filepath.Join(current, "Old.omareel", "screen.mp4")) {
		t.Fatal("legacy bundle did not move into the current folder")
	}
	document := readDocument(t, paths.Config)
	if document["outputDir"] != "" {
		t.Fatalf("outputDir = %v, want empty", document["outputDir"])
	}
	if document["desktopAudio"] != true {
		t.Fatalf("desktopAudio = %v, want true from legacy settings", document["desktopAudio"])
	}
	if got := config.LoadSettings(paths).RecordingsDir(); got != current {
		t.Fatalf("recordings folder = %q, want %q", got, current)
	}
}

func quote(value string) string {
	body, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(body)
}

func TestResolveRecordingPathMapsAMigratedBundle(t *testing.T) {
	root, paths := testPaths(t)
	t.Setenv("XDG_VIDEOS_DIR", filepath.Join(root, "Videos"))
	legacyBundle := filepath.Join(platform.LegacyOmareelOutputDir(), "Take.omareel")
	writeFile(t, filepath.Join(legacyBundle, "screen.mp4"), "screen")

	OutputFolder(paths)

	movedBundle := filepath.Join(platform.DefaultOutputDir(), "Take.omareel")
	if got := ResolveRecordingPath(paths, legacyBundle); got != movedBundle {
		t.Fatalf("ResolveRecordingPath(%q) = %q, want %q", legacyBundle, got, movedBundle)
	}
}

func TestResolveRecordingPathMapsAHiddenTake(t *testing.T) {
	root, paths := testPaths(t)
	videos := filepath.Join(root, "Videos")
	t.Setenv("XDG_VIDEOS_DIR", videos)
	writeFile(t, paths.Config, `{"outputDir":""}`)
	legacy := filepath.Join(filepath.Dir(paths.Previews), "takes", "take.reel")
	writeFile(t, filepath.Join(legacy, "screen.mp4"), "screen")

	HiddenTakes(paths)

	moved := filepath.Join(videos, "reel", "take.reel")
	if got := ResolveRecordingPath(paths, legacy); got != moved {
		t.Fatalf("ResolveRecordingPath(%q) = %q, want %q", legacy, got, moved)
	}
}

func TestResolveRecordingPathLeavesCurrentAndMissingPathsAlone(t *testing.T) {
	root, paths := testPaths(t)
	videos := filepath.Join(root, "Videos")
	t.Setenv("XDG_VIDEOS_DIR", videos)
	current := filepath.Join(videos, "reel", "Take.omareel")
	writeFile(t, filepath.Join(current, "screen.mp4"), "screen")
	missingCurrent := filepath.Join(videos, "reel", "Missing.reel")
	missingLegacy := filepath.Join(videos, "omareel", "Gone.omareel")

	for _, path := range []string{current, missingCurrent, missingLegacy} {
		if got := ResolveRecordingPath(paths, path); got != path {
			t.Fatalf("ResolveRecordingPath(%q) = %q, want it unchanged", path, got)
		}
	}
}

func TestHiddenTakesMoveIntoRecordingsFolder(t *testing.T) {
	root, paths := testPaths(t)
	videos := filepath.Join(root, "Videos", "reel")
	legacy := filepath.Join(root, "takes")
	oldBundle := filepath.Join(legacy, "take.reel")
	writeFile(t, filepath.Join(oldBundle, "screen.mp4"), "screen")
	writeFile(t, paths.Config, `{"outputDir":`+quote(videos)+`}`)
	oldPreview := paths.PreviewPath(oldBundle)
	writeFile(t, oldPreview, "jpg")
	writeFile(t, paths.Last, `{"path":`+quote(oldBundle)+`,"preview":`+quote(oldPreview)+`}`)

	HiddenTakes(paths)

	newBundle := filepath.Join(videos, "take.reel")
	if !platform.IsRegularFile(filepath.Join(newBundle, "screen.mp4")) {
		t.Fatal("hidden take did not move into the recordings folder")
	}
	if pathExists(legacy) {
		t.Fatal("legacy hidden takes folder still exists")
	}
	newPreview := paths.PreviewPath(newBundle)
	if !platform.IsRegularFile(newPreview) || platform.IsRegularFile(oldPreview) {
		t.Fatal("preview did not move to the new path key")
	}
	last := readDocument(t, paths.Last)
	if last["path"] != newBundle || last["preview"] != newPreview {
		t.Fatalf("last record not updated: %#v", last)
	}
}
