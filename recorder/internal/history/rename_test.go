package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/project"
	"golang.org/x/sys/unix"
)

func TestRenameDestinationKeepsTheExtension(t *testing.T) {
	file := "/videos/reel-1.mp4"
	cases := []struct {
		name string
		want string
	}{
		{"demo", "/videos/demo.mp4"},
		{"demo.mp4", "/videos/demo.mp4"},
		{"demo.MP4", "/videos/demo.mp4"},
	}
	for _, test := range cases {
		got, err := renameDestination(file, test.name)
		if err != nil {
			t.Fatalf("renameDestination(%q) error: %v", test.name, err)
		}
		if got != test.want {
			t.Errorf("renameDestination(%q) = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestRenameDestinationRejectsUnsafeNames(t *testing.T) {
	file := "/videos/reel-1.mp4"
	for _, name := range []string{"", "../x", ".hidden", "x-untrimmed", "x.capture", "x.part.2"} {
		if _, err := renameDestination(file, name); err == nil {
			t.Errorf("renameDestination(%q) should fail", name)
		}
	}
}

func TestRenameMovesThePreviewAndSidecars(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	oldFile := filepath.Join(videos, "reel-1.mp4")
	if err := os.WriteFile(oldFile, []byte("take"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.Previews, 0o755); err != nil {
		t.Fatal(err)
	}
	oldPreview := paths.PreviewPath(oldFile)
	if err := os.WriteFile(oldPreview, []byte("jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(withZoomExtension(oldFile), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(videos, "reel-1-processed.mp4"), []byte("processed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(platform.TelemetryPath(oldFile)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(platform.TelemetryPath(oldFile), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecar := project.ForTake(oldFile, 1920, 1080, 60, 2)
	if err := project.SaveProject(project.ProjectPath(oldFile), sidecar); err != nil {
		t.Fatal(err)
	}
	lastBody, err := json.Marshal(map[string]any{
		"path":    oldFile,
		"preview": oldPreview,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Last, lastBody, 0o644); err != nil {
		t.Fatal(err)
	}

	app := New(paths)
	if _, err := app.Rename(oldFile, "demo-take"); err != nil {
		t.Fatalf("rename failed: %v", err)
	}

	newFile := filepath.Join(videos, "demo-take.mp4")
	if !platform.IsRegularFile(newFile) {
		t.Fatal("renamed take missing")
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatal("old take still exists")
	}
	if !platform.IsRegularFile(paths.PreviewPath(newFile)) {
		t.Fatal("renamed preview missing")
	}
	if _, err := os.Stat(oldPreview); !os.IsNotExist(err) {
		t.Fatal("old preview still exists")
	}
	if !platform.IsRegularFile(platform.TelemetryPath(newFile)) || platform.PathExists(platform.TelemetryPath(oldFile)) {
		t.Fatal("telemetry did not move")
	}
	if !platform.IsRegularFile(withZoomExtension(newFile)) {
		t.Fatal("zoom sidecar did not move")
	}
	if !platform.IsRegularFile(filepath.Join(videos, "demo-take-processed.mp4")) {
		t.Fatal("processed sidecar did not move")
	}
	moved, err := project.LoadProject(project.ProjectPath(newFile))
	if err != nil {
		t.Fatal(err)
	}
	if moved.Take != "../demo-take.mp4" {
		t.Fatalf("project take = %q", moved.Take)
	}
	if moved.Telemetry != "demo-take.telemetry.jsonl" {
		t.Fatalf("project telemetry = %q", moved.Telemetry)
	}
	if platform.PathExists(project.ProjectPath(oldFile)) {
		t.Fatal("old project sidecar still exists")
	}

	var last map[string]any
	text, err := os.ReadFile(paths.Last)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(text, &last); err != nil {
		t.Fatal(err)
	}
	if last["path"] != newFile {
		t.Fatalf("last path = %#v, want %q", last["path"], newFile)
	}
	if last["preview"] != paths.PreviewPath(newFile) {
		t.Fatalf("last preview = %#v, want %q", last["preview"], paths.PreviewPath(newFile))
	}
}

func TestRenameRefusesAnExistingTake(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})
	oldFile := filepath.Join(videos, "reel-1.mp4")
	taken := filepath.Join(videos, "taken.mp4")
	if err := os.WriteFile(oldFile, []byte("take"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(taken, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := New(paths).Rename(oldFile, "taken"); err == nil {
		t.Fatal("rename onto an existing take should fail")
	}
	if !platform.IsRegularFile(oldFile) {
		t.Fatal("refused rename moved the take")
	}
	if body, _ := os.ReadFile(taken); string(body) != "other" {
		t.Fatal("refused rename changed the existing take")
	}
}

func TestRenameRefusesAFileOutsideRecordings(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	elsewhere := filepath.Join(root, "elsewhere")
	for _, dir := range []string{videos, elsewhere} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})
	outside := filepath.Join(elsewhere, "reel-1.mp4")
	if err := os.WriteFile(outside, []byte("take"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := New(paths).Rename(outside, "demo"); err == nil {
		t.Fatal("rename outside recordings should fail")
	}
	if !platform.IsRegularFile(outside) {
		t.Fatal("refused rename moved the outside file")
	}
}

func TestRenameKeepsTheBundleProjectNameInStep(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	dir := filepath.Join(videos, "reel-1.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "screen.mp4"), []byte("take"), 0o600); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(dir, "project.json")
	body := `{"version":1,"name":"reel-1","cursor":{"size":1.5},"zooms":[]}`
	if err := os.WriteFile(projectPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	app := New(paths)
	if _, err := app.Rename(dir, "Demo"); err != nil {
		t.Fatalf("rename failed: %v", err)
	}

	text, err := os.ReadFile(filepath.Join(videos, "Demo.reel", "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(text, &document); err != nil {
		t.Fatal(err)
	}
	if document["name"] != "Demo" {
		t.Fatalf("project name = %#v, want Demo", document["name"])
	}
	if _, ok := document["cursor"]; !ok {
		t.Error("rename dropped an editor-owned project key")
	}
}

func TestRenameLeavesABundleWithoutAProjectAlone(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	dir := filepath.Join(videos, "reel-1.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "screen.mp4"), []byte("take"), 0o600); err != nil {
		t.Fatal(err)
	}

	app := New(paths)
	if _, err := app.Rename(dir, "Demo"); err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	if platform.PathExists(filepath.Join(videos, "Demo.reel", "project.json")) {
		t.Fatal("rename invented a project.json")
	}
}

// holdBundleLock takes the editor's open lock, as a running Reel window does.
func holdBundleLock(t *testing.T, dir string) func() {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(dir, bundle.OpenLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	return func() {
		_ = unix.Flock(int(file.Fd()), unix.LOCK_UN)
		_ = file.Close()
	}
}

func TestRenameRefusesAnOpenBundle(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	dir := filepath.Join(videos, "reel-1.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "screen.mp4"), []byte("take"), 0o600); err != nil {
		t.Fatal(err)
	}
	release := holdBundleLock(t, dir)
	app := New(paths)
	if _, err := app.Rename(dir, "Demo"); err == nil {
		t.Fatal("rename accepted a bundle open in the editor")
	}
	release()
	if _, err := app.Rename(dir, "Demo"); err != nil {
		t.Fatalf("rename failed after the editor closed: %v", err)
	}
}

func TestRenameMovesTheRenderedVideoWithTheBundle(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	dir := filepath.Join(videos, "take.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "screen.mp4"), []byte("take"), 0o600); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(dir, "project.json")
	if err := os.WriteFile(projectPath, []byte(`{"version":1,"name":"take"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rendered := filepath.Join(videos, "take.mp4")
	if err := os.WriteFile(rendered, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := bundle.WriteRender(dir, rendered); err != nil {
		t.Fatal(err)
	}

	app := New(paths)
	if _, err := app.Rename(dir, "Demo"); err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	newDir := filepath.Join(videos, "Demo.reel")
	newVideo := filepath.Join(videos, "Demo.mp4")
	if !platform.IsRegularFile(newVideo) {
		t.Fatal("renamed video missing")
	}
	if path := bundle.ReadRender(newDir); path != newVideo {
		t.Fatalf("render record = %q, want %q", path, newVideo)
	}
	body, err := os.ReadFile(filepath.Join(newDir, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"name": "Demo"`) {
		t.Fatalf("project name not renamed: %s", body)
	}
}
