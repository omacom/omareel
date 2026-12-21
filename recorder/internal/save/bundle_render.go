package save

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/omacom/reel/internal/bundle"
	"github.com/omacom/reel/internal/editor"
	"github.com/omacom/reel/internal/history"
	"github.com/omacom/reel/internal/media"
	"github.com/omacom/reel/internal/platform"
)

// startBundleRender starts the editor's headless export in the background so a
// saved take appears in history as a finished video. Without the editor the
// bundle is still saved and Enter plays its raw capture.
func (s *Service) startBundleRender(bundleDir string) {
	if _, err := editor.Path(); err != nil {
		s.logf("render: %v", err)
		return
	}
	output, ok := s.renderOutput(bundleDir)
	if !ok {
		return
	}
	job, err := history.CreateRender(s.paths, bundleDir, output, platform.NowSecs())
	if err != nil {
		s.logf("render: cannot record the job: %v", err)
		return
	}
	if err := s.spawnRender(bundleDir, output, job); err != nil {
		history.RemoveJob(s.paths, job)
		s.logf("render: cannot start: %v", err)
	}
}

// renderOutput is where the background render publishes the take: beside the
// bundle, under the bundle's own name. That keeps a take recorded with
// --output-dir in its requested folder even when it was not saved globally.
// An existing file is left alone rather than overwritten.
func (s *Service) renderOutput(bundleDir string) (string, bool) {
	outputDir := filepath.Dir(bundleDir)
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		s.logf("render: cannot create %s: %v", outputDir, err)
		return "", false
	}
	output := filepath.Join(outputDir, bundle.ProjectName(bundleDir)+".mp4")
	if platform.IsRegularFile(output) {
		s.logf("render: %s already exists", output)
		return "", false
	}
	return output, true
}

func (s *Service) spawnRender(bundleDir, output, job string) error {
	_, err := s.spawnDetached([]string{
		"__render",
		"--bundle", bundleDir,
		"--output", output,
		"--job", job,
	})
	return err
}

// RenderBundle is the `__render` child: it runs the editor's exporter and
// records the result beside the bundle.
func (s *Service) RenderBundle(ctx context.Context, bundleDir, output, job string) error {
	if job != "" {
		history.SetJobPID(s.paths, job, os.Getpid())
	}
	lock, err := bundle.LockShared(bundleDir)
	if err != nil {
		if errors.Is(err, bundle.ErrBundleBusy) {
			return errors.New("The recording is being edited or changed in another Reel process.")
		}
		return err
	}
	defer lock.Close()
	binary, err := editor.Path()
	if err != nil {
		return err
	}
	// The exporter prints a progress line every ten frames; that is useful in a
	// terminal, not in the recorder's log. Keep only the tail for a failure.
	command := exec.Command(binary, "export", bundleDir, "-o", output)
	command.Stdin = nil
	tail := &tailBuffer{}
	command.Stdout = tail
	command.Stderr = tail
	if err := command.Run(); err != nil {
		return fmt.Errorf("editor export: %w: %s", err, tail.text())
	}
	if err := bundle.WriteRender(bundleDir, output); err != nil {
		s.logf("render: cannot record %s: %v", output, err)
	}
	if media.MakePreview(ctx, output, s.paths.PreviewPath(bundleDir), 0.2) {
		s.logf("render: preview written for %s", output)
	}
	return nil
}

// tailBuffer keeps the last few kilobytes an exporter printed. A long render's
// progress output would otherwise turn the recorder's log into a single huge
// line.
type tailBuffer struct {
	data []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if len(b.data) > 16*1024 {
		b.data = b.data[len(b.data)-16*1024:]
	}
	return len(p), nil
}

func (b *tailBuffer) text() string {
	text := strings.ReplaceAll(string(b.data), "\r", "\n")
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, 4)
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			kept = append(kept, strings.TrimSpace(line))
		}
	}
	if len(kept) > 16 {
		kept = kept[len(kept)-16:]
	}
	return strings.Join(kept, " | ")
}
