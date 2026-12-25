package history

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/platform"
)

func TestTrashMissingTakeRemovesItsPreviews(t *testing.T) {
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	if err := os.MkdirAll(videos, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})

	file := filepath.Join(videos, "reel-1.mp4")
	cached := paths.PreviewPath(file)
	oldCache := paths.CachePreviewPath(file)
	legacy := platform.LegacyPreviewPath(file)
	for _, path := range []string{cached, oldCache, legacy} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("jpg"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := New(paths).Trash(file); err != nil {
		t.Fatalf("a missing take should still be removable: %v", err)
	}
	for _, path := range []string{cached, oldCache, legacy} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("preview %q still exists: %v", path, err)
		}
	}
}

func TestTrashMissingPathOutsideRecordingsIsRefused(t *testing.T) {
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

	outside := filepath.Join(elsewhere, "missing.mp4")
	legacy := platform.LegacyPreviewPath(outside)
	if err := os.WriteFile(legacy, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := New(paths).Trash(outside); err == nil {
		t.Fatal("a missing path outside recordings should be refused")
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("refused trash removed the preview: %v", err)
	}
}

func TestTrashRefusesAnOpenBundle(t *testing.T) {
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
	if _, err := app.Trash(dir); err == nil {
		t.Fatal("trash accepted a bundle open in the editor")
	}
	if !platform.PathExists(dir) {
		t.Fatal("trash removed an open bundle")
	}
	release()
	if _, err := app.Trash(dir); err != nil {
		t.Fatalf("trash failed after the editor closed: %v", err)
	}
	if platform.PathExists(dir) {
		t.Fatal("bundle still exists after trash")
	}
}

func TestTrashLeavesAnOutsideRenderedVideoAlone(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no gio: remove instead of trashing, so the test is hermetic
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
	outside := filepath.Join(root, "unrelated.mp4")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := bundle.WriteRender(dir, outside); err != nil {
		t.Fatal(err)
	}

	if _, err := New(paths).Trash(dir); err != nil {
		t.Fatalf("trash failed: %v", err)
	}
	if platform.PathExists(dir) {
		t.Fatal("the bundle survived trash")
	}
	if body, err := os.ReadFile(outside); err != nil || string(body) != "keep" {
		t.Fatalf("outside file changed: %q, %v", body, err)
	}
}

func TestTrashRemovesTheRenderedVideoForABundle(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no gio: remove instead of trashing, so the test is hermetic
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
	rendered := filepath.Join(videos, "take.mp4")
	if err := os.WriteFile(rendered, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := bundle.WriteRender(dir, rendered); err != nil {
		t.Fatal(err)
	}

	app := New(paths)
	if _, err := app.Trash(dir); err != nil {
		t.Fatalf("trash failed: %v", err)
	}
	if platform.PathExists(dir) {
		t.Fatal("the bundle survived trash")
	}
	if platform.PathExists(rendered) {
		t.Fatal("the rendered video survived trash")
	}
}

func TestTrashRefusesABundleOpenInAReader(t *testing.T) {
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
	reader, err := bundle.LockShared(dir)
	if err != nil {
		t.Fatal(err)
	}
	app := New(paths)
	if _, err := app.Trash(dir); err == nil {
		t.Fatal("trash accepted a bundle a live reader still has locked")
	}
	if !platform.PathExists(dir) {
		t.Fatal("the bundle was removed while a reader held it")
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Trash(dir); err != nil {
		t.Fatalf("trash failed after the reader closed: %v", err)
	}
	if platform.PathExists(dir) {
		t.Fatal("bundle still exists after trash")
	}
}

func TestTrashRemovesASubfolderBundlesSiblingRender(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	subDir := filepath.Join(videos, "demo")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	writeTestSettings(t, paths, map[string]any{"outputDir": videos})
	dir := filepath.Join(subDir, "take.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "screen.mp4"), []byte("take"), 0o600); err != nil {
		t.Fatal(err)
	}
	rendered := filepath.Join(subDir, "take.mp4")
	if err := os.WriteFile(rendered, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := bundle.WriteRender(dir, rendered); err != nil {
		t.Fatal(err)
	}
	if _, err := New(paths).Trash(dir); err != nil {
		t.Fatalf("trash failed: %v", err)
	}
	if platform.PathExists(dir) {
		t.Fatal("the subfolder bundle survived trash")
	}
	if platform.PathExists(rendered) {
		t.Fatal("the subfolder bundle's render survived trash")
	}
}
