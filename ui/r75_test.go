package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/reviewdoc/docview"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// R75 as ruling R81 leaves it: when the review's one run-time check fails
// the pane says so in exactly one line (claim.NotCovered) and blocks
// nothing; a tick is a tick (R115: marks no longer count as not read).

// faults makes the checks of the builds that follow fail, through the
// session the pane itself rebuilds from: an item left out of the document
// (a change in no item), or an item twice (a change in two).
type faults struct {
	kind atomic.Int32
}

const (
	faultNone int32 = iota
	faultDoc
	faultBoth
)

var faultNames = map[int32]string{faultDoc: "a change in no item", faultBoth: "a change in two items"}

func (f *faults) install(t *testing.T, w *Workspace, l *ledger.Ledger) {
	t.Helper()
	sess, err := reviewdoc.Open(w.cfg.Marks, l, reviewdoc.Options{
		Lens: func(ranked []*reviewdoc.Item) []*reviewdoc.Item {
			out := slices.Clone(ranked)
			switch k := f.kind.Load(); {
			case k == faultDoc && len(out) > 0:
				out = out[:len(out)-1]
			case k == faultBoth && len(out) > 0:
				out = append(out, out[0])
			}
			return out
		}})
	if err != nil {
		t.Fatal(err)
	}
	w.rv.sess = sess
	w.rv.src = docview.NewFlat(sess.Doc)
	w.mu.Lock()
	w.rv.byCalls, w.rv.sessCalls = false, false // laid out by its own lens: no relayout replaces it
	w.mu.Unlock()
}

type proofRig struct {
	*foldRig
	f *faults
}

func newProofRig(t *testing.T) *proofRig {
	r := &proofRig{threeItems(t, -1), &faults{}}
	r.f.install(t, r.w, r.w.rv.load)
	r.w.refreshReview()
	r.frames()
	return r
}

func (r *proofRig) loadWith(kind int32) {
	r.t.Helper()
	r.f.kind.Store(kind)
	r.reload()
}

// proofWord is a word of the deleted proofs, never said (ruling R81).
var proofWord = regexp.MustCompile(`(?i)prove|provabl|complete`)

// claimed is what the pane claims before any frame: from the build on.
func (r *proofRig) claimed(failing bool, when string) {
	r.t.Helper()
	w := r.w
	if d := w.rv.shown; d == nil || d.Complete() == failing {
		r.t.Fatalf("%s: the check failed is not %v", when, failing)
	}
	cov, col := w.Coverage()
	if proofWord.MatchString(cov) || failing != (col == w.th.Removed) {
		r.t.Errorf("%s: the header says %q in %v", when, cov, col)
	}
	// R115 restated: a tick counts while the check fails (it counted as
	// not read, R81's Held); the summary says the check failed.
	if s := w.Summary(); s.Complete == failing {
		r.t.Errorf("%s: the summary %+v", when, s)
	}
	snap := w.ReviewComposite()
	warned := 0
	for i := range snap.Len() {
		n := snap.Item(i)
		if n.Head == nil {
			continue
		}
		if headWords(n.Head) == claim.NotCovered {
			warned++
		} else if proofWord.MatchString(headWords(n.Head)) {
			r.t.Errorf("%s: a row says %q", when, headWords(n.Head))
		}
		// A mark control shows reviewed only for an item that is reviewed
		// now, never while the check fails (what compcheck held).
		it := snap.ItemOf(n.ID)
		if n.Head.Kind != view.HeadItem || it == nil {
			continue
		}
		m := n.Head.Cells[0]
		if m.Role != view.CellMark || m.Action != reviewcomp.ActMark || (m.Mark == view.MarkDone) != (it.State == reviewdoc.Reviewed && !snap.Drifted(it.Content)) {
			r.t.Errorf("%s: the mark control %+v of an item %v", when, m, it.State)
		}
	}
	if want := map[bool]int{false: 0, true: 1}[failing]; warned != want {
		r.t.Errorf("%s: %d warning lines, want %d", when, warned, want)
	}
}

// painted is what a frame paints of it: the warning's words where its row
// is in view, and never a proof word.
func (r *proofRig) painted(failing bool, when string) {
	r.t.Helper()
	w, s := r.w, r.s
	s.c.keep = true
	s.frame()
	s.c.texts = s.c.texts[:0]
	w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 2}, s.c, testShaper{W: 8})
	r.claimed(failing, when)
	all := strings.Join(s.c.texts, " ")
	if proofWord.MatchString(all) {
		r.t.Errorf("%s: painted a proof word: %q", when, proofWord.FindString(all))
	}
	if !visible(w.reviewRect()) {
		return
	}
	snap := w.ReviewComposite()
	for _, id := range w.ReviewList().Visible() {
		if i := headIndex(snap, id); i >= 0 && snap.Item(i).Head != nil && headWords(snap.Item(i).Head) == claim.NotCovered && !strings.Contains(all, "Check") {
			r.t.Errorf("%s: the warning's row is in view and its words are not painted: %q", when, all)
		}
	}
}

func (r *proofRig) pressMark(i int) {
	r.t.Helper()
	r.w.ReviewList().ScrollToItem(r.head(i))
	r.frames()
	p, ok := r.w.ReviewList().ActionPoint(r.head(i), reviewcomp.ActMark)
	if !ok {
		r.t.Fatalf("premise: no mark control of item %d", i)
	}
	r.s.driver().Click(reviewPoint(r.w, p), 1)
}

func TestR75AFailedProofClaimsNothing(t *testing.T) {
	for _, kind := range []int32{faultDoc, faultBoth} {
		name := faultNames[kind]
		t.Run(name+"/first load", func(t *testing.T) {
			r := newProofRig(t)
			load := r.w.rv.load
			if err := r.l.Close(); err != nil {
				t.Fatal(err)
			}
			l, err := OpenLoop(r.o)
			if err != nil {
				t.Fatal(err)
			}
			r.l, r.w = l, l.W
			r.f.kind.Store(kind)
			r.f.install(t, r.w, load)
			r.s = newSurface(t, l.W)
			r.s.c.keep = true
			for end := time.Now().Add(20 * time.Second); r.w.rv.shown == nil || r.w.Busy(); {
				if time.Now().After(end) {
					t.Fatal("no first load")
				}
				r.s.frame()
				if r.w.rv.shown != nil {
					r.claimed(true, "during the first load")
				}
				time.Sleep(time.Millisecond)
			}
			r.painted(true, "first load")
			r.loadWith(faultNone)
			r.painted(false, "healed")
		})
		t.Run(name+"/after a mark", func(t *testing.T) {
			r := newProofRig(t)
			r.painted(false, "before")
			c := r.content(0)
			r.f.kind.Store(kind)
			r.pressMark(0)
			r.claimed(true, "the mark's build, no frame yet")
			r.painted(true, "after the mark")
			if it, ok := r.w.rv.shown.Item(c); ok && !(it.State == reviewdoc.Reviewed) {
				t.Errorf("the mark was not taken: %q", r.w.Message())
			}
			r.loadWith(faultNone)
			r.painted(false, "healed")
		})
		t.Run(name+"/after a bulk mark", func(t *testing.T) {
			r := newProofRig(t)
			head := r.head(0)
			r.f.kind.Store(kind)
			r.w.codeAction(r.s.h, head, reviewcomp.ActMarkFile)
			r.claimed(true, "the bulk mark's build")
			r.painted(true, "after the bulk mark")
			r.loadWith(faultNone)
			r.painted(false, "healed")
		})
		t.Run(name+"/folds", func(t *testing.T) {
			r := newProofRig(t)
			r.mark(0)
			if len(foldedItems(r.w.ReviewComposite())) == 0 {
				t.Fatal("premise: no fold")
			}
			r.loadWith(kind)
			r.painted(true, "folded")
			r.w.setFocus(r.s.h, paneRight)
			r.w.Run(r.s.h, CmdFoldReviewed)
			r.claimed(true, "opened, no frame yet")
			r.painted(true, "opened")
			r.w.Run(r.s.h, CmdFoldReviewed)
			r.painted(true, "folded again")
			snap := r.w.ReviewComposite()
			for i := range snap.Len() {
				if h := snap.Item(i).Head; h != nil && h.Folded && !strings.HasSuffix(headWords(h), " lines") {
					t.Errorf("the fold's words are not last (R70a): %q", headWords(h))
				}
			}
			r.loadWith(faultNone)
			r.painted(false, "healed")
		})
		t.Run(name+"/loads, themes, keys and widths", func(t *testing.T) {
			r := newProofRig(t)
			w, d := r.w, r.s.driver()
			r.loadWith(kind)
			r.painted(true, "ctrl-alt-L")
			n := w.rv.loads
			w.reviewDirty.Store(true)
			r.s.until("the automatic load", func() bool { return w.rv.loads > n && !w.Busy() })
			r.painted(true, "an automatic load")
			w.SetTheme(w.Theme())
			r.claimed(true, "a theme's build")
			r.painted(true, "another theme")
			w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
			r.painted(true, "the claim in full")
			w.Event(r.s.h, port.FocusEvent{Focused: false})
			r.painted(true, "the focus lost")
			w.Event(r.s.h, port.FocusEvent{Focused: true})
			w.ReviewList().ScrollToItem(w.ReviewComposite().Item(w.ReviewComposite().Len() - 1).ID)
			r.painted(true, "scrolled to the end")
			d.Chord('\\', port.ModAlt)
			r.painted(true, "the keys in the file")
			d.Chord('R', port.ModAlt)
			for _, x := range []float32{2400, 900, 320, 2 * minPane, 2*minPane - 1, minPane} {
				r.s.size.X = x
				r.painted(true, "at another width")
			}
			r.s.size.X = 1100
			r.loadWith(faultNone)
			r.painted(false, "healed")
			r.loadWith(kind)
			r.painted(true, "failed again")
			r.loadWith(faultNone)
			r.painted(false, "healed again")
		})
		t.Run(name+"/input before the next frame", func(t *testing.T) {
			r := newProofRig(t)
			segs := r.w.laneSegs()
			if len(segs) == 0 {
				t.Fatal("premise: no lanes")
			}
			at := laneRects(r.w.lay.lanes, len(segs), r.w.th.Space)[0].Min
			r.w.ReviewList().ScrollToItem(r.w.ReviewComposite().Item(r.w.ReviewComposite().Len() - 1).ID)
			r.frames()
			r.f.kind.Store(kind)
			n := r.w.rv.loads
			r.w.Run(r.s.h, CmdReviewReload)
			for end := time.Now().Add(20 * time.Second); r.w.rv.loads == n; {
				if time.Now().After(end) {
					t.Fatal("no load")
				}
				r.w.poll(r.s.h) // no frame
				time.Sleep(time.Millisecond)
			}
			r.claimed(true, "built, no frame yet")
			r.s.driver().Click(port.Point{X: at.X + 2, Y: at.Y + 4}, 1)
			if r.w.ReviewList().Painted() == r.w.ReviewComposite() {
				t.Fatal("premise: a frame came")
			}
			r.painted(true, "the next frame")
		})
	}
}

// R55, R81, R115 (restated: it was taken as not read): while the check
// fails a mark is taken, a tick, and stays one after a build passes again.
func TestR75AMarkIsTakenOverAnUnprovedView(t *testing.T) {
	r := newProofRig(t)
	r.s.size.Y = 9000 // every row painted whole: the mark would be a read one
	r.loadWith(faultDoc)
	r.painted(true, "before the mark")
	c := r.content(1)
	r.pressMark(1)
	r.frames()
	if it, ok := r.w.rv.shown.Item(c); !ok || it.State != reviewdoc.Reviewed {
		t.Fatalf("the mark: %q", r.w.Message())
	}
	r.painted(true, "marked")
	r.loadWith(faultNone)
	if it, _ := r.w.rv.shown.Item(c); it.State != reviewdoc.Reviewed {
		t.Fatalf("healing made it %v", it.State)
	}
	r.painted(false, "healed")
}

// honest is that no item is folded over a change made after its fold.
// (Changed, job B fix round 1, the front's ruling "any review item folds":
// a fold the person asks for over the change, its lines as they are now,
// stays; its head says "unsaved".)
func (r *foldRig) honest(when string) (drifted int) {
	r.t.Helper()
	snap := r.w.ReviewComposite()
	if snap.Doc == nil {
		return 0
	}
	for _, it := range snap.Doc.Items {
		if !snap.Drifted(it.Content) {
			continue
		}
		drifted++
		if sig, ok := r.w.rv.code.foldSig[it.Content]; ok && r.w.rv.code.fold[it.Content] && sig == snap.LiveSig(it.Content) {
			continue // folded after the change, over these very lines
		}
		texts := snap.Texts(it.Content)
		for _, id := range texts {
			if snap.Item(headIndex(snap, id)).Folded {
				r.t.Fatalf("%s: a changed item is folded", when)
			}
		}
	}
	return drifted
}

func TestR75DriftUnderAFoldIsRefusedAndNeverFalselyNotProved(t *testing.T) {
	for _, edit := range []struct{ name, at, text string }{
		{"a part", "// a line\n// Point is", "changed "},
		{"a part, non-ASCII", "// a line\n// Point is", "größe 日本語 😀 "},
		{"a line around it only", "// Point is", "x"},
		{"a wrapped line", "// a line\n// Point is", strings.Repeat("wrapped words ", 30)},
	} {
		setup := func(t *testing.T) *foldRig {
			r := threeItems(t, -1)
			r.mark(0, 1, 2)
			if len(foldedItems(r.w.ReviewComposite())) == 0 {
				t.Fatal("premise: no fold")
			}
			r.honest("folded")
			return r
		}
		typeIt := func(r *foldRig) {
			r.t.Helper()
			r.w.setFocus(r.s.h, paneLeft)
			if err := r.s.driver().GoTo(edit.at); err != nil {
				r.t.Fatal(err)
			}
			r.s.driver().Type(edit.text) // no poll yet
			if r.honest("typed, before the poll") == 0 {
				r.t.Fatal("premise: nothing drifted")
			}
		}
		t.Run(edit.name+"/poll, frame, undo, fold again", func(t *testing.T) {
			r := setup(t)
			typeIt(r)
			r.w.poll(r.s.h)
			r.honest("between poll and frame")
			r.frames()
			r.honest("painted")
			for range 4 {
				r.s.driver().Chord('Z', 0)
				r.honest("undo, before the frame")
				r.frames()
				if r.honest("undone") == 0 {
					break
				}
			}
			if r.honest("undone") != 0 {
				t.Fatal("premise: the undo did not take the edit back")
			}
			r.w.setFocus(r.s.h, paneRight)
			r.w.Run(r.s.h, CmdFoldReviewed)
			r.honest("folded again, before the frame")
			r.frames()
			r.honest("folded again")
		})
		t.Run(edit.name+"/built again before the poll", func(t *testing.T) {
			r := setup(t)
			typeIt(r)
			var all []reviewdoc.ContentID
			for _, it := range r.w.rv.shown.Items {
				all = append(all, it.Content)
			}
			r.w.setFolds(true, all...)
			r.honest("every fold asked for over the drift")
			r.w.SetTheme(r.w.Theme())
			r.honest("a theme's build over the drift")
			r.w.codeAction(r.s.h, 0, reviewcomp.ActClaim)
			r.honest("another claim over the drift")
			r.frames()
			r.honest("painted")
		})
		t.Run(edit.name+"/keys, loads and widths while unsaved", func(t *testing.T) {
			r := setup(t)
			typeIt(r)
			r.frames()
			r.w.setFocus(r.s.h, paneRight)
			for range 2 {
				r.w.Run(r.s.h, CmdFoldReviewed)
				r.honest("cmd-alt-shift-F")
				r.frames()
			}
			r.w.codeAction(r.s.h, r.head(0), reviewcomp.ActMarkFile)
			r.honest("a bulk mark")
			r.reload()
			r.honest("ctrl-alt-L")
			r.w.Event(r.s.h, port.FocusEvent{Focused: false})
			r.honest("the focus lost")
			for _, x := range []float32{2*minPane - 1, 2 * minPane, 2400} {
				r.s.size.X = x
				r.frames()
				r.honest("at another width")
			}
		})
		t.Run(edit.name+"/save", func(t *testing.T) {
			r := setup(t)
			typeIt(r)
			r.s.driver().Chord('S', 0)
			r.honest("saving")
			r.s.until("the save's load", func() bool {
				r.honest("until the save's load")
				return !r.w.Document().Modified() && !r.w.Busy()
			})
			r.honest("saved")
		})
		t.Run(edit.name+"/close", func(t *testing.T) {
			r := setup(t)
			typeIt(r)
			r.restart(0)
			r.honest("opened again")
		})
		t.Run(edit.name+"/agent", func(t *testing.T) {
			r := setup(t)
			p := filepath.Join(r.w.cfg.Root, Sample)
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			out := strings.Replace(string(data), edit.at, edit.text+edit.at, 1)
			if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
				t.Fatal(err)
			}
			r.s.until("the agent's edit", func() bool {
				r.w.poll(r.s.h)
				r.honest("between the agent's poll and frame")
				return !r.w.Busy() && r.w.Text() == out
			})
			r.honest("the agent's edit loaded")
		})
	}
}

// An unsaved edit under a failed proof says both, and healing leaves what
// was seen markable as reviewed (RISK row 9: seen is of frames alone).
func TestR75UnsavedUnderAFailedProofAndHealing(t *testing.T) {
	r := newProofRig(t)
	r.mark(0)
	r.loadWith(faultDoc)
	r.w.setFocus(r.s.h, paneLeft)
	if err := r.s.driver().GoTo("// a line"); err != nil {
		t.Fatal(err)
	}
	r.s.driver().Type("größe ")
	r.painted(true, "unsaved")
	r.w.SetTheme(r.w.Theme())
	r.painted(true, "built again unsaved")
	snap := r.w.ReviewComposite()
	changed := false
	for i := range snap.Len() {
		if h := snap.Item(i).Head; h != nil && h.Kind == view.HeadItem && h.Cells[0].Mark == view.MarkChanged {
			changed = true
			if h.Folded || !strings.Contains(headWords(h), "changed since loaded") {
				t.Errorf("the changed item's head: %q", headWords(h))
			}
		}
	}
	if !changed {
		t.Fatal("premise: nothing changed")
	}

	// healed and painted whole again, a mark is a read one
	h := newProofRig(t)
	h.loadWith(faultDoc)
	h.loadWith(faultNone)
	h.s.size.Y = 9000
	h.frames()
	c := h.content(1)
	h.pressMark(1)
	h.frames()
	if it, ok := h.w.rv.shown.Item(c); !ok || it.State != reviewdoc.Reviewed {
		t.Fatalf("after healing a mark of a seen item: %q", h.w.Message())
	}
}
