package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/project"
	"github.com/omacom/reel/internal/state"
)

// Rename renames a finished take and keeps its preview, telemetry, project,
// zoom, and rendered artifacts under the new name.
func (s *Service) Rename(file, name string) (platform.Result, error) {
	isBundle := bundle.IsBundle(file)
	if !isBundle && !platform.IsRegularFile(file) {
		return platform.Result{}, errors.New("Usage: reel rename <recording> <name>")
	}
	dir := s.outputDir()
	realDir, ok := platform.CanonicalPath(dir)
	if !ok {
		realDir = dir
	}
	realFile, ok := platform.CanonicalPath(file)
	if !ok {
		return platform.Result{}, fmt.Errorf("cannot rename %s", file)
	}
	if !platform.InsideDir(realFile, realDir) {
		return platform.Result{}, errors.New("Refusing to rename a file outside the recordings folder.")
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(file), "."))
	if !isBundle && ext != "mp4" && ext != "mkv" {
		return platform.Result{}, errors.New("Only finished takes can be renamed.")
	}
	if platform.IsUntrimmed(file) || platform.IsPartial(file) {
		return platform.Result{}, errors.New("That take is still being saved.")
	}

	active := false
	if state, ok := state.LoadState(s.paths); ok &&
		(state.File == file || state.Output == file || (state.File != "" && filepath.Dir(state.File) == file)) {
		active = true
	}
	if active {
		return platform.Result{}, errors.New("Stop the current take before renaming it.")
	}

	var heldLock *bundle.OpenLock
	if isBundle {
		lock, lockErr := bundle.LockExclusive(file)
		if lockErr != nil {
			if errors.Is(lockErr, bundle.ErrBundleBusy) {
				return platform.Result{}, errors.New("That take is open in the Reel editor or being rendered. Close it before renaming.")
			}
			return platform.Result{}, lockErr
		}
		heldLock = lock
		defer heldLock.Close()
	}
	target, err := renameDestination(file, name)
	if err != nil {
		return platform.Result{}, err
	}
	if target == file {
		return platform.Result{}, nil
	}
	if platform.PathExists(target) {
		return platform.Result{}, fmt.Errorf("A take named %s already exists.", filepath.Base(target))
	}
	videoMoves := []bundleVideoMove{}
	if isBundle {
		videoMoves = s.planBundleVideoMoves(file, target)
		for _, move := range videoMoves {
			if move.move && platform.PathExists(move.to) {
				return platform.Result{}, fmt.Errorf("A video named %s already exists.", filepath.Base(move.to))
			}
		}
	}

	if err := platform.RenameNoReplace(file, target); err != nil {
		return platform.Result{}, fmt.Errorf("cannot rename %s to %s", file, target)
	}
	if isBundle {
		moved := make([]bundleVideoMove, 0, len(videoMoves))
		for _, move := range videoMoves {
			if !move.move {
				continue
			}
			if err := platform.RenameNoReplace(move.from, move.to); err != nil {
				for i := len(moved) - 1; i >= 0; i-- {
					_ = platform.RenameNoReplace(moved[i].to, moved[i].from)
				}
				_ = platform.RenameNoReplace(target, file)
				return platform.Result{}, fmt.Errorf("cannot rename %s to %s", move.from, move.to)
			}
			moved = append(moved, move)
		}
		if len(videoMoves) > 0 {
			if err := bundle.WriteRender(target, videoMoves[0].to); err != nil {
				s.logf("rename: cannot update %s: %v", bundle.RenderPath(target), err)
			}
		}
		s.renameBundleProject(target)
		s.renameMovePreview(file, target)
	} else {
		s.renameSidecars(file, target)
	}
	s.updateLastAfterRename(file, target)
	s.logf("rename: %s -> %s", file, target)
	return platform.Result{}, nil
}

// renameDestination is the name a rename should publish, keeping the recording
// extension. The panel pre-fills the stem, but accepting the extension again is
// harmless.
func renameDestination(file, raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || name == "." || name == ".." {
		return "", errors.New("Enter a name for the take.")
	}
	for _, ch := range name {
		if unicode.IsControl(ch) || ch == '/' || ch == '\\' {
			return "", errors.New("A take name cannot contain slashes or control characters.")
		}
	}
	if len(name) > 200 {
		return "", errors.New("That take name is too long.")
	}

	ext := strings.TrimPrefix(filepath.Ext(file), ".")
	suffix := ""
	if ext != "" {
		suffix = "." + ext
	}
	stem := name
	if suffix != "" && len(name) >= len(suffix) && strings.EqualFold(name[len(name)-len(suffix):], suffix) {
		stem = name[:len(name)-len(suffix)]
	}
	if stem == "" || strings.HasPrefix(stem, ".") {
		return "", errors.New("Enter a different take name.")
	}
	lower := strings.ToLower(stem)
	if strings.HasSuffix(lower, "-untrimmed") || strings.Contains(lower, ".capture") || strings.Contains(lower, ".part.") {
		return "", errors.New("That take name is reserved by Reel.")
	}

	parent := filepath.Dir(file)
	if ext == "" {
		return filepath.Join(parent, stem), nil
	}
	return filepath.Join(parent, stem+"."+ext), nil
}

// renameBundleProject keeps the editor's default export name in step with the
// directory: the project carries the name the editor starts an export with.
// Most bundles have no project.json until the editor first opens them, and the
// editor names those from the directory itself.
func (s *Service) renameBundleProject(dir string) {
	path := filepath.Join(dir, "project.json")
	body, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var document map[string]any
	if err := json.Unmarshal(body, &document); err != nil {
		s.logf("rename: %s is not a project: %v", path, err)
		return
	}
	document["name"] = bundle.ProjectName(dir)
	encoded, err := json.MarshalIndent(document, "", "    ")
	if err != nil {
		return
	}
	if err := platform.WriteAtomic(path, string(encoded)); err != nil {
		s.logf("rename: could not update %s: %v", path, err)
	}
}

// bundleVideoMove is the rendered video action planned before a bundle moves.
// from is its path after the directory move, to is the new name, and move is
// false when the video already has that name.
type bundleVideoMove struct {
	from string
	to   string
	move bool
}

// planBundleVideoMoves works out where each rendered video will live after the
// bundle moves, without touching the filesystem. All destinations can then be
// checked and reserved before any artifact is moved.
func (s *Service) planBundleVideoMoves(oldDir, newDir string) []bundleVideoMove {
	outputDir := s.outputDir()
	var moves []bundleVideoMove
	seen := map[string]bool{}
	for _, video := range bundle.RenderedVideos(oldDir, outputDir) {
		if !bundle.IsAllowedOutput(video, oldDir, outputDir) {
			continue
		}
		ext := filepath.Ext(video)
		if ext == "" {
			ext = ".mp4"
		}
		from := video
		if rel, ok := relativeInside(video, oldDir); ok {
			from = filepath.Join(newDir, rel)
		}
		to := filepath.Join(filepath.Dir(from), bundle.ProjectName(newDir)+ext)
		if seen[to] {
			continue
		}
		seen[to] = true
		moves = append(moves, bundleVideoMove{from: from, to: to, move: from != to})
	}
	return moves
}

func relativeInside(path, dir string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// renameMoveQuiet moves one sidecar, replacing a stale file at the destination.
// It returns false when there is nothing to move or both rename and copy
// failed.
func renameMoveQuiet(from, to string) bool {
	if from == to || !platform.IsRegularFile(from) {
		return false
	}
	if dir := filepath.Dir(to); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	if platform.PathExists(to) {
		platform.RemoveQuiet(to)
	}
	if os.Rename(from, to) == nil {
		return true
	}
	if platform.CopyFile(from, to) == nil {
		platform.RemoveQuiet(from)
		return true
	}
	return false
}

// renameMovePreview moves whichever preview location an older build left for
// this take into the new key, so the renamed take keeps its thumbnail without a
// re-render.
func (s *Service) renameMovePreview(oldFile, newFile string) {
	target := s.paths.PreviewPath(newFile)
	sources := []string{
		s.paths.PreviewPath(oldFile),
		s.paths.CachePreviewPath(oldFile),
		platform.LegacyPreviewPath(oldFile),
	}
	moved := false
	for _, source := range sources {
		if source == target || !platform.IsRegularFile(source) {
			continue
		}
		if !moved {
			moved = renameMoveQuiet(source, target)
		} else {
			platform.RemoveQuiet(source)
		}
	}
}

// renameSidecars keeps a renamed take's sidecars attached to it. This is best
// effort: the recording itself has already moved, and a sidecar failure must
// not make the rename look failed.
func (s *Service) renameSidecars(oldFile, newFile string) {
	s.renameMovePreview(oldFile, newFile)
	renameMoveQuiet(platform.TelemetryPath(oldFile), platform.TelemetryPath(newFile))
	renameMoveQuiet(platform.LegacyTelemetryPath(oldFile), platform.LegacyTelemetryPath(newFile))

	oldProject := project.ProjectPath(oldFile)
	newProject := project.ProjectPath(newFile)
	if platform.IsRegularFile(oldProject) {
		if sidecar, err := project.LoadProject(oldProject); err == nil {
			sidecar.Take = project.RelativeTake(newFile)
			sidecar.Telemetry = filepath.Base(platform.TelemetryPath(newFile))
			if project.SaveProject(newProject, sidecar) == nil {
				platform.RemoveQuiet(oldProject)
			} else {
				renameMoveQuiet(oldProject, newProject)
			}
		} else {
			renameMoveQuiet(oldProject, newProject)
		}
	}
	renameMoveQuiet(project.LegacyProjectPath(oldFile), project.LegacyProjectPath(newFile))

	renameMoveQuiet(withZoomExtension(oldFile), withZoomExtension(newFile))
	renameMoveQuiet(project.RenderedPath(oldFile), project.RenderedPath(newFile))

	ext := strings.TrimPrefix(filepath.Ext(newFile), ".")
	if ext != "" {
		oldStem := withoutExtension(oldFile)
		newStem := withoutExtension(newFile)
		renameMoveQuiet(oldStem+"-processed."+ext, newStem+"-processed."+ext)
	}
}

// updateLastAfterRename points the last-take record at the new name so the hero
// and the saved notification do not keep naming a file that no longer exists.
func (s *Service) updateLastAfterRename(oldFile, newFile string) {
	oldPath := oldFile
	newPath := newFile
	oldPreviews := []string{
		s.paths.PreviewPath(oldFile),
		s.paths.CachePreviewPath(oldFile),
		platform.LegacyPreviewPath(oldFile),
	}
	newPreview := s.paths.PreviewPath(newFile)

	last, ok := state.LoadLast(s.paths)
	if !ok {
		return
	}

	changed := false
	if last.Path == oldPath {
		last.Path = newPath
		changed = true
	}
	for _, oldPreview := range oldPreviews {
		if last.Preview == oldPreview {
			last.Preview = newPreview
			changed = true
			break
		}
	}
	if !changed {
		return
	}
	_ = state.SaveLast(s.paths, last)
}

// withZoomExtension is <take-stem>.zoom.json next to the take.
func withZoomExtension(file string) string {
	ext := filepath.Ext(file)
	return strings.TrimSuffix(file, ext) + ".zoom.json"
}

// withoutExtension is the take path with its final extension removed.
func withoutExtension(file string) string {
	return strings.TrimSuffix(file, filepath.Ext(file))
}
