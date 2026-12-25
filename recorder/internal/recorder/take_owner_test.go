package recorder

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/omacom/reel/internal/platform"
	"github.com/omacom/reel/internal/process"
	"github.com/omacom/reel/internal/state"
)

func TestTakeOwnerLockIsExclusiveUntilReleased(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	first, err := acquireTakeOwner(paths)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireTakeOwner(paths); err == nil {
		t.Fatal("a second take owner acquired the lock")
	}
	released := make(chan bool, 1)
	go func() { released <- waitForTakeOwner(paths, 2*time.Second) }()
	select {
	case <-released:
		t.Fatal("waitForTakeOwner returned while the owner held the lock")
	case <-time.After(50 * time.Millisecond):
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-released:
		if !ok {
			t.Fatal("waitForTakeOwner timed out after the owner released its lock")
		}
	case <-time.After(time.Second):
		t.Fatal("waitForTakeOwner did not notice the released lock")
	}
}

func TestTakeOwnerHelperProcess(t *testing.T) {
	if os.Getenv("REEL_TEST_TAKE_OWNER_HELPER") != "1" {
		return
	}
	root := os.Getenv("REEL_TEST_TAKE_OWNER_ROOT")
	paths := platform.ForTest(root)
	lock, err := acquireTakeOwner(paths)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "acquired"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestStopWaitsForTheTakeOwnerToFinishCleanup(t *testing.T) {
	root := t.TempDir()
	paths := platform.ForTest(root)
	bundleDir := filepath.Join(root, "Videos", "reel", "reel-owner.reel")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(bundleDir, "screen.capture.mp4")
	if err := os.WriteFile(capture, []byte("recording"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestTakeOwnerHelperProcess$")
	cmd.Env = append(os.Environ(),
		"REEL_TEST_TAKE_OWNER_HELPER=1",
		"REEL_TEST_TAKE_OWNER_ROOT="+root,
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	marker := filepath.Join(root, "acquired")
	if !process.WaitUntil(3*time.Second, func() bool { return platform.IsRegularFile(marker) }) {
		t.Fatal("the helper take owner did not acquire the lock")
	}
	recordWriteState(t, paths, state.TakeState{
		Status:    state.StatusRecording,
		OwnerPID:  cmd.Process.Pid,
		File:      capture,
		Output:    bundleDir,
		StartedAt: platform.NowSecs(),
	})
	t.Setenv("REEL_NO_NOTIFY", "1")
	s := newRecorderService(paths)
	started := time.Now()
	if _, err := s.Stop(true); err != nil {
		t.Fatalf("discard: %v", err)
	}
	if elapsed := time.Since(started); elapsed < 200*time.Millisecond {
		t.Fatalf("Stop returned after %v, before the take owner released its lock", elapsed)
	}
	if platform.PathExists(bundleDir) {
		t.Error("the discarded bundle was removed without waiting for the owner")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
