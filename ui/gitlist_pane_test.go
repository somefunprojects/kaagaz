package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/internal/work"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/gitlist"
	"github.com/somefunprojects/kaagaz/view"
)

// gitRig is a scratch workspace with a held first load: git's list shows
// until release.
type gitRig struct {
	t       *testing.T
	root    string
	l       *Loop
	w       *Workspace
	s       *surface
	release func()
}

func gitIsolate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
}

func newGitRig(t *testing.T, files map[string]string, change func(root string)) *gitRig {
	t.Helper()
	gitIsolate(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	all := ScratchFiles("")
	for k, v := range files {
		all[k] = v
	}
	head, err := NewScratchWorkspace(root, all)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(root)
	}
	hold := make(chan struct{})
	was := testHookTreeRead
	testHookTreeRead = func() { <-hold }
	r := &gitRig{t: t, root: root}
	released := false
	r.release = func() {
		if !released {
			released = true
			close(hold)
		}
	}
	t.Cleanup(func() { r.release(); testHookTreeRead = was })
	l, err := OpenLoop(LoopOptions{Root: root, Base: head, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.release(); l.Close() })
	r.l, r.w = l, l.W
	r.s = newSurface(t, l.W)
	r.s.c.keep = true
	return r
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := testgit.Command("", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (r *gitRig) rowID(path string) uint64 {
	for id, row := range r.w.rv.git.src.rows {
		if row.path == path {
			return uint64(id)
		}
	}
	r.t.Fatalf("no git row %q", path)
	return 0
}

// The list shows before the first document, with its rows; review keys
// refuse on it; a file opens from a row and keeps the keys across the
// swap; the swap waits for a frame with no press; then the pane is the
// review, whole, and git's list is gone.
func TestGitListBeforeTheReview(t *testing.T) {
	r := newGitRig(t, map[string]string{"old/name.go": "package old\n\nfunc A() {}\n", "docs/guide.md": "# g\n"}, func(root string) {
		writeFile(t, root, Sample, SampleText+"// agent\n")
		runGit(t, root, "mv", "old/name.go", "old/renamed.go")
		writeFile(t, root, "docs/guide.md", "# g\nmore\n")
		writeFile(t, root, "scratch/a.txt", "a\n")
		writeFile(t, root, "scratch/b.txt", "b\n")
		inner := filepath.Join(root, "vendored")
		if err := os.MkdirAll(inner, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, inner, "init", "-q")
		writeFile(t, root, "vendored/x.go", "package x\n")
	})
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	if n := w.GitListShown(); n != 5 {
		t.Fatalf("git's list has %d files, want 5: %v", n, w.rv.git.src.rows)
	}
	all := strings.Join(s.c.texts, "\n")
	for _, want := range []string{gitBuilding, "Code", "Docs", Sample, "renamed.go", "old/name.go →", "scratch/", "2 files, not added to git", "vendored/", "a repository of its own, not walked"} {
		if !strings.Contains(all, want) {
			t.Errorf("the pane does not show %q:\n%s", want, all)
		}
	}
	if w.CodeView() || w.focusedCode() != nil {
		t.Fatal("git's list is a code view")
	}
	// the text lists git's files at once, marked list only
	if txt := w.ReviewText(); !strings.HasPrefix(txt, listOnly+": 5 files, as git reports them\n") || !strings.Contains(txt, "  old/name.go → old/renamed.go renamed") || !strings.Contains(txt, "vendored/") || !strings.Contains(txt, "\nCode") {
		t.Fatalf("review text %q", txt)
	}
	// review keys refuse on the list
	w.Run(s.h, CmdReviewPane)
	s.frame()
	if !w.gitFocused() {
		t.Fatalf("the keys are not on git's list (focus %v)", w.keysRole())
	}
	for _, id := range []string{CmdComment, CmdMarkReviewed, CmdFoldClose, CmdItemNext} {
		w.say("")
		if !w.Run(s.h, id) || w.Message() != gitRefusal {
			t.Errorf("%s on git's list: %q", id, w.Message())
		}
	}
	// a reload while the list shows: the list stays, git is not asked again
	gen := w.rv.git.gen
	w.Run(s.h, CmdReviewReload)
	for i := 0; i < 5; i++ {
		s.frame()
	}
	if !w.gitUp() || w.rv.git.gen != gen || w.rv.git.running {
		t.Fatalf("after a reload: up %v gen %d→%d running %v", w.gitUp(), gen, w.rv.git.gen, w.rv.git.running)
	}
	// a press on a folder row says why; on a file row opens it
	w.gitPress(s.h, view.ItemID(r.rowID("scratch/")))
	if !strings.Contains(w.Message(), ": folder") {
		t.Fatalf("folder row: %q", w.Message())
	}
	w.gitPress(s.h, view.ItemID(r.rowID("docs/guide.md")))
	s.until("the file opens", func() bool { return w.focusIs(kindFile) && w.cur.path == "docs/guide.md" })

	// the swap waits for a frame with no press
	r.release()
	for i := 0; i < 2000 && (w.rv.code.doc == nil || w.firstBuild()); i++ {
		w.rv.git.pressed = true
		s.frame()
	}
	if w.rv.code.doc == nil || w.firstBuild() {
		t.Fatal("the review was not built")
	}
	// a press in the review pane holds it one frame, never more (round 2:
	// presses do not starve the swap): a press before every frame, and the
	// swap comes within two frames of the build, after waiting once
	for i := 0; i < 2 && w.gitUp(); i++ {
		w.rv.git.pressed = true
		s.frame()
	}
	if !w.rv.git.waited {
		t.Fatal("the swap did not wait a frame for a press")
	}
	if w.gitUp() || w.rv.code.doc == nil {
		t.Fatalf("no swap: git up %v, code view %v", w.gitUp(), w.CodeView())
	}
	s.settle()
	if !w.focusIs(kindFile) || w.cur.path != "docs/guide.md" {
		t.Fatalf("the file opened from the list lost the keys: %v %q", w.keysRole(), w.cur.path)
	}
	// the place carried: the file pressed is at the review's top
	if id, ok := w.rv.code.list.ReaderRow(); ok {
		if it := w.rv.code.src.Current().ItemOf(id); it == nil || it.NewPath != "docs/guide.md" {
			t.Errorf("the review's top row is not the file pressed: %+v", it)
		}
	}
	// (a) the file picked is selected: when the review gets the keys, the
	// caret is on its head, on screen, as a step to it puts it
	w.Run(s.h, CmdReviewPane)
	s.frame()
	s.frame()
	hd, ok := w.headWithCaret()
	if it := w.rv.code.src.Current().ItemOf(hd); !ok || it == nil || it.NewPath != "docs/guide.md" {
		t.Fatalf("the caret is not on the picked file's head: %v %+v", ok, it)
	}
	if _, on := w.aimHead(); !on || w.aimed() == nil {
		t.Fatal("the picked head is not in view with the caret")
	}
	// the list gone, a press holds nothing (gitHeard)
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: 1, Y: 1}})
	if w.rv.git.pressed {
		t.Error("a press after the swap is noted for a swap that is over")
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: 1, Y: 1}})
	// gone for the session: a reload does not bring it back
	w.Run(s.h, CmdReviewReload)
	s.settle()
	if w.gitUp() || w.rv.git.running {
		t.Fatal("git's list came back after the review")
	}
}

// git missing: no review, and one line says so (R104; R117 B 3b: the
// review's list is git's, manager 2026-12-06).
func TestGitListGitMissing(t *testing.T) {
	gitIsolate(t)
	t.Setenv("PATH", t.TempDir())
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	s.until("git's line", func() bool { return w.rv.git.err != "" })
	if !strings.Contains(w.reviewNoteText(), "git's file list is not shown") || w.gitUp() {
		t.Fatalf("note %q", w.reviewNoteText())
	}
	r.release()
	s.settle()
	if w.rv.shown != nil || w.gitUp() || !strings.Contains(w.ReviewText(), "git was not found") {
		t.Fatalf("shown %v, review text %q", w.rv.shown != nil, w.ReviewText())
	}
}

// git hanging: no wait on the UI; the hung git is stopped, and the review
// is one plain line once git's call ends (R104; R117 B 3b: no review
// without git's list, manager 2026-12-06).
func TestGitListGitHangs(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIsolate(t)
	t.Setenv("PATH", bin)
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	s.until("git asked", func() bool { return w.rv.git.running })
	r.release()
	s.settle() // Busy holds while git runs: settle ends only once it was stopped
	if w.rv.shown != nil || w.rv.err == "" || w.gitUp() || w.rv.git.running {
		t.Fatalf("shown %v, error %q, git up %v running %v", w.rv.shown != nil, w.rv.err, w.gitUp(), w.rv.git.running)
	}
}

// The list is of the whole repository, as the review loads it, from a
// root below the top.
func TestGitListFromBelowTheTop(t *testing.T) {
	gitIsolate(t)
	root := filepath.Join(t.TempDir(), "ws")
	if _, err := NewScratchWorkspace(root, map[string]string{"a/x.go": "package a\n", "b/y.go": "package b\n"}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "a/x.go", "package a\n// 1\n")
	writeFile(t, root, "b/y.go", "package b\n// 2\n")
	src, err := buildGitList(context.Background(), filepath.Join(root, "a"), "", nil)
	if err != "" {
		t.Fatal(err)
	}
	var got []string
	for _, r := range src.rows {
		got = append(got, r.path)
	}
	if src.files != 2 || len(got) != 2 {
		t.Fatalf("rows %v", got)
	}
}

// R102: a frame's work while git's list shows does not grow with its
// rows: 5,000 and 50,000 rows, scrolled the same (both past the list's
// height slice, view.heightSlice, which bounds what a frame measures).
func TestGitListFrameWorkIsFlat(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	measure := func(n int) work.Counts {
		res := &gitlist.Result{}
		for i := 0; i < n; i++ {
			res.Rows = append(res.Rows, gitlist.Row{Path: fmt.Sprintf("pkg%03d/file%05d.go", i%300, i), Status: gitlist.Modified, Counted: true, Added: i, Deleted: 1})
		}
		src := gitItems(res, func(p string) (string, string) { return p, "" })
		w.rv.git.list.Close()
		w.showGitList(src)
		s.frame()
		work.Start()
		for i := 0; i < 20; i++ {
			w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: 900, Y: 400}, Delta: port.Point{Y: 120}})
			s.frame()
		}
		return work.Stop()
	}
	small, big := measure(5000), measure(50000)
	for k := range small {
		if big[k] > small[k]+small[k]/4+50 {
			t.Errorf("%s: %d a call at 5000 rows, %d at 50000", work.Names[k], small[k], big[k])
		}
	}
	if w.GitListShown() != 50000 {
		t.Fatalf("shown %d", w.GitListShown())
	}
}

// The review tab closed while git runs: git is stopped (nothing runs for
// a review off the screen); shown again with no document, it is asked
// again.
func TestGitListTabClosedAndReopened(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIsolate(t)
	t.Setenv("PATH", bin)
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	s.until("git asked", func() bool { return w.rv.git.running })
	gen := w.rv.git.gen
	w.closeReview(s.h, w.whereIs(w.reviewTab()), w.reviewTab())
	s.frame()
	if w.reviewTab() != nil || w.rv.git.running || w.rv.git.asked {
		t.Fatalf("closed: tab %v running %v asked %v", w.reviewTab() != nil, w.rv.git.running, w.rv.git.asked)
	}
	w.Run(s.h, CmdReviewPane)
	s.until("git asked again", func() bool { return w.rv.git.running && w.rv.git.gen > gen })
	r.release()
	s.settle()
	// no review without git's list: one plain line (R104; R117 B 3b,
	// manager 2026-12-06)
	if w.rv.shown != nil || w.rv.err == "" || w.gitUp() || w.rv.git.running {
		t.Fatalf("reopened: shown %v, error %q, git up %v running %v", w.rv.shown != nil, w.rv.err, w.gitUp(), w.rv.git.running)
	}
}

// The load fails while the list shows: the list stays and its first row
// says so (it no longer says the diffs are loading).
func TestGitListLoadFailsAfterTheList(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	s.until("git's list", func() bool { return w.GitListShown() >= 0 })
	w.rv.err = "the disk said no" // as poll sets it from a failed load
	s.frame()
	if !w.gitUp() {
		t.Fatal("the list went")
	}
	all := strings.Join(s.c.texts, "\n")
	if !strings.Contains(all, "The review could not be built: the disk said no") || strings.Contains(all, gitBuilding) {
		t.Fatalf("the pane:\n%s", all)
	}
	w.rv.err = ""
	s.frame()
	if all := strings.Join(s.c.texts, "\n"); !strings.Contains(all, gitBuilding) {
		t.Fatalf("after the error cleared:\n%s", all)
	}
}
