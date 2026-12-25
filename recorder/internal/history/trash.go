package history

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/platform"
)

// Trash moves a take to the system trash, or deletes it when no trash tool is
// available. The file must be inside the recordings folder.
func (s *Service) Trash(file string) (platform.Result, error) {
	dir := s.outputDir()
	realDir, ok := platform.CanonicalPath(dir)
	if !ok {
		realDir = dir
	}
	insideBundleRoot := func(candidate string) bool {
		return platform.InsideDir(candidate, realDir)
	}

	// A take can be removed from the panel after its file was already deleted
	// elsewhere. In that case the preview is the only artifact left, so accept
	// a missing file as long as the folder that should hold it is inside the
	// recordings folder. The cached preview itself lives in Reel's own folder,
	// so an arbitrary path can never reach a user file through it.
	_, statErr := os.Lstat(file)
	missing := statErr != nil
	realFile, fileOK := platform.CanonicalPath(file)
	fileInside := fileOK && insideBundleRoot(realFile)
	parentInside := false
	if base := filepath.Base(file); base != "" && base != "." && base != string(filepath.Separator) {
		if realParent, ok := platform.CanonicalPath(filepath.Dir(file)); ok {
			parentInside = insideBundleRoot(realParent)
		}
	}
	if missing && !parentInside {
		return platform.Result{}, errors.New("Refusing to delete a file outside the recordings folder.")
	}
	if !missing && !fileInside {
		return platform.Result{}, errors.New("Refusing to delete a file outside the recordings folder.")
	}
	isBundle := bundle.IsBundle(file)
	if !missing && isBundle {
		heldLock, lockErr := bundle.LockExclusive(file)
		if lockErr != nil {
			if errors.Is(lockErr, bundle.ErrBundleBusy) {
				return platform.Result{}, errors.New("That take is open in the Reel editor or being rendered. Close it before deleting.")
			}
			return platform.Result{}, lockErr
		}
		defer heldLock.Close()
	}
	if !missing && !isBundle && !platform.IsRegularFile(file) {
		return platform.Result{}, errors.New("Usage: reel trash <recording>")
	}

	preview := s.paths.PreviewPath(file)
	cachePreview := s.paths.CachePreviewPath(file)
	legacyPreview := platform.LegacyPreviewPath(file)

	if missing {
		platform.RemoveQuiet(preview)
		platform.RemoveQuiet(cachePreview)
		platform.RemoveQuiet(legacyPreview)
		return platform.Result{}, nil
	}

	var videos []string
	if isBundle {
		outputDir := s.outputDir()
		for _, video := range bundle.RenderedVideos(file, outputDir) {
			if bundle.IsAllowedOutput(video, file, outputDir) {
				videos = append(videos, video)
			}
		}
	}
	trashed := platform.ToolAvailable("gio") && platform.RunOK("gio", "trash", "--", file) == nil
	if !trashed {
		remove := os.Remove
		if isBundle {
			remove = os.RemoveAll
		}
		if err := remove(file); err != nil {
			return platform.Result{}, fmt.Errorf("cannot remove %s", file)
		}
	}
	platform.RemoveQuiet(preview)
	platform.RemoveQuiet(cachePreview)
	platform.RemoveQuiet(legacyPreview)
	for _, video := range videos {
		if platform.ToolAvailable("gio") {
			_ = platform.RunOK("gio", "trash", "--", video)
		} else {
			platform.RemoveQuiet(video)
		}
		platform.RemoveQuiet(s.paths.PreviewPath(video))
	}
	return platform.Result{}, nil
}

// platform.InsideDir reports whether path is inside dir. Both paths are expected to be
// canonical, so a lexical comparison of components is enough.
