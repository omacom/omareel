package history

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/config"
	"github.com/omacom/reel/internal/media"
	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/state"
)

// Service owns the take library for one runtime layout.
type Service struct {
	paths platform.Paths
}

func New(paths platform.Paths) *Service {
	return &Service{paths: paths}
}

func (s *Service) outputDir() string {
	return config.LoadSettings(s.paths).RecordingsDir()
}

func (s *Service) logf(format string, args ...any) {
	platform.Log(s.paths, fmt.Sprintf(format, args...))
}

// MaxRecentTakes is the largest recent list the panel can request. The service
// asks for 20; the cap keeps a bad --limit from producing an unbounded JSON
// document for the shell process.
const MaxRecentTakes = 100

// recentTake is one finished recording in the recordings folder.
type recentTake struct {
	path     string
	video    string
	preview  string
	duration float64
	size     int64
	mtime    int64
	// variant is the preset this file was exported with, when it is an export.
	variant string
	// exports are the preset keys whose default output already exists beside
	// this file.
	exports []string
	// bundle marks a `.reel` directory the editor opens instead of a video.
	bundle bool
}

// Recent lists the takes and GIF exports in the recordings folder, newest
// first.
func (s *Service) Recent(asJSON bool, limit int) platform.Result {
	if limit < 0 {
		limit = 0
	}
	if limit > MaxRecentTakes {
		limit = MaxRecentTakes
	}
	takes := s.recentTakes(limit)

	if asJSON {
		recordings := make([]map[string]any, 0, len(takes))
		for _, take := range takes {
			recordings = append(recordings, map[string]any{
				"path":     take.path,
				"video":    take.video,
				"preview":  take.preview,
				"duration": platform.JSONFloat(take.duration),
				"size":     take.size,
				"mtime":    take.mtime,
				"variant":  take.variant,
				"exports":  take.exports,
				"bundle":   take.bundle,
			})
		}
		return platform.Result{JSON: map[string]any{"recordings": recordings}}
	}

	if len(takes) == 0 {
		return platform.Result{Text: "No recordings yet."}
	}
	lines := make([]string, 0, len(takes))
	for _, take := range takes {
		lines = append(lines, take.path+"\t"+platform.FormatFloat(take.duration))
	}
	return platform.Result{Text: strings.Join(lines, "\n")}
}

// Thumbnails fills in thumbnails that were lost before previews moved out of
// the cache. It runs from the panel when history opens, so the repair never
// delays a row from appearing.
func (s *Service) Thumbnails(ctx context.Context, limit int) platform.Result {
	takes := s.recentTakes(limit)
	made := 0
	for _, take := range takes {
		if ctx.Err() != nil {
			break
		}
		if take.preview != "" {
			continue
		}
		preview := s.paths.PreviewPath(take.path)
		source := take.path
		if take.bundle {
			source = filepath.Join(take.path, "screen.mp4")
			if take.video != "" {
				source = take.video
			}
		}
		seek := math.Min(0.2, math.Max(take.duration/2, 0))
		if media.MakePreview(ctx, source, preview, seek) {
			made++
		}
	}
	if made > 0 {
		s.logf("thumbnails: generated %d", made)
	}
	if made == 0 {
		return platform.Result{Text: "No missing previews."}
	}
	return platform.Result{Text: "Generated " + strconv.Itoa(made) + " preview(s)."}
}

// recentTakes scans the recordings folder. A capture whose quarantine was
// denied keeps its ordinary name, so the durable ledger is checked as well as
// the name.
func (s *Service) recentTakes(limit int) []recentTake {
	if limit < 0 {
		limit = 0
	}
	outputDir := s.outputDir()
	withheld := state.BlockedQuarantine(s.paths)
	activeBundles := map[string]bool{}
	activeVideos := map[string]bool{}
	markJobPath := func(set map[string]bool, path string) {
		if path == "" {
			return
		}
		if real, ok := platform.CanonicalPath(path); ok {
			set[real] = true
		} else {
			set[path] = true
		}
	}
	for _, job := range ListJobs(s.paths) {
		switch job.Kind {
		case "render":
			markJobPath(activeBundles, job.File)
			markJobPath(activeVideos, job.Output)
		case "export":
		default:
			// Save and replay jobs publish their bundle throughout the finalize
			// pass; keep it out of history until the job completes.
			markJobPath(activeBundles, job.Output)
			markJobPath(activeVideos, job.Output)
		}
	}

	type candidate struct {
		mtime  int64
		path   string
		video  string
		bundle bool
	}
	var candidates []candidate
	seen := map[string]bool{}
	videos := map[string]bool{}

	entries, err := os.ReadDir(outputDir)
	if err != nil {
		entries = nil
	}

	// Bundles first, so the rendered file can be attached to its take and not
	// listed a second time as a loose export.
	for _, entry := range entries {
		path := filepath.Join(outputDir, entry.Name())
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() || !bundle.IsBundle(path) {
			continue
		}
		screen := filepath.Join(path, "screen.mp4")
		if !platform.IsRegularFile(screen) {
			continue
		}
		real := path
		if canonical, ok := platform.CanonicalPath(path); ok {
			real = canonical
		}
		if seen[real] {
			continue
		}
		seen[real] = true
		if activeBundles[real] {
			// The active save or render job is the history row until it finishes.
			continue
		}
		video, _ := bundle.RenderedVideo(path, outputDir)
		mtime := info.ModTime().Unix()
		if video != "" {
			if videoInfo, statErr := os.Stat(video); statErr == nil {
				mtime = videoInfo.ModTime().Unix()
			}
			if canonical, ok := platform.CanonicalPath(video); ok {
				videos[canonical] = true
			} else {
				videos[video] = true
			}
		} else if screenInfo, statErr := os.Stat(screen); statErr == nil {
			mtime = screenInfo.ModTime().Unix()
		}
		if mtime < 0 {
			mtime = 0
		}
		candidates = append(candidates, candidate{mtime: mtime, path: path, video: video, bundle: true})
	}

	// Loose files: legacy MP4s, GIFs, and exports without a project.
	for _, entry := range entries {
		path := filepath.Join(outputDir, entry.Name())
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
		if ext != "mp4" && ext != "mkv" && ext != "gif" {
			continue
		}
		if platform.IsUntrimmed(path) || platform.IsPartial(path) {
			continue
		}
		if withheld[state.QuarantineKey(path)] {
			continue
		}
		if real, ok := platform.CanonicalPath(path); ok {
			if videos[real] || activeVideos[real] {
				continue
			}
		} else if videos[path] || activeVideos[path] {
			continue
		}
		mtime := info.ModTime().Unix()
		if mtime < 0 {
			mtime = 0
		}
		candidates = append(candidates, candidate{mtime: mtime, path: path, video: path})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].mtime > candidates[j].mtime
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	takes := make([]recentTake, 0, len(candidates))
	for _, file := range candidates {
		if file.bundle {
			preview := ""
			if file.video != "" {
				preview, _ = s.takePreview(file.path)
			} else {
				thumb := filepath.Join(file.path, "thumb.jpg")
				if platform.IsRegularFile(thumb) {
					preview = thumb
				} else {
					preview, _ = s.takePreview(filepath.Join(file.path, "screen.mp4"))
				}
			}
			source := filepath.Join(file.path, "screen.mp4")
			if file.video != "" {
				source = file.video
			}
			size := bundleSize(file.path)
			if file.video != "" {
				if info, err := os.Stat(file.video); err == nil {
					size = info.Size()
				}
			}
			takes = append(takes, recentTake{
				path:     file.path,
				video:    file.video,
				preview:  preview,
				duration: platform.DurationOf(source),
				size:     size,
				mtime:    file.mtime,
				exports:  []string{},
				bundle:   true,
			})
			continue
		}
		preview, _ := s.takePreview(file.path)
		size := int64(0)
		if info, err := os.Stat(file.path); err == nil {
			size = info.Size()
		}
		variant := ""
		if preset, ok := media.VariantOfTake(file.path); ok {
			variant = preset.Key()
		}
		exports := make([]string, 0, len(media.Presets))
		for _, preset := range media.Presets {
			if platform.IsRegularFile(media.DefaultExportOutput(file.path, preset)) ||
				(preset.IsContainer() && platform.IsRegularFile(media.LegacyContainerOutput(file.path, preset))) {
				exports = append(exports, preset.Key())
			}
		}
		takes = append(takes, recentTake{
			path:     file.path,
			video:    file.path,
			preview:  preview,
			duration: platform.DurationOf(file.path),
			size:     size,
			mtime:    file.mtime,
			variant:  variant,
			exports:  exports,
		})
	}
	return takes
}

// bundleSize is the size of the files inside a bundle directory.
func bundleSize(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	total := int64(0)
	for _, entry := range entries {
		if info, statErr := entry.Info(); statErr == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

// takePreview is the cached preview for a take, adopting a preview written next
// to the recording or left in the old cache folder by an older Reel version.
func (s *Service) takePreview(file string) (string, bool) {
	cached := s.paths.PreviewPath(file)
	if platform.IsRegularFile(cached) {
		return cached, true
	}
	if adopted, ok := adoptPreview(s.paths.CachePreviewPath(file), cached); ok {
		return adopted, true
	}
	return adoptPreview(platform.LegacyPreviewPath(file), cached)
}

// adoptPreview moves an older preview into the durable preview folder so the
// take keeps its thumbnail after an upgrade. On failure the old path is
// returned, which still lets the panel show the image.
func adoptPreview(legacy, cached string) (string, bool) {
	if !platform.IsRegularFile(legacy) {
		return "", false
	}
	if os.Rename(legacy, cached) == nil {
		return cached, true
	}
	if platform.CopyFile(legacy, cached) == nil {
		platform.RemoveQuiet(legacy)
		return cached, true
	}
	return legacy, true
}
