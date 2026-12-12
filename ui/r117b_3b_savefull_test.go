package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// R117 B 3b speed ruling: the full load behind a save's rows starts once
// the frame that lands those rows has painted, not beside it; it still
// comes, and a save straight after a save does not starve it.

func r117b3bSaveRig(t *testing.T) (*Loop, *surface, string, string) {
	t.Helper()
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
	t.Cleanup(func() { l.Close() })
	w := l.W
	s.until("the loads of the open", func() bool { return !w.rv.loading && !w.rv.again && !w.Busy() })
	return l, s, root, base
}

// save types text at the end of main's body line and saves.
func r117b3bSave(t *testing.T, w *Workspace, text string) {
	t.Helper()
	at := len("package main\n\nfunc main() {")
	w.FileEditor().ReplaceText(at, at, text)
	w.Document().Save(false)
	w.Document().WaitSave()
}

func TestR117b3bFullLoadComesAFrameAfterTheSave(t *testing.T) {
	l, s, root, base := r117b3bSaveRig(t)
	w := l.W
	fasts, full := w.rv.fasts, w.rv.loads-w.rv.fasts
	r117b3bSave(t, w, " println(\"saved\") ")
	var startedBeside bool
	s.until("the save's rows", func() bool {
		if w.rv.fasts > fasts {
			// the frame that landed them has painted: the full load is
			// asked, not yet running
			startedBeside = w.rv.loading
			return true
		}
		return false
	})
	if startedBeside {
		t.Errorf("the full load started in the frame that landed the save's rows")
	}
	if !strings.Contains(w.ReviewText(), "saved") {
		t.Fatalf("the save's rows lack the saved line:\n%s", w.ReviewText())
	}
	s.until("the full load behind them", func() bool { return w.rv.loads-w.rv.fasts > full && !w.Busy() })
	s.settle()
	if got, want := w.ReviewText(), coldReviewText(t, root, base); got != want {
		t.Fatalf("after the full load, differs from cold:\n%s\nwant:\n%s", got, want)
	}
}

func TestR117b3bSaveAfterSaveDoesNotStarveTheFullLoad(t *testing.T) {
	l, s, root, base := r117b3bSaveRig(t)
	w := l.W
	fasts, full := w.rv.fasts, w.rv.loads-w.rv.fasts
	r117b3bSave(t, w, " println(\"one\") ")
	s.until("the first save's rows", func() bool { return w.rv.fasts > fasts })
	// straight after: the full load is asked, not started
	r117b3bSave(t, w, " println(\"two\") ")
	s.until("a full load after both saves", func() bool { return w.rv.loads-w.rv.fasts > full && !w.Busy() })
	s.settle()
	got := w.ReviewText()
	if !strings.Contains(got, "one") || !strings.Contains(got, "two") {
		t.Fatalf("the review lacks a saved line:\n%s", got)
	}
	if want := coldReviewText(t, root, base); got != want {
		t.Fatalf("after both saves, differs from cold:\n%s\nwant:\n%s", got, want)
	}
}
