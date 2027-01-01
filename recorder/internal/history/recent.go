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
	// renders are the rendered videos belonging to a bundle. The bundle row
	// stays as its source; rendered files are listed as its children.
	renders []recentTake
	// bundlePath points a rendered child back at its source bundle so Edit
	// opens the project rather than treating the output as a legacy movie.
	bundlePath string
}

func recentTakeJSON(take recentTake) map[string]any {
	renders := make([]map[string]any, 0, len(take.renders))
	for _, render := range take.renders {
		renders = append(renders, recentTakeJSON(render))
	}
	return map[string]any{
		"path":       take.path,
		"video":      take.video,
		"preview":    take.preview,
		"duration":   platform.JSONFloat(take.duration),
		"size":       take.size,
		"mtime":      take.mtime,
		"variant":    take.variant,
		"exports":    take.exports,
		"bundle":     take.bundle,
		"bundlePath": take.bundlePath,
		"renders":    renders,
	}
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
			recordings = append(recordings, recentTakeJSON(take))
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
	queue := make([]recentTake, 0, len(takes))
	for _, take := range takes {
		queue = append(queue, take)
		queue = append(queue, take.renders...)
	}
	made := 0
	for _, take := range queue {
		if ctx.Err() != nil {
			break
		}
		if take.preview != "" {
			continue
		}
		source := take.path
		if take.bundle {
			source = filepath.Join(take.path, "screen.mp4")
		}
		preview := s.paths.PreviewPath(source)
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
			// Keep the source bundle listed while its render runs; only the
			// in-progress output is withheld from its children.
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
		path    string
		mtime   int64
		bundle  bool
		renders []string
	}
	var candidates []candidate
	seen := map[string]bool{}
	videos := map[string]bool{}
	pathKey := func(path string) string {
		if real, ok := platform.CanonicalPath(path); ok {
			return real
		}
		return path
	}

	entries, err := os.ReadDir(outputDir)
	if err != nil {
		entries = nil
	}

	// Bundles first, so every rendered output can be attached to its source
	// bundle and never listed again as a loose export. This pass only stats
	// files; duration probes and previews happen after limit trims the list.
	for _, entry := range entries {
		path := filepath.Join(outputDir, entry.Name())
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() || !bundle.IsBundle(path) {
			continue
		}
		screen := filepath.Join(path, "screen.mp4")
		screenInfo, err := os.Stat(screen)
		if err != nil || !screenInfo.Mode().IsRegular() {
			continue
		}
		real := pathKey(path)
		if seen[real] {
			continue
		}
		seen[real] = true
		if activeBundles[real] {
			// The active save job is the history row until it finishes.
			continue
		}
		mtime := screenInfo.ModTime().Unix()
		if mtime < 0 {
			mtime = 0
		}
		renders := make([]string, 0)
		for _, video := range bundle.RenderedVideos(path, outputDir) {
			key := pathKey(video)
			if activeVideos[key] {
				continue
			}
			videos[key] = true
			renders = append(renders, video)
		}
		candidates = append(candidates, candidate{
			path:    path,
			mtime:   mtime,
			bundle:  true,
			renders: renders,
		})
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
		key := pathKey(path)
		if videos[key] || activeVideos[key] {
			continue
		}
		mtime := info.ModTime().Unix()
		if mtime < 0 {
			mtime = 0
		}
		candidates = append(candidates, candidate{path: path, mtime: mtime})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].mtime > candidates[j].mtime
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	takes := make([]recentTake, 0, len(candidates))
	for _, item := range candidates {
		if !item.bundle {
			takes = append(takes, s.looseTake(item.path, item.mtime))
			continue
		}
		screen := filepath.Join(item.path, "screen.mp4")
		preview := ""
		thumb := filepath.Join(item.path, "thumb.jpg")
		if platform.IsRegularFile(thumb) {
			preview = thumb
		} else {
			preview, _ = s.takePreview(screen)
		}
		renders := make([]recentTake, 0, len(item.renders))
		for _, video := range item.renders {
			renders = append(renders, s.renderedChild(video, item.path))
		}
		sort.SliceStable(renders, func(i, j int) bool {
			return renders[i].mtime > renders[j].mtime
		})
		takes = append(takes, recentTake{
			path:     item.path,
			preview:  preview,
			duration: platform.DurationOf(screen),
			size:     bundleSize(item.path),
			mtime:    item.mtime,
			exports:  []string{},
			bundle:   true,
			renders:  renders,
		})
	}
	return takes
}

func (s *Service) looseTake(path string, mtime int64) recentTake {
	preview, _ := s.takePreview(path)
	size := int64(0)
	if info, err := os.Stat(path); err == nil {
		size = info.Size()
	}
	variant := ""
	if preset, ok := media.VariantOfTake(path); ok {
		variant = preset.Key()
	}
	exports := make([]string, 0, len(media.Presets))
	for _, preset := range media.Presets {
		if platform.IsRegularFile(media.DefaultExportOutput(path, preset)) ||
			(preset.IsContainer() && platform.IsRegularFile(media.LegacyContainerOutput(path, preset))) {
			exports = append(exports, preset.Key())
		}
	}
	return recentTake{
		path:     path,
		video:    path,
		preview:  preview,
		duration: platform.DurationOf(path),
		size:     size,
		mtime:    mtime,
		variant:  variant,
		exports:  exports,
	}
}

func (s *Service) renderedChild(video, bundleDir string) recentTake {
	preview, _ := s.takePreview(video)
	size := int64(0)
	mtime := int64(0)
	if info, err := os.Stat(video); err == nil {
		size = info.Size()
		mtime = info.ModTime().Unix()
	}
	if mtime < 0 {
		mtime = 0
	}
	variant := ""
	if preset, ok := media.VariantOfTake(video); ok {
		variant = preset.Key()
	}
	return recentTake{
		path:       video,
		video:      video,
		preview:    preview,
		duration:   platform.DurationOf(video),
		size:       size,
		mtime:      mtime,
		variant:    variant,
		exports:    []string{},
		bundlePath: bundleDir,
	}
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
