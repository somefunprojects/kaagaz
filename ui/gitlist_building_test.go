package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// The review's file list while the diffs build (design note
// review-preview-2026-11-28, FALLBACK): git's list with its one building
// line, and the review text (kgz review text: Control.Show, AsText) as
// git's paths marked list only, until the document is ready; then the
// review, as before.

// ctlText is the review text as kgz review text asks for it (every page),
// the frames running meanwhile.
func (r *gitRig) ctlText() string {
	r.t.Helper()
	ctl := NewControl(r.w, wire.NewHub(nil))
	done := make(chan error, 1)
	var text string
	go func() {
		var err error
		text, _, err = allPages(context.Background(), ctl, 1<<20)
		done <- err
	}()
	r.s.until("kgz review text", func() bool {
		select {
		case err := <-done:
			if err != nil {
				r.t.Fatal(err)
			}
			return true
		default:
			return false
		}
	})
	return text
}

// building checks the pane shows git's list with the building line and
// the text (both forms) is git's list marked list only, naming want.
func (r *gitRig) building(what string, want ...string) {
	r.t.Helper()
	r.s.until(what+": git's list", func() bool { return r.w.GitListShown() >= 0 })
	r.s.frame()
	if all := strings.Join(r.s.c.texts, "\n"); !strings.Contains(all, gitBuilding) {
		r.t.Fatalf("%s: the pane has no building line:\n%s", what, all)
	}
	r.w.rv.textDirty = true
	for form, txt := range map[string]string{"probe": r.w.ReviewText(), "control": r.ctlText()} {
		if !strings.HasPrefix(txt, listOnly+": ") {
			r.t.Fatalf("%s (%s): the text is not marked %q: %q", what, form, listOnly, txt)
		}
		for _, p := range want {
			if !strings.Contains(txt, p) {
				r.t.Errorf("%s (%s): the text does not name %q:\n%s", what, form, p, txt)
			}
		}
	}
	if r.w.rv.shown != nil {
		r.t.Fatalf("%s: the review was shown before the release: the test proves nothing", what)
	}
}

// built releases the load and checks the review replaced the list: no
// building line, no list-only text, the review's own text.
func (r *gitRig) built(what string) string {
	r.t.Helper()
	r.release()
	r.s.settle()
	if r.w.gitUp() || r.w.rv.shown == nil {
		r.t.Fatalf("%s: the review did not replace git's list (up %v, shown %v)", what, r.w.gitUp(), r.w.rv.shown != nil)
	}
	if all := strings.Join(r.s.c.texts, "\n"); strings.Contains(all, gitBuilding) {
		r.t.Fatalf("%s: the building line stayed after the swap:\n%s", what, all)
	}
	probe, ctl := r.w.ReviewText(), r.ctlText()
	for form, txt := range map[string]string{"probe": probe, "control": ctl} {
		if strings.Contains(txt, "list only") || strings.Contains(txt, "still building") {
			r.t.Fatalf("%s (%s): the text still says list only:\n%s", what, form, txt)
		}
	}
	if probe != ctl {
		r.t.Fatalf("%s: the control's text is not the review's:\n%q\n%q", what, ctl, probe)
	}
	return probe
}

func TestGitListBuildingLineAndTextThenTheReview(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	r.building("first load", Sample, "modified")
	if txt := r.built("after"); !strings.Contains(txt, "// agent") {
		t.Fatalf("the review text has no diff:\n%s", txt)
	}
}

// cmd-R while the list shows: the list and its text stay until the
// review comes; then the review.
func TestGitListBuildingReloadDuringTheBuild(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	r.building("before cmd-R", Sample)
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.frame()
	r.building("after cmd-R", Sample)
	r.built("after cmd-R")
}

// An agent writes a file while the list shows (the auto reload): the
// review that comes has the write.
func TestGitListBuildingAgentWriteDuringTheBuild(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	r.building("before the write", Sample)
	writeFile(t, r.root, "late.go", "package late\n")
	r.s.frame()
	r.building("after the write")
	// as editor does: the review that comes says it is withdrawn, or has
	// the write; a reload has it
	if txt := r.built("after the write"); !strings.Contains(txt, "late.go") && !strings.Contains(txt, "WITHDRAWN") {
		t.Fatalf("the agent's write is neither in the review nor said:\n%s", txt)
	}
	r.w.Run(r.s.h, CmdReviewReload)
	r.s.settle()
	r.w.rv.textDirty = true
	if txt := r.w.ReviewText(); !strings.Contains(txt, "late.go") {
		t.Fatalf("the agent's write is not in the reloaded review:\n%s", txt)
	}
}

// The review tab closed while the list shows and opened again: the list
// and its text again, then the review.
func TestGitListBuildingTabClosedAndReopened(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	r.building("before close", Sample)
	w.closeReview(s.h, w.whereIs(w.reviewTab()), w.reviewTab())
	s.frame()
	if w.reviewTab() != nil {
		t.Fatal("the review tab did not close")
	}
	w.Run(s.h, CmdReviewPane)
	s.frame()
	r.building("reopened", Sample)
	r.built("reopened")
}

// No change since the base: git's list of no files, marked list only;
// then the review's "no changes".
func TestGitListBuildingEmptyChangeSet(t *testing.T) {
	r := newGitRig(t, nil, nil)
	r.building("empty")
	if txt := r.ctlText(); txt != listOnly+": 0 files, as git reports them\n" {
		t.Fatalf("empty: %q", txt)
	}
	r.built("empty")
}

// git missing: no list, the text as editor gave it before (no list-only
// line); then no review, one plain line naming git (R104; R117 B 3b: the
// review's list is git's, manager 2026-12-06).
func TestGitListBuildingGitMissing(t *testing.T) {
	gitIsolate(t)
	t.Setenv("PATH", t.TempDir())
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	s.until("git's error", func() bool { return w.rv.git.err != "" })
	s.frame()
	if w.gitUp() {
		t.Fatal("a list with no git")
	}
	if txt := r.ctlText(); strings.Contains(txt, "list only") || txt != reviewEmpty {
		t.Fatalf("no git: %q", txt)
	}
	r.release()
	s.settle()
	if w.rv.shown != nil || !strings.Contains(w.ReviewText(), "git was not found") {
		t.Fatalf("no git: a review, or no line saying so: %q", w.ReviewText())
	}
}

// Paths that are not ASCII, and one git would quote: named as the pane
// names them.
func TestGitListBuildingNonASCIIPaths(t *testing.T) {
	r := newGitRig(t, map[string]string{"ünï/文件.go": "package x\n", "sp ace/a\"q.go": "package y\n"}, func(root string) {
		writeFile(t, root, Sample, SampleText+"// agent\n")
		writeFile(t, root, "ünï/文件.go", "package x\n// agent\n")
		writeFile(t, root, "sp ace/a\"q.go", "package y\n// agent\n")
	})
	r.building("non-ASCII", "ünï/文件.go", "sp ace/a\"q.go")
	txt := r.ctlText()
	if strings.Contains(txt, `\346`) || strings.Contains(txt, `"ünï`) {
		t.Fatalf("a path is in git's quoted form:\n%s", txt)
	}
	r.built("non-ASCII")
}

// A narrow pane: the building line is cut short inside its row (a head row
// is one line); the rows below start under it, never over it.
func TestGitListBuildingNarrow(t *testing.T) {
	r := newGitRig(t, nil, func(root string) { writeFile(t, root, Sample, SampleText+"// agent\n") })
	w, s := r.w, r.s
	r.building("wide", Sample)
	s.size = port.Point{X: 220, Y: 800}
	w.Run(s.h, CmdReviewPane)
	s.frame()
	s.frame()
	l := w.rv.git.list
	note, ok := l.ItemRect(view.ItemID(1))
	if !ok {
		t.Fatal("the note row is not laid out")
	}
	next, ok := l.ItemRect(view.ItemID(2))
	if !ok {
		t.Fatal("the row under the note is not laid out")
	}
	if next.Min.Y < note.Max.Y {
		t.Fatalf("the row under the note overlaps it: note %v, next %v", note, next)
	}
	// the note is painted whole, or cut short with an ellipsis (a head
	// row is one line), never past its row
	whole := w.rv.git.src.said
	cut := false
	for _, p := range s.c.texts {
		if p == whole {
			cut = true
			break
		}
		if pre, ok := strings.CutSuffix(p, "…"); ok && pre != "" && strings.HasPrefix(whole, pre) {
			cut = true
			break
		}
	}
	if !cut {
		t.Fatalf("the note is neither whole nor cut short at %v:\n%q", s.size, s.c.texts)
	}
	r.built("narrow")
}
