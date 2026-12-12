package ui

// Review of fast lane B (R77) at fffcbfd: the plain lines, and the failures
// that must stay on screen. Literal words and old helpers only, so that the
// file runs at 4decee0 too.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

type rev12bRig struct {
	t    *testing.T
	root string
	w    *Workspace
	s    *surface
}

func rev12bOpen(t *testing.T, files map[string]string, before func(root string)) *rev12bRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	if before != nil {
		before(root)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "main.go", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	r := &rev12bRig{t: t, root: root, w: l.W, s: newSurface(t, l.W)}
	r.s.settle()
	return r
}

func (r *rev12bRig) write(path, text string) {
	r.t.Helper()
	p := filepath.Join(r.root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rev12bRig) reload() {
	r.t.Helper()
	n := r.w.rv.loads
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.until("the reload", func() bool { return r.w.rv.loads > n && !r.w.Busy() })
	r.s.settle()
}

func (r *rev12bRig) rows() []string {
	var out []string
	snap := r.w.ReviewComposite()
	for i := range snap.Len() {
		if h := snap.Item(i).Head; h != nil {
			var ws []string
			for _, c := range h.Cells {
				if c.Role != view.CellButton && c.Text != "" {
					ws = append(ws, c.Text)
				}
			}
			out = append(out, strings.Join(ws, " "))
		}
	}
	return out
}

func (r *rev12bRig) change(items int) {
	if items == 0 {
		return
	}
	r.write("main.go", "package main\n\n// changed\n")
	r.reload()
	r.w.codeAction(r.s.h, 0, reviewcomp.ActDismiss)
	r.s.settle()
}

// staysSaid waits out the passing message and reads what a frame paints.
func (r *rev12bRig) staysSaid() string {
	r.w.msgAt = time.Now().Add(-msgFor - time.Hour)
	r.s.frame()
	r.s.c.keep = true
	r.s.c.texts = nil
	r.s.frame()
	return strings.Join(r.s.c.texts, "\n")
}

var rev12bFiles = map[string]string{"main.go": "package main\n"}

// Promise 2: nothing to review and nothing wrong is exactly one line. A
// repository with ignored files (most have some) gets a line of rule text per
// ignored entry instead, with nothing changed.
func TestRev12bNoChangesIsOneLineWithIgnoredFiles(t *testing.T) {
	r := rev12bOpen(t, map[string]string{"main.go": "package main\n", ".gitignore": "node_modules/\n.env\n*.bin\n"}, func(root string) {
		for _, p := range []string{"node_modules/a.js", ".env", "built.bin", "tool.bin"} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, p), []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	})
	if n := len(r.w.ReviewItems()); n != 0 {
		t.Fatalf("premise: %d items", n)
	}
	if got := r.rows(); len(got) != 1 {
		t.Errorf("nothing changed and the pane has %d lines:\n%s", len(got), strings.Join(got, "\n"))
	}
}

// Promise 6: a reload that failed leaves only a passing message: then the
// pane claims its old document as proved complete.
func TestRev12bCouldNotBeBuiltStays(t *testing.T) {
	for _, items := range []int{0, 1} {
		t.Run([]string{"no items", "items"}[items], func(t *testing.T) {
			r := rev12bOpen(t, rev12bFiles, nil)
			r.change(items)
			r.w.mu.Lock()
			r.w.rvRes = &rvResult{err: errors.New("the disk is gone")}
			r.w.mu.Unlock()
			r.s.frame()
			r.s.until("the failure", func() bool { return r.w.rv.err != "" && !r.w.rv.looking })
			said := r.staysSaid()
			if !strings.Contains(said, "could not be built") && !strings.Contains(said, "not reloaded") && !strings.Contains(said, "the disk is gone") {
				cov, _ := r.w.Coverage()
				t.Errorf("a failed reload has no line once its message passed; the coverage is %q and the pane says:\n%s", cov, strings.Join(r.rows(), "\n"))
			}
		})
	}
}

// Promise 6: "changed since loaded" lives in the header alone, and the header
// gives those words up first at ordinary widths.
func TestRev12bChangedSinceLoadedStays(t *testing.T) {
	for _, c := range []struct {
		name  string
		width float32
		items int
	}{{"1100 no items", 1100, 0}, {"1100 items", 1100, 1}, {"800 no items", 800, 0}, {"320 items", 320, 1}} {
		t.Run(c.name, func(t *testing.T) {
			r := rev12bOpen(t, rev12bFiles, nil)
			r.change(c.items)
			r.s.size.X = c.width
			r.w.setFocus(r.s.h, paneRight)
			r.s.settle()
			r.write("late.txt", "late\n")
			r.w.lookAtTree()
			r.s.until("the look", func() bool { return r.w.rv.moved != "" && !r.w.rv.looking })
			if said := r.staysSaid(); !strings.Contains(strings.ToLower(said), "changed since") {
				cov, _ := r.w.Coverage()
				t.Errorf("not painted (the coverage is %q); above the items %q", cov, r.rows()[:1])
			}
		})
	}
}

// Promise 5, the file head of the default view: a tracked, committed file
// whose permission bits changed is not "outside git".
func TestRev12bATrackedFileIsNotOutsideGit(t *testing.T) {
	r := rev12bOpen(t, rev12bFiles, nil)
	if err := os.Chmod(filepath.Join(r.root, "main.go"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.reload()
	if tracked, known := r.w.rv.shown.Facts.Tracked("main.go"); !tracked || !known {
		t.Fatalf("premise: tracked %v, known %v", tracked, known)
	}
	for _, l := range r.rows() {
		if strings.Contains(l, "main.go") && strings.Contains(l, "outside git") {
			t.Errorf("git tracks it and the head says %q", l)
		}
	}
}

// Promise 5 and the attack list's unsaved files: with the person's own edit
// on the screen, unsaved, "No changes yet." is not true.
func TestRev12bNoChangesYetOverUnsavedChanges(t *testing.T) {
	r := rev12bOpen(t, rev12bFiles, nil)
	r.s.driver().Type("// mine, unsaved\n")
	r.s.settle()
	if !r.w.Document().Modified() {
		t.Fatal("premise: nothing unsaved")
	}
	for _, l := range r.rows() {
		if l == "No changes yet." || l == "No changes against the session base yet." {
			t.Errorf("%q beside the person's unsaved change", l)
		}
	}
}

// Promise 6 and R61: More over a tree known to have changed says there are
// no changes, and claims the review complete with no word of withdrawal.
func TestRev12bMoreOverAChangedTreeClaimsNothing(t *testing.T) {
	r := rev12bOpen(t, rev12bFiles, nil)
	r.write("late.txt", "late\n")
	r.w.lookAtTree()
	r.s.until("the look", func() bool { return r.w.rv.moved != "" && !r.w.rv.looking })
	r.w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
	r.s.frame()
	got := r.rows()
	if slices.Contains(got, "No changes against the session base yet.") {
		t.Errorf("the tree changed (%s) and More says there are no changes", r.w.rv.moved)
	}
	all := strings.Join(got, "\n")
	if strings.Contains(all, "complete for an honest, careless agent") && !strings.Contains(all, "WITHDRAWN") {
		t.Errorf("the claim stands unwithdrawn behind More:\n%s", all)
	}
}

type rev12bInk struct {
	testCanvas
	runs []rev12bRun
}

type rev12bRun struct {
	text string
	col  port.Color
}

func (c *rev12bInk) Glyphs(l *port.ShapedLine, from, to int, _ port.Point, col port.Color) {
	if from >= 0 && to <= len(l.Text) && from < to {
		c.runs = append(c.runs, rev12bRun{l.Text[from:to], col})
	}
}

func rev12bPaint(s *surface) []rev12bRun {
	var c rev12bInk
	s.w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, &c, testShaper{W: 8})
	return c.runs
}
