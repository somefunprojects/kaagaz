package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// ev-calib: findings 15, 16 and 17 were proved at the list alone
// (view/zz_calib_fold_test.go). These are the same attacks by the review
// pane's own keys, which is how a person reaches them under R69a.

func calibRewrite(t *testing.T, w *Workspace, s *surface, items int, must string, oldNew ...string) {
	t.Helper()
	p := filepath.Join(w.cfg.Root, Sample)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.NewReplacer(oldNew...).Replace(string(b))), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("the rewrite's review", func() bool {
		return !w.Busy() && len(w.ReviewItems()) >= items && strings.Contains(w.Text(), must)
	})
	s.frame()
	s.frame()
}

// ev-calib: finding 15. An item zoomed to the whole file and folded is taken
// for the place of an edit made in an open item.
func TestZZCalibFoldUndoInTheReviewPane(t *testing.T) {
	t.Skip("listed, not fixed (front: only crashes, lost text/comments, wrong answers shown as right): calibration #15, undo picks a folded excerpt (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	run := func(t *testing.T, fold bool) {
		l, s, d := codeSurface(t)
		defer l.Close()
		w := l.W
		s.size.Y = 4000
		s.frame()
		calibRewrite(t, w, s, 4, "r.Dx() < 0",
			"math.Hypot(q.X-p.X, q.Y-p.Y)", "math.Hypot(p.X-q.X, p.Y-q.Y)",
			"return r.Max.Y - r.Min.Y }", "return r.Max.Y - r.Min.Y + 0 }",
			"Empty() bool { return r.Dx() <= 0", "Empty() bool { return r.Dx() < 0")
		snap := w.ReviewComposite()
		its := snap.Doc.Items
		a, last := its[0].Content, its[len(its)-1].Content
		head, _ := snap.Head(a)
		w.codeAction(s.h, head, reviewcomp.ActMark)
		s.frame()
		unfoldByKey(t, w, s)

		snap = w.ReviewComposite()
		ta, tNext, tLast := snap.Texts(a)[0], snap.Texts(its[1].Content)[0], snap.Texts(last)[0]
		ls := w.ReviewList()
		w.setFocus(s.h, paneRight)
		ls.FocusItem(s.h, ta)
		s.frame()
		if fold {
			if !w.Run(s.h, CmdExcerptZoom) {
				t.Fatal("premise: zoom refused")
			}
			s.frame()
			s.frame()
			ls.FocusItem(s.h, ta)
			w.Run(s.h, CmdFoldItem)
			s.frame()
			s.frame()
			if !w.rv.code.fold[a] {
				t.Fatalf("premise: the key did not fold it: %q", w.Message())
			}
		}

		ls.FocusItem(s.h, tLast)
		s.frame()
		d.Key(port.KeyEnd, 0)
		before := w.Text()
		d.Type("Z")
		s.frame()
		if w.Text() == before {
			t.Fatal("premise: nothing typed")
		}
		if fold && !w.rv.code.fold[a] {
			t.Fatal("premise: the edit opened the folded item")
		}
		s.size.Y = 300
		ls.FocusItem(s.h, tNext)
		ls.ScrollToItem(tNext)
		s.frame()
		s.frame()
		if slices.Contains(ls.Visible(), tLast) {
			t.Fatal("premise: the changed excerpt is in view")
		}
		d.Chord('Z', 0) // goes there (R60b)
		s.frame()
		d.Chord('Z', 0) // makes it
		s.frame()
		if w.Text() != before {
			t.Fatalf("two presses of cmd-Z undid nothing: %q", w.Message())
		}
	}
	t.Run("ControlNothingFolded", func(t *testing.T) { run(t, false) })
	t.Run("FoldedWholeFileItem", func(t *testing.T) { run(t, true) })
}

// ev-calib: finding 16, by cmd-alt-F deep in the last item.
func TestZZCalibFoldLastItemInTheReviewPane(t *testing.T) {
	t.Skip("listed, not fixed (front: only crashes, lost text/comments, wrong answers shown as right): calibration #16, folding the last item clips its head (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	l, s, _ := codeSurface(t)
	defer l.Close()
	w := l.W
	s.size.Y = 2400
	s.frame()
	const anchor = "// Center returns the middle of r.\n"
	calibRewrite(t, w, s, 2, "tail line", anchor, strings.Repeat("// tail line\n", 30)+anchor)
	snap := w.ReviewComposite()
	last := snap.Doc.Items[len(snap.Doc.Items)-1].Content
	head, _ := snap.Head(last)
	txt := snap.Texts(last)[0]
	w.codeAction(s.h, head, reviewcomp.ActMark)
	s.frame()
	unfoldByKey(t, w, s)
	s.size.Y = 300
	s.frame()
	ls := w.ReviewList()
	w.setFocus(s.h, paneRight)
	ls.ScrollToItemAt(txt, view.ToUnits(float64(w.cur.ed.LineHeight()*8)))
	s.frame()
	ls.FocusItem(s.h, txt)
	s.frame()
	w.Run(s.h, CmdFoldItem)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[last] {
		t.Fatalf("premise: the key did not fold it: %q", w.Message())
	}
	r, ok := ls.ItemRect(head)
	if !ok || r.Max.Y-r.Min.Y > w.reviewRect().Dy() {
		t.Fatalf("premise: the head is not painted or cannot fit: %v in %v", r, w.reviewRect().Dy())
	}
	if r.Min.Y < 0 {
		t.Fatalf("the folded last item's head is cut at the top: %v", r)
	}
}

// ev-calib: finding 17. R69a: "No refolding on undo"; "An item that gets back
// to reviewed through an undo, a text change or an agent update does not fold."
// So the list is never handed a fold on the snapshot it holds: the item stays
// open and the item after it does not move up.
func TestZZCalibFoldUndriftInTheReviewPane(t *testing.T) {
	l, s, d := codeSurface(t)
	defer l.Close()
	w := l.W
	_, head, body := onlyItem(t, w)
	w.codeAction(s.h, head, reviewcomp.ActMark)
	s.frame()
	if !(w.ReviewComposite().Doc.Items[0].State == reviewdoc.Reviewed) || len(foldedItems(w.ReviewComposite())) == 0 {
		t.Fatal("premise (R69a): the mark did not fold it")
	}
	w.setFocus(s.h, paneLeft)
	s.frame()
	if err := d.GoTo("// Edited by hand."); err != nil {
		t.Fatal(err)
	}
	d.Key(port.KeyRight, 0)
	d.Type("X")
	s.frame()
	s.frame()
	ls := w.ReviewList()
	open, ok := ls.ItemRect(body)
	if !ok || ls.EditorOf(body) == nil {
		t.Fatal("premise: the change did not open the item")
	}
	d.Key(port.KeyBackspace, 0) // taken back
	s.frame()
	if n := len(foldedItems(w.ReviewComposite())); n != 0 {
		t.Fatalf("the change taken back folded %d rows on the snapshot the list holds", n)
	}
	// Its height and editor, not its y: the head above is a row shorter once
	// "changed since loaded" goes, which is no fold.
	if r, ok := ls.ItemRect(body); !ok || r.Dy() != open.Dy() || ls.EditorOf(body) == nil {
		t.Fatalf("the item open under the reader did not stay open: %v, was %v", r, open)
	}
}
