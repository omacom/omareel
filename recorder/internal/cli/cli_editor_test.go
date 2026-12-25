package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/omacom/reel/internal/migrate"
	"github.com/omacom/reel/internal/platform"
)

func TestRunEditorReportsAMissingEditor(t *testing.T) {
	dir := bundleWithScreen(t)
	t.Setenv("REEL_EDITOR", filepath.Join(t.TempDir(), "absent"))
	if err := runEditor(dir); err == nil {
		t.Fatal("runEditor() reported success with no editor")
	}
}

func TestRunEditorRejectsAPathThatIsNotABundle(t *testing.T) {
	t.Setenv("REEL_EDITOR", "/bin/true")
	if err := runEditor(t.TempDir()); err == nil {
		t.Fatal("runEditor() accepted a directory without screen.mp4")
	}
}

func TestRunEditorWithoutBundleOpensTheEditorEmpty(t *testing.T) {
	t.Setenv("REEL_EDITOR", "/bin/true")
	if err := runEditor(""); err != nil {
		t.Fatalf("runEditor() without a bundle failed: %v", err)
	}
}

func TestRunEditorAttachedForwardsArgsAndExitStatus(t *testing.T) {
	script := writeEditorScript(t, 7)
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("REEL_EDITOR", script)
	t.Setenv("REEL_TEST_ARGS", argsFile)
	dir := bundleWithScreen(t)

	err := runEditorAttached([]string{"export", dir, "-o", "out.mp4", "--fps", "30"})
	var exit *ExitError
	if !errors.As(err, &exit) || exit.Code != 7 {
		t.Fatalf("runEditorAttached() = %v, want ExitError code 7", err)
	}
	body, readErr := os.ReadFile(argsFile)
	if readErr != nil {
		t.Fatal(readErr)
	}
	want := strings.Join([]string{"export", dir, "-o", "out.mp4", "--fps", "30"}, "\n") + "\n"
	if string(body) != want {
		t.Fatalf("editor args = %q, want %q", body, want)
	}
}

func TestReelExportForwardsToTheEditor(t *testing.T) {
	script := writeEditorScript(t, 0)
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("REEL_EDITOR", script)
	t.Setenv("REEL_TEST_ARGS", argsFile)
	dir := bundleWithScreen(t)

	engine := &Engine{Paths: platform.ForTest(t.TempDir())}
	root := NewRootCmd(engine, "9.9.9")
	root.SetArgs([]string{"export", dir, "-o", "out.mp4"})
	if err := root.Execute(); err != nil {
		t.Fatalf("reel export failed: %v", err)
	}
	body, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(body), "export\n"+dir+"\n-o\nout.mp4\n"; got != want {
		t.Fatalf("editor args = %q, want %q", got, want)
	}
}

func TestReelEditorCommandsResolveAMigratedBundlePath(t *testing.T) {
	paths, legacy, moved := migratedBundle(t)
	script := writeEditorScript(t, 0)
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("REEL_EDITOR", script)
	t.Setenv("REEL_TEST_ARGS", argsFile)
	engine := &Engine{Paths: paths}
	out := filepath.Join(t.TempDir(), "out.mp4")

	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"probe", []string{"probe", legacy}, []string{"probe", moved}},
		{"export", []string{"export", legacy, "-o", out}, []string{"export", moved, "-o", out}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			root := NewRootCmd(engine, "9.9.9")
			root.SetArgs(test.args)
			if err := root.Execute(); err != nil {
				t.Fatalf("reel %s failed: %v", test.name, err)
			}
			body, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := string(body), strings.Join(test.want, "\n")+"\n"; got != want {
				t.Fatalf("editor args = %q, want %q", got, want)
			}
		})
	}

	t.Run("edit", func(t *testing.T) {
		clip := writeEditorScript(t, 0)
		t.Setenv("REEL_EDITOR", clip)
		root := NewRootCmd(engine, "9.9.9")
		root.SetArgs([]string{"edit", legacy})
		if err := root.Execute(); err != nil {
			t.Fatalf("reel edit failed: %v", err)
		}
		waitForEditorArgs(t, argsFile, "edit\n"+moved+"\n")
	})
}

func migratedBundle(t *testing.T) (platform.Paths, string, string) {
	t.Helper()
	root := t.TempDir()
	videos := filepath.Join(root, "Videos")
	t.Setenv("XDG_VIDEOS_DIR", videos)
	legacy := filepath.Join(videos, "omareel", "Take.omareel")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "screen.mp4"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths := platform.ForTest(root)
	migrate.OutputFolder(paths)
	return paths, legacy, filepath.Join(videos, "reel", "Take.omareel")
}

func waitForEditorArgs(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		body, err := os.ReadFile(path)
		if err == nil && string(body) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("editor args = %q, %v; want %q", body, err, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestReelProbeRejectsANonBundle(t *testing.T) {
	t.Setenv("REEL_EDITOR", "/bin/true")
	engine := &Engine{Paths: platform.ForTest(t.TempDir())}
	root := NewRootCmd(engine, "9.9.9")
	root.SetArgs([]string{"probe", t.TempDir()})
	if err := root.Execute(); err == nil {
		t.Fatal("reel probe accepted a directory without screen.mp4")
	}
}

func writeEditorScript(t *testing.T, status int) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "reel-editor")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$REEL_TEST_ARGS\"\n"
	if status != 0 {
		body += "exit " + strconv.Itoa(status) + "\n"
	}
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func bundleWithScreen(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "screen.mp4"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}
