package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func ssSetup(t *testing.T, files map[string]string) (dir, root, base string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir = t.TempDir()
	root = filepath.Join(dir, "ws")
	var err error
	if base, err = NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	return dir, root, base
}

func ssSettleAll(w *Workspace, s *surface) {
	s.until("review idle", func() bool { return !w.rv.loading && !w.rv.again && !w.Busy() })
	s.settle()
}

func ssWaitFast(w *Workspace, s *surface, fastsBefore int) string {
	var text string
	s.until("fast refresh lands", func() bool {
		if w.rv.fasts > fastsBefore {
			text = w.ReviewText()
			return true
		}
		return false
	})
	return text
}

func ssAssertCold(t *testing.T, w *Workspace, root, base, what string) {
	t.Helper()
	if got, want := w.ReviewText(), coldReviewText(t, root, base); got != want {
		t.Fatalf("%s: differs from cold:\ngot:\n%s\nwant:\n%s", what, got, want)
	}
}

// 1. Save twice quickly (same file while Refresh is in flight, and two files).
func TestSSSaveTwiceQuickly(t *testing.T) {
	dir, root, base := ssSetup(t, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	ssSettleAll(w, s)

	// Hold the first Refresh in testHookTreeRead while we save a second time.
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var calls atomic.Int32
	was := testHookTreeRead
	testHookTreeRead = func() {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
			<-release
		}
	}
	t.Cleanup(func() { testHookTreeRead = was })

	fasts := w.rv.fasts
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"s1\") ")
	w.Document().Save(false)
	w.Document().WaitSave()
	s.until("first refresh starts", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	// Second save on same file while Refresh #1 is in flight.
	w.FileEditor().ReplaceText(at, at, " println(\"s2\") ")
	w.Document().Save(false)
	w.Document().WaitSave()
	close(release)

	ssWaitFast(w, s, fasts)
	ssSettleAll(w, s)
	if !strings.Contains(w.ReviewText(), "s2") {
		t.Fatalf("second save missing from review:\n%s", w.ReviewText())
	}
	ssAssertCold(t, w, root, base, "after saving main.go twice quickly")

	// Also save main.go then immediately open+save other.go without waiting.
	w.openFile(s.h, filepath.Join(root, "other.go"), "other.go", false)
	ssSettleAll(w, s)
	w.FileEditor().ReplaceText(len("package main\n\nvar X = "), len("package main\n\nvar X = 1"), "99")
	w.Document().Save(false)
	w.Document().WaitSave()
	w.openFile(s.h, filepath.Join(root, "main.go"), "main.go", false)
	s.until("main tab active", func() bool { return w.cur == w.tabs["main.go"] })
	w.FileEditor().ReplaceText(0, 0, "// top\n")
	w.Document().Save(false)
	w.Document().WaitSave()
	ssSettleAll(w, s)
	ssAssertCold(t, w, root, base, "after saving two files back-to-back")
}

// 2. Save, then an agent writes the same file before the full walk ends.
func TestSSSaveThenAgentWritesSameFileBeforeWalkEnds(t *testing.T) {
	dir, root, base := ssSetup(t, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	ssSettleAll(w, s)

	fasts := w.rv.fasts
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"human\") ")
	w.Document().Save(false)
	w.Document().WaitSave()

	afterFast := ssWaitFast(w, s, fasts)
	if !strings.Contains(afterFast, "human") {
		t.Fatalf("refresh missing human save:\n%s", afterFast)
	}

	// Agent writes main.go before the trailing full walk finishes.
	os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { println(\"agent\") }\n"), 0o644)
	s.until("buffer picks up agent write", func() bool {
		return strings.Contains(w.tabs["main.go"].doc.Buf.Snapshot().Text().String(), "agent")
	})
	ssSettleAll(w, s)
	if !strings.Contains(w.ReviewText(), "agent") {
		t.Fatalf("agent write missing after walk:\n%s", w.ReviewText())
	}
	ssAssertCold(t, w, root, base, "after agent writes saved file before walk ends")
}

// 8. A file deleted after save (before Refresh, and between Refresh and walk).
func TestSSFileDeletedAfterSave(t *testing.T) {
	dir, root, base := ssSetup(t, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	w.openFile(s.h, filepath.Join(root, "other.go"), "other.go", false)
	ssSettleAll(w, s)

	// (a) Delete other.go right after Save finishes before Refresh reads it.
	w.FileEditor().ReplaceText(0, 0, "// del1\n")
	w.Document().Save(false)
	w.Document().WaitSave()
	os.Remove(filepath.Join(root, "other.go"))
	ssSettleAll(w, s)
	ssAssertCold(t, w, root, base, "deleted right after save")

	// Restore other.go, settle, then save other.go, wait for Refresh, then delete before walk.
	os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\n\nvar X = 2\n"), 0o644)
	loads := w.rv.loads
	w.reviewDirty.Store(true)
	s.until("restored", func() bool { return w.rv.loads > loads && !w.Busy() })
	ssSettleAll(w, s)

	fasts := w.rv.fasts
	w.FileEditor().ReplaceText(0, 0, "// del2\n")
	w.Document().Save(false)
	w.Document().WaitSave()
	ssWaitFast(w, s, fasts)
	os.Remove(filepath.Join(root, "other.go"))
	loads = w.rv.loads
	w.reviewDirty.Store(true)
	s.until("walk after delete", func() bool { return w.rv.loads > loads && !w.Busy() })
	ssSettleAll(w, s)
	ssAssertCold(t, w, root, base, "deleted after refresh before walk")
}

// 10. Sleep (Close) during the walk, then Wake (reopen on same StateDir).
func TestSSSleepDuringWalk(t *testing.T) {
	dir, root, base := ssSetup(t, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	stateDir := filepath.Join(dir, "state")
	l, s := openTestLoop(t, root, base, stateDir)
	w := l.W
	ssSettleAll(w, s)

	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var calls atomic.Int32
	was := testHookTreeRead
	testHookTreeRead = func() {
		// Pause on the trailing full walk (call 2, after Refresh's call 1).
		if calls.Add(1) == 2 {
			entered <- struct{}{}
			<-release
		}
	}
	defer func() { testHookTreeRead = was }()

	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"sleep\") ")
	w.Document().Save(false)
	w.Document().WaitSave()

	s.until("trailing full walk starts", func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	})

	// Unblock testHookTreeRead shortly after Close begins cancelling w.life,
	// simulating Sleep during the walk.
	done := make(chan error, 1)
	go func() {
		time.Sleep(10 * time.Millisecond)
		close(release)
	}()
	go func() { done <- l.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close during walk: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close hung during walk")
	}

	testHookTreeRead = was
	l2, s2 := openTestLoop(t, root, base, stateDir)
	defer l2.Close()
	ssSettleAll(l2.W, s2)
	ssAssertCold(t, l2.W, root, base, "after sleep during walk and wake")
}
