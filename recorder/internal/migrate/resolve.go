package migrate

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/platform"
)

// ResolveRecordingPath maps a recording path named before a migration to where
// the migration moved it. A path that still exists, is not inside a migrated
// folder, or whose moved location is missing is returned unchanged.
func ResolveRecordingPath(paths platform.Paths, path string) string {
	if path == "" || pathExists(path) {
		return path
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	absolute = filepath.Clean(absolute)
	hidden := filepath.Join(filepath.Dir(paths.Previews), "takes")
	settings := config.LoadSettings(paths)
	folders := []struct {
		legacy  string
		current string
		hidden  bool
	}{
		{platform.LegacyOutputDir(), platform.DefaultOutputDir(), false},
		{platform.LegacyOmareelOutputDir(), platform.DefaultOutputDir(), false},
		{platform.LegacyOmarecordOutputDir(), platform.DefaultOutputDir(), false},
		{hidden, settings.RecordingsDir(), true},
	}
	for _, folder := range folders {
		if !folder.hidden && settings.OutputDir != "" &&
			platform.ExpandHome(settings.OutputDir) != folder.legacy {
			continue
		}
		relative, ok := relativeTo(absolute, folder.legacy)
		if !ok {
			continue
		}
		candidate := filepath.Join(folder.current, relative)
		if pathExists(candidate) {
			return candidate
		}
	}
	return path
}

func relativeTo(path, dir string) (string, bool) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	relative, err := filepath.Rel(filepath.Clean(absolute), path)
	if err != nil || relative == "." || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return "", false
	}
	return relative, true
}
