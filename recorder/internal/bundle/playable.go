package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/omacom/reel/internal/platform"
)

// RenderRecord is the last automatic render published beside a bundle. The
// editor can also be exported by hand, but the recorder's background render
// writes this so Enter always plays the produced video.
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

// WriteRender records the video the background render published.
func WriteRender(dir, output string) error {
	body, err := json.MarshalIndent(RenderRecord{Path: output, At: platform.NowSecs()}, "", "  ")
	if err != nil {
		return err
	}
	return platform.WriteAtomic(RenderPath(dir), string(body))
}

// RenderedVideo returns a bundle's exported video when one exists: the
// background render's sidecar first, then the editor's default name in the
// output folder or beside/inside the bundle. It never returns the raw capture.
func RenderedVideo(dir, outputDir string) (string, bool) {
	if !IsBundle(dir) {
		return "", false
	}
	if rendered := ReadRender(dir); rendered != "" {
		return rendered, true
	}
	for _, name := range projectNames(dir) {
		candidates := []string{
			filepath.Join(outputDir, name+".mp4"),
			filepath.Join(outputDir, name+".gif"),
			filepath.Join(filepath.Dir(dir), name+".mp4"),
			filepath.Join(filepath.Dir(dir), name+".gif"),
			filepath.Join(dir, name+".mp4"),
			filepath.Join(dir, name+".gif"),
		}
		for _, candidate := range candidates {
			if outputDir == "" && (candidate == filepath.Join(outputDir, name+".mp4") || candidate == filepath.Join(outputDir, name+".gif")) {
				continue
			}
			if platform.IsRegularFile(candidate) {
				return candidate, true
			}
		}
	}
	return "", false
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
