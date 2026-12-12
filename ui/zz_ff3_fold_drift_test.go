package ui

import (
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

func ff3PressSectionBox(t *testing.T, w *Workspace, s *surface, sec reviewdoc.Section) {
	t.Helper()
	id, _ := hsSectionRow(t, w, sec)
	p, ok := w.ReviewList().ActionPoint(id, reviewcomp.ActMarkLane+strconv.Itoa(int(sec)))
	if !ok {
		t.Fatalf("the %v row has no box", sec)
	}
	at := reviewPoint(w, p)
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	s.until("the section's tick", func() bool { return !w.codeBuilding() && !w.bulkFolding() && w.rv.code.doc == w.rv.shown })
	for range 3 {
		s.frame()
	}
}

// BIG (Attack 1 — unfold while a drifted, ticked item is in the folded file):
// When unfolding a folded file exceeds the single-frame patch budget and falls
// back to a multi-frame sliced build (e.g. a 100-item file), foldFile removes
// the file from cv.foldFiles before the build finishes. During the build frames,
// Snapshot still has the file folded (no live excerpts in driftSet), while
// unsavedFolded() checks w.fileFoldedNow (false) and returns nil — so
// ReviewedDrifted() drops to 0 and the section box falsely shows MarkDone.
func TestZZFF3UnfoldFallbackShowsSectionTickedFalsely(t *testing.T) {
	l, s := fcSurface(t, 100)
	defer l.Close()
	fcTabsCaughtUp(t, l, s, 100) // the open tabs took in the writes the review loaded: else all drift
	w := l.W
	sec := reviewdoc.SectionGenerated

	// Tick all items of Generated so the section box starts MarkDone.
	ff3PressSectionBox(t, w, s, sec)
	if b := sectionBoxOf(t, w, sec); b != view.MarkDone {
		t.Fatalf("premise: Generated box is %v after ticking all items (strip note: %q)", b, w.Message())
	}

	// Make an unsaved edit in gen/g.go so its items drift.
	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "gen/g.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("gen/g.go tab active", func() bool { return w.cur != nil && w.cur.path == "gen/g.go" })
	d := s.driver()
	if err := d.GoTo("package gen"); err != nil {
		t.Fatal(err)
	}
	d.Type("/*unsaved*/ ")
	w.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}
	if n := w.ReviewComposite().ReviewedDrifted(); n == 0 {
		t.Fatal("premise: no drifted reviewed items after unsaved edit")
	}
	if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
		t.Fatalf("premise: section box is %v with unsaved edit", b)
	}

	// Fold gen/g.go: section box must stay MarkOpen and drift count non-zero.
	ffFold(t, w, s, "gen/g.go", true)
	if w.ReviewComposite().ReviewedDrifted() == 0 || sectionBoxOf(t, w, sec) != view.MarkOpen {
		t.Fatalf("premise: folded gen/g.go has drifted=%d box=%v", w.ReviewComposite().ReviewedDrifted(), sectionBoxOf(t, w, sec))
	}

	// Click gen/g.go's chevron to unfold. With 100 items, FoldFile exceeds
	// codeStep and falls back to a multi-frame sliced build.
	w.codeAction(s.h, fileHeadID(t, w, "gen/g.go"), reviewcomp.ActFoldFile)
	if !w.codeBuilding() {
		t.Fatal("premise: unfolding 100-item file did not fall back to a sliced build")
	}
	if got := w.ReviewComposite().ReviewedDrifted(); got == 0 {
		t.Fatalf("during unfold build: ReviewedDrifted() dropped to 0 (snapshot still folded, foldFiles already cleared)")
	}
	if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
		t.Fatalf("during unfold build: section box falsely showed %v (want MarkOpen)", b)
	}
}

// BIG (Attack 1 — save before reload lands across fold/save/unfold):
// unsavedFolded() only checks t.doc.Modified(). Once Save writes to disk,
// Modified() becomes false while loadReview() is still in flight (and w.rv.shown
// still has the items Reviewed). Folding before reload lands (or saving while
// folded) drops ReviewedDrifted() to 0 and falsely flips the section box to
// MarkDone; unfolding before reload lands then binds a read-only copy ("changed
// on disk"), leaving ReviewedDrifted() == 0 and the box MarkDone.
func TestZZFF3SaveFoldedBeforeReloadShowsSectionTickedFalsely(t *testing.T) {
	t.Run("EditFoldSaveBeforeReload", func(t *testing.T) {
		r := threeItems(t, -1)
		w, s := r.w, r.s
		title := w.rv.shown.Items[0].Header.Title
		sec := w.rv.shown.Items[0].Section()
		ff3PressSectionBox(t, w, s, sec)
		if b := sectionBoxOf(t, w, sec); b != view.MarkDone {
			t.Fatalf("premise: section box is %v (strip note: %q)", b, w.Message())
		}

		// Edit a ticked item, then fold the file.
		w.setFocus(s.h, paneLeft)
		if err := s.driver().GoTo("// Point is"); err != nil {
			t.Fatal(err)
		}
		s.driver().Type("/*saved*/ ")
		w.setFocus(s.h, paneRight)
		r.frames()
		ffFold(t, w, s, title, true)
		if w.ReviewComposite().ReviewedDrifted() == 0 || sectionBoxOf(t, w, sec) != view.MarkOpen {
			t.Fatalf("premise: drifted=%d box=%v", w.ReviewComposite().ReviewedDrifted(), sectionBoxOf(t, w, sec))
		}

		// Hold reload in flight while saving the folded file.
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
		defer func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		}()

		w.Document().Save(false)
		w.Document().WaitSave()
		s.until("reload started after save", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		r.frames()

		if w.ReviewComposite().ReviewedDrifted() == 0 {
			t.Fatalf("after save (before reload lands): ReviewedDrifted() dropped to 0 while folded item is still Marked Reviewed")
		}
		if b := sectionBoxOf(t, w, sec); b != view.MarkOpen {
			t.Fatalf("after save (before reload lands): section box falsely showed %v (want MarkOpen)", b)
		}
	})

	t.Run("EditSaveFoldUnfoldBeforeReload", func(t *testing.T) {
		r := threeItems(t, -1)
		w, s := r.w, r.s
		title := w.rv.shown.Items[0].Header.Title
		sec := w.rv.shown.Items[0].Section()
		ff3PressSectionBox(t, w, s, sec)

		w.setFocus(s.h, paneLeft)
		if err := s.driver().GoTo("// Point is"); err != nil {
			t.Fatal(err)
		}
		s.driver().Type("/*saved*/ ")
		w.setFocus(s.h, paneRight)
		r.frames()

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
		defer func() {
			testHookTreeRead = was
			select {
			case <-release:
			default:
				close(release)
			}
		}()

		w.Document().Save(false)
		w.Document().WaitSave()
		s.until("reload started after save", func() bool {
			select {
			case <-entered:
				return true
			default:
				return false
			}
		})
		r.frames()
		if w.ReviewComposite().ReviewedDrifted() == 0 || sectionBoxOf(t, w, sec) != view.MarkOpen {
			t.Fatalf("premise: while open after save, drifted=%d box=%v", w.ReviewComposite().ReviewedDrifted(), sectionBoxOf(t, w, sec))
		}

		// Fold before reload lands: must not flip section box to MarkDone.
		ffFold(t, w, s, title, true)
		if w.ReviewComposite().ReviewedDrifted() == 0 || sectionBoxOf(t, w, sec) != view.MarkOpen {
			t.Fatalf("fold after save (before reload): drifted=%d box=%v, want >0 and MarkOpen", w.ReviewComposite().ReviewedDrifted(), sectionBoxOf(t, w, sec))
		}

		// Unfold before reload lands: must still report drifted / MarkOpen, not bind a non-drifted copy.
		ffFold(t, w, s, title, false)
		if w.ReviewComposite().ReviewedDrifted() == 0 || sectionBoxOf(t, w, sec) != view.MarkOpen {
			t.Fatalf("unfold after save (before reload): drifted=%d box=%v (Msg=%q)", w.ReviewComposite().ReviewedDrifted(), sectionBoxOf(t, w, sec), strings.TrimSpace(w.Message()))
		}
	})
}
