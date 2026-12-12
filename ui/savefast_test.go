package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A save's rows land first, read alone over the last load (changeset.Refresh),
// and the full load right behind it changes nothing on screen: what each
// shows equals a cold open of the tree as it is (R103's equality promise).
func TestSaveRowsLandFirstThenTheFullLoadAgrees(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base, err := NewScratchWorkspace(root, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\n\nvar X = 2\n"), 0o644)
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	if got, want := w.ReviewText(), coldReviewText(t, root, base); got != want {
		t.Fatalf("first load differs from cold:\n%s\nwant:\n%s", got, want)
	}

	s.until("the loads of the open", func() bool { return !w.rv.loading && !w.rv.again && !w.Busy() })
	fasts, loads := w.rv.fasts, w.rv.loads
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"saved\") ")
	w.Document().Save(false)
	w.Document().WaitSave()
	var afterFast string
	var landed int
	s.until("the save's refresh", func() bool {
		if w.rv.fasts > fasts { // the frame the refresh landed in: before until's last frame
			afterFast, landed = w.ReviewText(), w.rv.loads-loads
			return true
		}
		return false
	})
	if landed != 1 {
		t.Fatalf("the refresh was not the first load after the save: %d loads", landed)
	}
	if !strings.Contains(afterFast, "saved") {
		t.Fatalf("the saved line is not in the review after the refresh:\n%s", afterFast)
	}
	s.until("the full load behind it", func() bool { return w.rv.loads > loads+1 && !w.Busy() })
	s.settle()
	if got := w.ReviewText(); got != afterFast {
		t.Fatalf("the full load changed what the refresh showed:\nrefresh:\n%s\nfull:\n%s", afterFast, got)
	}
	if got, want := w.ReviewText(), coldReviewText(t, root, base); got != want {
		t.Fatalf("after the save, differs from cold:\n%s\nwant:\n%s", got, want)
	}
}

// An open file an agent wrote that its tab has not taken in yet, when a
// save is read: the save's refresh reads it too, as a load would, so its
// rows never land older than the buffer about to take it in (the caret in
// them was lost so).
func TestSaveRefreshReadsTheOpenFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	base, err := NewScratchWorkspace(root, map[string]string{
		"main.go":  "package main\n\nfunc main() {}\n",
		"other.go": "package main\n\nvar X = 1\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\n\nvar X = 2\n"), 0o644)
	l, s := openTestLoop(t, root, base, filepath.Join(dir, "state"))
	defer l.Close()
	w := l.W
	// by the workspace's own spelling of its root (t.TempDir's /var is
	// /private/var): on the UI goroutine a path is named by its text (R102)
	w.openFile(s.h, filepath.Join(w.cfg.Root, "other.go"), "other.go", false)
	w.openFile(s.h, filepath.Join(w.cfg.Root, "main.go"), "main.go", false)
	s.until("the loads of the open", func() bool {
		return !w.rv.loading && !w.rv.again && !w.Busy() && w.tabs["other.go"] != nil && w.cur == w.tabs["main.go"]
	})
	if m := w.Message(); strings.Contains(m, "Failed") {
		t.Fatalf("premise: the files open: %q", m)
	}
	fasts := w.rv.fasts
	// the agent's write, not yet looked at
	os.WriteFile(filepath.Join(root, "other.go"), []byte("package main\n\nvar X = 3\n"), 0o644)
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, " println(\"saved\") ")
	w.Document().Save(false)
	w.Document().WaitSave()
	var afterFast string
	s.until("the save's refresh", func() bool {
		if w.rv.fasts > fasts {
			afterFast = w.ReviewText()
			return true
		}
		return false
	})
	if !strings.Contains(afterFast, "saved") || !strings.Contains(afterFast, "X = 3") {
		t.Fatalf("the refresh did not read the save and the open file:\n%s", afterFast)
	}
	s.until("the loads behind it", func() bool { return !w.rv.loading && !w.rv.again && !w.Busy() })
	s.settle()
	if got, want := w.ReviewText(), coldReviewText(t, root, base); got != want {
		t.Fatalf("differs from cold:\n%s\nwant:\n%s", got, want)
	}
}
