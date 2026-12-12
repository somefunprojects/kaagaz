package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A review whose change is a new symlink with a 300-character target: its
// fact row ("new link → <target>", ui/reviewcomp/project.go rowWords) is
// laid out in the review pane at an ordinary window size. The row wraps onto
// more than one line inside the pane, no glyph of it is laid out past the
// pane's right edge, and the whole target is painted (nothing cut). Owed by
// notes/KNOWN-LIMITS.md (row words, R36: what is shown is what is reviewed).
func TestZZReviewLongLinkRowWrapsInPane(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	uiMBGit(t, dir, "init", "-q", "-b", "main", root)
	uiMBWrite(t, root, "a.txt", "one\n")
	uiMBGit(t, root, "add", "-A")
	uiMBGit(t, root, "commit", "-q", "-m", "start")
	uiMBGit(t, root, "checkout", "-q", "-b", "feat")
	var b strings.Builder
	for i := 0; b.Len() < 300; i++ {
		fmt.Fprintf(&b, "d%03d/", i)
	}
	target := b.String()[:300]
	if err := os.Symlink(target, filepath.Join(root, "ln")); err != nil {
		t.Skip(err)
	}

	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.txt", Font: testFont(), ManualAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	r := newSizeRig(t, w)
	r.settle()
	if w.rv.shown == nil {
		t.Fatalf("premise: review did not load: msg=%q err=%q", w.Message(), w.rv.err)
	}
	w.setFocus(r.h, paneRight)
	row := "new link → " + target
	for _, width := range []float32{1280, 960} {
		r.size.X = width
		r.settle()
		pane := w.reviewRect()
		// The row's pieces are painted one after another, starting with
		// the run that opens the row.
		start := -1
		for i, run := range r.runs {
			if strings.HasPrefix(run.text, "new link → ") {
				start = i
				break
			}
		}
		if start < 0 {
			t.Fatalf("width %v: premise: no fact row painted: msg=%q runs=%v", width, w.Message(), r.runs)
		}
		var got string
		lines := map[float32]bool{}
		for _, run := range r.runs[start:] {
			if run.text == "" || !strings.HasPrefix(row, got+run.text) {
				break
			}
			got += run.text
			lines[run.ink.Min.Y] = true
			if run.ink.Min.X < pane.Min.X || run.ink.Max.X > pane.Max.X {
				t.Errorf("width %v: %q laid out at x %v..%v, past the pane %v..%v", width, run.text, run.ink.Min.X, run.ink.Max.X, pane.Min.X, pane.Max.X)
			}
			if v := run.visible(); v.Dy() < run.ink.Dy()-1 || v.Dx() < run.ink.Dx()-1 {
				t.Errorf("width %v: %q is clipped: ink %v, shown %v", width, run.text, run.ink, v)
			}
		}
		if got != row {
			t.Errorf("width %v: the row painted is %d of %d bytes (cut?): %q", width, len(got), len(row), got)
		}
		if len(lines) < 2 {
			t.Errorf("width %v: the %d-character row is on %d line(s), want it wrapped", width, len(row), len(lines))
		}
	}
}
