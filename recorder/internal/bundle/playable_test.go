package bundle

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSavedVideoPlaysARenderedTakeThenTheRawCapture(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "take.reel")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	screen := filepath.Join(dir, "screen.mp4")
	if err := os.WriteFile(screen, []byte("screen"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got, err := SavedVideo(dir, ""); err != nil || got != screen {
		t.Fatalf("SavedVideo(bundle) = %q, %v; want the raw screen", got, err)
	}

	rendered := filepath.Join(root, "take.mp4")
	if err := os.WriteFile(rendered, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := SavedVideo(dir, ""); err != nil || got != rendered {
		t.Fatalf("SavedVideo(bundle) = %q, %v; want the rendered video", got, err)
	}

	if err := os.Remove(rendered); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.json"), []byte(`{"name":"renamed-take"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(root, "renamed-take.mp4")
	if err := os.WriteFile(renamed, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := SavedVideo(dir, ""); err != nil || got != renamed {
		t.Fatalf("SavedVideo(bundle) = %q, %v; want the project's export", got, err)
	}
}

func TestSavedVideoPassesAPlainFileThrough(t *testing.T) {
	path := filepath.Join(t.TempDir(), "take.mp4")
	if err := os.WriteFile(path, []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := SavedVideo(path, ""); err != nil || got != path {
		t.Fatalf("SavedVideo(file) = %q, %v", got, err)
	}
	if _, err := SavedVideo(filepath.Join(t.TempDir(), "missing.mp4"), ""); err == nil {
		t.Fatal("SavedVideo accepted a missing file")
	}
	if _, err := SavedVideo(t.TempDir(), ""); err == nil {
		t.Fatal("SavedVideo accepted an empty directory")
	}
}

func TestRenderedVideoRejectsOutputsOutsideReelFolders(t *testing.T) {
	root := t.TempDir()
	outputDir := filepath.Join(root, "Videos")
	bundleDir := filepath.Join(outputDir, "take.reel")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(root, "outside.mp4")
	if err := os.WriteFile(external, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteRender(bundleDir, external); err != nil {
		t.Fatal(err)
	}
	if got, ok := RenderedVideo(bundleDir, outputDir); ok {
		t.Fatalf("RenderedVideo accepted an outside output: %q", got)
	}
	if IsAllowedOutput(external, bundleDir, outputDir) {
		t.Fatal("an outside file was treated as an allowed output")
	}
	rendered := filepath.Join(outputDir, "take.mp4")
	if err := os.WriteFile(rendered, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !IsAllowedOutput(rendered, bundleDir, outputDir) {
		t.Fatal("a recordings-folder output was rejected")
	}
	contained := filepath.Join(bundleDir, "take.mp4")
	if err := os.WriteFile(contained, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !IsAllowedOutput(contained, bundleDir, outputDir) {
		t.Fatal("a contained output was rejected")
	}
	raw := filepath.Join(bundleDir, "screen.mp4")
	if err := os.WriteFile(raw, []byte("screen"), 0o600); err != nil {
		t.Fatal(err)
	}
	if IsAllowedOutput(raw, bundleDir, outputDir) {
		t.Fatal("the raw capture was treated as an allowed output")
	}

	// A take recorded into a subfolder keeps its render beside its bundle.
	subDir := filepath.Join(outputDir, "demo")
	subBundle := filepath.Join(subDir, "take.reel")
	if err := os.MkdirAll(subBundle, 0o700); err != nil {
		t.Fatal(err)
	}
	subRendered := filepath.Join(subDir, "take.mp4")
	if err := os.WriteFile(subRendered, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !IsAllowedOutput(subRendered, subBundle, outputDir) {
		t.Fatal("a subfolder bundle's sibling render was rejected")
	}
	outsideSibling := filepath.Join(root, "take.mp4")
	if err := os.WriteFile(outsideSibling, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if IsAllowedOutput(outsideSibling, subBundle, outputDir) {
		t.Fatal("a sibling outside the recordings folder was accepted")
	}
}

func TestSavedVideoUsesTheRecordingsFolderAndRenderRecord(t *testing.T) {
	root := t.TempDir()
	bundleDir := filepath.Join(root, "takes", "take.reel")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundleDir, "screen.mp4"), []byte("screen"), 0o600); err != nil {
		t.Fatal(err)
	}
	outputDir := filepath.Join(root, "Videos")
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rendered := filepath.Join(outputDir, "take.mp4")
	if err := os.WriteFile(rendered, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := SavedVideo(bundleDir, outputDir); err != nil || got != rendered {
		t.Fatalf("SavedVideo with outputDir = %q, %v; want %q", got, err, rendered)
	}
	if err := os.Remove(rendered); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(outputDir, "custom.mp4")
	if err := WriteRender(bundleDir, custom); err != nil {
		t.Fatal(err)
	}
	if path := ReadRender(bundleDir); path != "" {
		t.Fatalf("ReadRender accepted a missing file: %q", path)
	}
	if err := os.WriteFile(custom, []byte("render"), 0o600); err != nil {
		t.Fatal(err)
	}
	if path := ReadRender(bundleDir); path != custom {
		t.Fatalf("ReadRender = %q, want %q", path, custom)
	}
	if got, err := SavedVideo(bundleDir, ""); err != nil || got != custom {
		t.Fatalf("SavedVideo with a render record = %q, %v; want %q", got, err, custom)
	}
}
