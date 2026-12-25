package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/omacom/reel/internal/platform"
)

// RenderRecord points at a video published for a bundle. Older takes recorded
// an automatic render here; `reel play` uses it before the editor's default
// filename.
type RenderRecord struct {
	Path string `json:"path"`
	At   int64  `json:"at,omitempty"`
}

// RenderPath is the sidecar that points at a bundle's rendered video.
func RenderPath(dir string) string {
	return filepath.Join(dir, "render.json")
}

// ReadRender returns the recorded output path when the file still exists.
func ReadRender(dir string) string {
	body, err := os.ReadFile(RenderPath(dir))
	if err != nil {
		return ""
	}
	var record RenderRecord
	if json.Unmarshal(body, &record) != nil || !platform.IsRegularFile(record.Path) {
		return ""
	}
	return record.Path
}

// WriteRender records the video published for a bundle.
func WriteRender(dir, output string) error {
	body, err := json.MarshalIndent(RenderRecord{Path: output, At: platform.NowSecs()}, "", "  ")
	if err != nil {
		return err
	}
	return platform.WriteAtomic(RenderPath(dir), string(body))
}

// IsAllowedOutput reports whether path is a rendered video Reel may manage for
// a bundle: a contained export inside the bundle, a sibling beside the bundle
// (including bundles in recordings subfolders), or a top-level .mp4/.gif in
// the recordings folder named for the bundle's project. Symlinks and raw
// captures do not qualify.
func IsAllowedOutput(path, bundleDir, outputDir string) bool {
	canonical, ok := platform.CanonicalPath(path)
	if !ok {
		return false
	}
	ext := strings.ToLower(filepath.Ext(canonical))
	if ext != ".mp4" && ext != ".gif" {
		return false
	}
	base := filepath.Base(canonical)
	canonicalBundle, bundleOK := platform.CanonicalPath(bundleDir)
	if bundleOK && platform.InsideDir(canonical, canonicalBundle) {
		return filepath.Dir(canonical) == canonicalBundle && base != "screen.mp4" && base != "camera.mp4"
	}
	parent := filepath.Dir(canonical)
	bundleParent := ""
	if bundleOK {
		bundleParent = filepath.Dir(canonicalBundle)
	}
	allowedParent := false
	if outputDir == "" {
		allowedParent = bundleParent != "" && parent == bundleParent
	} else if canonicalOutput, ok := platform.CanonicalPath(outputDir); ok {
		allowedParent = parent == canonicalOutput ||
			(bundleParent != "" && parent == bundleParent && platform.InsideDir(parent, canonicalOutput))
	}
	if !allowedParent {
		return false
	}
	for _, name := range projectNames(bundleDir) {
		if strings.EqualFold(base, name+ext) {
			return true
		}
	}
	return false
}

// RenderedVideo returns a bundle's exported video when one exists: the
// recorded sidecar first, then the editor's default name in the
// output folder or beside/inside the bundle. It never returns the raw capture.
func RenderedVideo(dir, outputDir string) (string, bool) {
	videos := RenderedVideos(dir, outputDir)
	if len(videos) == 0 {
		return "", false
	}
	return videos[0], true
}

// RenderedVideos returns every rendered output that belongs to a bundle:
// the recorded sidecar, the default-named outputs beside/inside the bundle,
// and any video exported inside the bundle directory. Order keeps the legacy
// sidecar/default lookup first; history sorts the children by their own time.
func RenderedVideos(dir, outputDir string) []string {
	if !IsBundle(dir) {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(candidate string, requireAllowed bool) {
		if candidate == "" || !platform.IsRegularFile(candidate) {
			return
		}
		if requireAllowed && !IsAllowedOutput(candidate, dir, outputDir) {
			return
		}
		key := candidate
		if canonical, ok := platform.CanonicalPath(candidate); ok {
			key = canonical
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, candidate)
	}
	if rendered := ReadRender(dir); rendered != "" {
		if outputDir == "" {
			add(rendered, false)
		} else {
			add(rendered, true)
		}
	}
	for _, name := range projectNames(dir) {
		var candidates []string
		if outputDir != "" {
			candidates = append(candidates,
				filepath.Join(outputDir, name+".mp4"),
				filepath.Join(outputDir, name+".gif"))
		}
		candidates = append(candidates,
			filepath.Join(filepath.Dir(dir), name+".mp4"),
			filepath.Join(filepath.Dir(dir), name+".gif"),
			filepath.Join(dir, name+".mp4"),
			filepath.Join(dir, name+".gif"))
		for _, candidate := range candidates {
			add(candidate, true)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".mp4" && ext != ".gif" {
			continue
		}
		add(filepath.Join(dir, entry.Name()), true)
	}
	return out
}

// SavedVideo returns the file to play for a take: the rendered video when one
// exists, otherwise the bundle's raw screen.mp4. A plain file is returned as it
// is.
func SavedVideo(path, outputDir string) (string, error) {
	if !IsBundle(path) {
		if platform.IsRegularFile(path) {
			return path, nil
		}
		return "", fmt.Errorf("no video at %s", path)
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("no recording at %s", path)
	}
	if video, ok := RenderedVideo(path, outputDir); ok {
		return video, nil
	}
	screen := filepath.Join(path, "screen.mp4")
	if platform.IsRegularFile(screen) {
		return screen, nil
	}
	return "", fmt.Errorf("no saved video in %s", path)
}

// projectNames is the bundle's directory name and the project's own name, when
// they differ. Older renames could leave the two apart.
func projectNames(dir string) []string {
	names := []string{ProjectName(dir)}
	if body, err := os.ReadFile(filepath.Join(dir, "project.json")); err == nil {
		var project struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(body, &project) == nil && project.Name != "" && project.Name != names[0] {
			names = append(names, project.Name)
		}
	}
	return names
}
