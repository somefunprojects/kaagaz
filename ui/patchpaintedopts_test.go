package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// A patch of the composite painted while a build with other options is
// under way (a hide, an unhide) is made with the painted composite's own
// options (reviewcomp.Source.Patch: "o must be what the shown composite
// was built with"), never the building's: a section row that shows open
// keeps its files' rows until the build ends.

// ppoShape is a snapshot's rows without their IDs: kind, head cells, fold,
// each text's path and text.
func ppoShape(s *reviewcomp.Snapshot) string {
	var b strings.Builder
	for i := 0; i < s.Len(); i++ {
		it := s.Item(i)
		fmt.Fprintf(&b, "%d f=%v", it.Kind, it.Folded)
		if it.Head != nil {
			for _, c := range it.Head.Cells {
				b.WriteString("|" + c.Text)
			}
		}
		if it.Text != nil {
			d := it.Text.Doc
			if d == nil && it.Text.EnsureDoc != nil {
				d = it.Text.EnsureDoc()
			}
			fmt.Fprintf(&b, "|path=%s", it.Text.Path)
			if d != nil {
				b.WriteString("|" + d.Buf.Snapshot().Text().String())
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// ppoSettledIsWhole settles, then checks the composite against the oracle:
// the same document built whole again with the options of now.
func ppoSettledIsWhole(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	ppoSettle(t, w, s)
	got := ppoShape(w.ReviewComposite())
	w.rv.code.doc = nil
	w.refreshCode()
	ppoSettle(t, w, s)
	if want := ppoShape(w.ReviewComposite()); got != want {
		t.Errorf("settled composite differs from a whole build of it:\n%s", ppoDiff(got, want))
	}
}

func ppoSettle(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	s.until("settled", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && !w.bulkFolding() && len(w.rv.code.ticks) == 0 &&
			w.rv.code.doc == w.rv.shown && w.ReviewComposite().Doc == w.rv.shown
	})
	for range 3 {
		s.frame()
	}
}

func ppoDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	var out []string
	for i := 0; i < max(len(al), len(bl)) && len(out) < 6; i++ {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			out = append(out, fmt.Sprintf("row %d:\n  got  %q\n  want %q", i, x, y))
		}
	}
	return strings.Join(out, "\n")
}

// ppoAllShown shows every section and settles.
func ppoAllShown(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	w.hideSection(reviewdoc.SectionGenerated, false)
	w.hideSection(reviewdoc.SectionBinary, false)
	ppoSettle(t, w, s)
	if w.rv.hide != 0 {
		t.Fatalf("premise: hide %v", w.rv.hide)
	}
}

// ppoSlow cuts builds into steps (a build of the rig spans frames).
func ppoSlow(t *testing.T) {
	prev := codeStep
	codeStep = 150
	t.Cleanup(func() { codeStep = prev })
}

// ppoHeads fails for each item of titles with no head in the painted
// composite.
func ppoHeads(t *testing.T, w *Workspace, when string, titles ...string) bool {
	t.Helper()
	all := true
	for _, title := range titles {
		for _, it := range hstItems(w, title) {
			if _, ok := w.ReviewComposite().Head(it.Content); !ok {
				t.Errorf("%s: the painted composite (built with Generated shown) has no head for an item of %s: "+
					"patched with the building's options", when, title)
				all = false
			}
		}
	}
	return all
}

// A hide under way, then a mark: the painted composite keeps the
// Generated files' rows under the open Generated row.
func TestPatchPaintedOptsMarkDuringHide(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	ppoAllShown(t, w, s)
	ppoHeads(t, w, "premise", "gen/g.go", "gen/h.go")
	ppoSlow(t)

	w.hideSection(reviewdoc.SectionGenerated, true)
	if !w.codeBuilding() {
		t.Fatal("premise: the hide's build finished in one slice")
	}
	was := w.rv.shown
	w.markItem(hstItems(w, "gen/g.go")[0])
	ppoAsked(t, w, was, "the mark")
	ppoHeads(t, w, "a mark during a hide's build", "gen/g.go", "gen/h.go")
	ppoSettledIsWhole(t, w, s)
}

// ppoHide begins a hide of Generated that spans frames.
func ppoHide(t *testing.T, w *Workspace) {
	t.Helper()
	w.hideSection(reviewdoc.SectionGenerated, true)
	if !w.codeBuilding() {
		t.Fatal("premise: the hide's build finished in one slice")
	}
}

// ppoAsked fails unless the document shown changed with the build under
// way and its options as the frame's (beginCode's same): beginCode then
// asks patchCode for it.
func ppoAsked(t *testing.T, w *Workspace, was *reviewdoc.Doc, what string) {
	t.Helper()
	if w.rv.shown == was || !w.codeBuilding() || w.rv.code.hide != w.rv.hide {
		t.Fatalf("premise: %s did not reach patchCode (doc changed %v, building %v)", what, w.rv.shown != was, w.codeBuilding())
	}
}

// ppoSessMark ticks it (or unticks it) through the session and shows the
// document (refreshReview), as markItem does past its own gates: reading()
// refuses a person's mark while a build's composite is not of the
// document shown, and autoFold folds it; an agent's tick is the session's.
func ppoSessMark(t *testing.T, w *Workspace, it *reviewdoc.Item, mark bool) {
	t.Helper()
	var err error
	if mark {
		err = w.rv.sess.Mark(it.Content)
	} else {
		err = w.rv.sess.Unmark(it.Content)
	}
	if err != nil {
		t.Fatal(err)
	}
	w.refreshReview()
}

// ppoFramesHeld runs frames until the build ends, checking the Generated
// files' heads before each while the painted composite has Generated
// shown.
func ppoFramesHeld(t *testing.T, w *Workspace, s *surface, when string) {
	t.Helper()
	for i := 0; w.codeBuilding(); i++ {
		if i > 400 {
			t.Fatalf("%s: the build did not end in 400 frames", when)
		}
		if !w.rv.code.shown.Hide.Has(reviewdoc.SectionGenerated) &&
			!ppoHeads(t, w, fmt.Sprintf("%s, frame %d", when, i), "gen/g.go", "gen/h.go") {
			return
		}
		s.frame()
	}
}

// An agent's tick (the session's) of gen/h.go during a hide's build, and
// a second tick, of g1, on a row the first patch dropped on editor.
func TestPatchPaintedOptsTicksDuringHide(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	ppoAllShown(t, w, s)
	ppoSlow(t)
	ppoHide(t, w)
	was := w.rv.shown
	ppoSessMark(t, w, hstItems(w, "gen/h.go")[0], true)
	ppoAsked(t, w, was, "the agent's tick")
	ppoHeads(t, w, "an agent's tick during a hide's build", "gen/g.go", "gen/h.go")
	was = w.rv.shown
	ppoSessMark(t, w, hstItems(w, "gen/g.go")[1], true)
	ppoAsked(t, w, was, "the second tick")
	ppoHeads(t, w, "a second tick during a hide's build", "gen/g.go", "gen/h.go")
	ppoFramesHeld(t, w, s, "after two ticks")
	ppoSettledIsWhole(t, w, s)
	if open := hstOpen(w); len(open) == 0 {
		t.Log("all ticked") // only a premise of shape; the ticks' facts are the session's
	}
}

// Unhide during the hide's build, then a mark; two hides in a row, then
// a mark: the painted composite keeps its rows, and the end is a whole
// build of the latest.
func TestPatchPaintedOptsUnhideAndTwoHides(t *testing.T) {
	for _, tc := range []struct {
		name string
		then func(w *Workspace)
	}{
		{"unhide", func(w *Workspace) { w.hideSection(reviewdoc.SectionGenerated, false) }},
		{"two hides", func(w *Workspace) { w.hideSection(reviewdoc.SectionBinary, true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, s := hstRig(t)
			w := l.W
			ppoAllShown(t, w, s)
			ppoSlow(t)
			ppoHide(t, w)
			tc.then(w)
			w.markItem(hstItems(w, "gen/g.go")[0])
			ppoHeads(t, w, tc.name+", then a mark", "gen/g.go", "gen/h.go")
			ppoFramesHeld(t, w, s, tc.name)
			ppoSettledIsWhole(t, w, s)
		})
	}
}

// ppoFits cuts builds into steps a file's patch fits in (ppoRig).
func ppoFits(t *testing.T) {
	prev := codeStep
	codeStep = 4000
	t.Cleanup(func() { codeStep = prev })
}

// A mark during a hide's build where a file's patch fits the slice
// (ppoRig): the painted composite keeps the Generated rows; patched in,
// it is what a whole build of that document with Generated shown makes
// (the heads' counts, the section's and the files', with the rows);
// refused, it stays of the document it was built from.
func TestPatchPaintedOptsBigRigMarkDuringHide(t *testing.T) {
	l, s := ppoRig(t, 20)
	w := l.W
	ppoFits(t)
	ppoHide(t, w)
	before := w.rv.shown
	w.markItem(hstItems(w, "gen/g.go")[0])
	if !w.codeBuilding() {
		t.Fatal("premise: the build ended at the mark")
	}
	ppoHeads(t, w, "a mark during a hide's build", "gen/g.go", "gen/h.go")
	painted := w.ReviewComposite()
	shape := ppoShape(painted)
	ppoFramesHeld(t, w, s, "after the mark")
	ppoSettledIsWhole(t, w, s)
	switch painted.Doc {
	case before: // refused: shown when the build ends
	case w.rv.shown:
		w.hideSection(reviewdoc.SectionGenerated, false)
		ppoSettle(t, w, s)
		w.rv.code.doc = nil
		w.refreshCode()
		ppoSettle(t, w, s)
		if want := ppoShape(w.ReviewComposite()); shape != want {
			t.Errorf("patched during the hide's build differs from a whole build with Generated shown:\n%s", ppoDiff(shape, want))
		}
	default:
		t.Errorf("painted during the hide's build: a document neither before nor after the mark")
	}
}

// A mark every frame while a hide's build runs: the build still ends (a
// patch does not restart it each time: maxRestarts), and the painted
// composite keeps its rows meanwhile.
func TestPatchPaintedOptsMarksEveryFrame(t *testing.T) {
	l, s := ppoRig(t, 20)
	w := l.W
	ppoFits(t) // a tick's patch fits a slice: with none fitting, each build's end begins one of the newer document
	// how many frames a hide's build takes alone
	ppoHide(t, w)
	alone := 0
	for ; w.codeBuilding(); alone++ {
		s.frame()
	}
	w.hideSection(reviewdoc.SectionGenerated, false)
	ppoSettle(t, w, s)

	ppoHide(t, w)
	it := hstItems(w, "a/a.go")[0]
	frames := 0
	for ; w.codeBuilding(); frames++ {
		if frames > 4*(alone+1)+8 {
			t.Fatalf("the build did not end in %d frames with a mark each frame (alone: %d)", frames, alone)
		}
		was := w.rv.shown
		ppoSessMark(t, w, it, frames%2 == 0) // ticked, unticked: a new document each frame
		ppoAsked(t, w, was, fmt.Sprintf("the mark at frame %d", frames))
		if !w.rv.code.shown.Hide.Has(reviewdoc.SectionGenerated) &&
			!ppoHeads(t, w, fmt.Sprintf("mark at frame %d", frames), "gen/g.go", "gen/h.go") {
			break
		}
		s.frame()
	}
	ppoSettledIsWhole(t, w, s)
}

// A fold of a file during a hide's build (FoldFile, patched with
// codeOptions): the painted composite keeps the Generated rows. Not red
// on editor: Source.FoldFile refuses while a build is under way, and the
// fold waits for a whole build.
func TestPatchPaintedOptsFoldDuringHide(t *testing.T) {
	for _, title := range []string{"a/a.go", "gen/g.go"} {
		t.Run(title, func(t *testing.T) {
			l, s := hstRig(t)
			w := l.W
			ppoAllShown(t, w, s)
			ppoSlow(t)
			ppoHide(t, w)
			w.foldFile(true, title)
			ppoHeads(t, w, "a fold during a hide's build", "gen/h.go")
			ppoFramesHeld(t, w, s, "a fold")
			ppoSettledIsWhole(t, w, s)
		})
	}
}

// ppoRig is hstRig with extra Code files (b/bNN.go, one item each)
// before the Generated ones: a whole build spans frames where one
// file's patch fits a slice (ppoFits).
func ppoRig(t *testing.T, extra int) (*Loop, *surface) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{
		"open.txt": "open\n",
		"gen/g.go": hstGen + "func g0() int {\n\treturn 1\n}\n\nfunc g1() int {\n\treturn 1\n}\n",
		"gen/h.go": hstGen + "func h0() int {\n\treturn 1\n}\n",
		"a/a.go":   "package a\n\nfunc a0() int {\n\treturn 1\n}\n",
	}
	for i := range extra {
		files[fmt.Sprintf("b/b%02d.go", i)] = fmt.Sprintf("package b\n\nfunc b%02d() int {\n\treturn 1\n}\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if name != "open.txt" {
			fcWrite(t, root, name, strings.ReplaceAll(text, "return 1", "return 2"))
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt",
		Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.until("the review loaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.shown != nil && len(w.rv.shown.Items) >= 4+extra &&
			w.rv.code.doc == w.rv.shown
	})
	w.setFocus(s.h, paneRight)
	ppoAllShown(t, w, s)
	return l, s
}

// A reload landing during a hide's build (an agent's write to a/a.go):
// the painted composite keeps the Generated rows until the build ends.
// Not red on editor: Source.PatchReload refuses while a build is under
// way, and the reload waits for it.
func TestPatchPaintedOptsReloadDuringHide(t *testing.T) {
	l, s := ppoRig(t, 40)
	w := l.W
	ppoFits(t)
	ppoHide(t, w)
	was := w.rv.shown
	fcWrite(t, w.cfg.Root, "a/a.go", "package a\n\nfunc a0() int {\n\treturn 3\n}\n")
	w.reviewDirty.Store(true) // as a write's watcher marks it: a reload that is patched (PlanReload), not cmd-R's whole one
	// the load lands by poll alone: no frame, so no slice of the build
	for end := time.Now().Add(20 * time.Second); w.rv.shown == was; {
		if time.Now().After(end) || !w.codeBuilding() {
			t.Fatalf("premise: the reload did not land during the hide's build (building %v)", w.codeBuilding())
		}
		w.poll(s.h)
		time.Sleep(2 * time.Millisecond)
	}
	ppoHeads(t, w, "a reload landed during a hide's build", "gen/g.go", "gen/h.go")
	ppoFramesHeld(t, w, s, "after the reload")
	// not checked against a whole build: the disk's notices on a/a.go land
	// when they land (a whole build later sees more), on editor alike
	ppoSettle(t, w, s)
}

// An unsaved edit of a hidden section's file (gen/g.go, Generated hidden)
// begins a build that shows it (Unsaved); a mark during that build
// patches the painted composite, which was built with it hidden: no row
// of gen/g.go comes into it before the build ends, and the end shows it.
func TestPatchPaintedOptsMarkDuringUnsavedBuild(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab open", func() bool { return w.tabs["gen/g.go"] != nil })
	ppoSettle(t, w, s)
	if !w.rv.hide.Has(reviewdoc.SectionGenerated) {
		t.Fatal("premise: Generated shown")
	}
	ppoSlow(t)
	tb := w.tabs["gen/g.go"]
	bs := tb.doc.Buf.Snapshot()
	text := bs.Text().String()
	at := strings.Index(text, "return 2")
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: at, End: at + len("return 2"), Text: "return 9"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	for i := 0; !w.codeBuilding(); i++ {
		if i > 50 {
			t.Fatal("premise: the unsaved edit began no build")
		}
		s.frame()
	}
	if len(w.rv.code.shown.Unsaved) != 0 {
		t.Fatalf("premise: the painted composite shows unsaved %v", w.rv.code.shown.Unsaved)
	}
	w.markItem(hstItems(w, "a/a.go")[0])
	for _, it := range hstItems(w, "gen/g.go") {
		if _, ok := w.ReviewComposite().Head(it.Content); ok && w.codeBuilding() && len(w.rv.code.shown.Unsaved) == 0 {
			t.Errorf("a mark during the unsaved edit's build: the painted composite (built with gen/g.go hidden) shows a head of it")
		}
	}
	ppoSettle(t, w, s)
	if _, ok := w.ReviewComposite().Head(hstItems(w, "gen/g.go")[0].Content); !ok {
		t.Errorf("settled: the unsaved gen/g.go is not shown")
	}
	ppoSettledIsWhole(t, w, s)
}

// The long form of the claim toggled (a build of another ClaimMore: the
// item rows say what is behind More, hunk heads), then an agent's tick
// patched in: the painted composite stays of one form, never an item in
// the long form under the short banner.
func TestPatchPaintedOptsTickDuringClaimToggle(t *testing.T) {
	l, s := ppoRig(t, 20)
	w := l.W
	ppoFits(t)
	count := func() int { return strings.Count(ppoShape(w.ReviewComposite()), "|why: ") }
	short := count()
	w.codeAction(s.h, 0, reviewcomp.ActClaim)
	if !w.codeBuilding() || !w.rv.long {
		t.Fatal("premise: the long form's build finished in one slice")
	}
	was := w.rv.shown
	ppoSessMark(t, w, hstItems(w, "a/a.go")[0], true)
	if w.rv.shown == was || !w.codeBuilding() {
		t.Fatal("premise: the tick did not come during the build")
	}
	if w.rv.code.shown.ClaimMore == claim.More {
		if got := count(); got != short {
			t.Errorf("painted in the short form during the long form's build: %d rows of the long form's notes, want %d", got, short)
		}
	}
	ppoSettle(t, w, s)
	if count() <= short {
		t.Errorf("premise: the long form adds no notes (%d, short %d)", count(), short)
	}
}
