package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// rev1 (nb-review): caret and a selection in A ("alpha_one"); to the
// file and A folds there; back lands on A folded (its pending selection
// dropped after the first frame). Then the comment key: A's lines are not
// on screen, so it must not open a box on them (R84, R90: a placed
// selection must have been painted); and typing or paste lands in no item
// the person did not put the caret in (R69b: never inside another item).
// (Held on d198273b by these routes; with a bare setFolds, which no gesture
// makes, the keys go to B.)
func TestZZRev1RvBackToFoldedThenComment(t *testing.T) {
	for _, c := range []struct{ how, fold string }{{"comment", "mark"}, {"type", "mark"}, {"paste", "mark"}, {"comment", "allkey"}, {"type", "allkey"}} {
		how := c.how
		t.Run(c.how+"_"+c.fold, func(t *testing.T) {
			n := nbTwoItems(t, "alpha_one\nalpha_two\n", "beta_one\nbeta_two\n")
			defer n.l.Close()
			w, s := n.w, n.s
			n.itemAt(t, "alpha_one")
			_, ed := w.ReviewList().Focused()
			ed.SelectRange(paneHost{s.h}, 0, len("alpha_one"))
			s.frame()
			w.itemToFile(s.h)
			s.settle()
			if c.fold == "mark" {
				hd, _ := w.ReviewComposite().Head(n.a.Content)
				w.ReviewList().ScrollToItem(hd)
				for range 3 {
					s.frame()
				}
				w.codeAction(s.h, hd, reviewcomp.ActMark) // R69a: reviewed, folds by itself
			} else {
				w.foldAll(foldClose)
			}
			s.frame()
			if !w.navStep(s.h, false) {
				t.Fatal("back")
			}
			s.frame()
			s.frame()
			if !w.rv.code.fold[n.a.Content] {
				t.Fatalf("premise: A not folded (%q)", w.Message())
			}
			before := map[string]string{}
			for name, tab := range w.tabs {
				before[name] = tab.doc.Buf.Snapshot().Text().String()
			}
			switch how {
			case "comment":
				w.Run(s.h, CmdComment)
				s.frame()
				if w.comp != nil && w.comp.tab != nil && strings.HasSuffix(w.comp.tab.path, "nb_first.txt") {
					t.Fatalf("the comment key opened a box on folded A's lines %d-%d, which no frame shows (message %q)", w.comp.first, w.comp.last, w.Message())
				}
			case "type":
				s.driver().Type("Q")
				s.frame()
			case "paste":
				s.chord('v', 0)
				w.Event(s.h, port.PasteEvent{Text: "PASTED"})
				s.frame()
			}
			for name, tab := range w.tabs {
				if got := tab.doc.Buf.Snapshot().Text().String(); got != before[name] {
					t.Fatalf("%s after back to folded A (caret was in A) went into %s, an item the person left before A: %q", how, name, got)
				}
			}
			if d := w.Document(); d != nil {
				if got := d.Buf.Snapshot().Text().String(); strings.Contains(got, "Q") || strings.Contains(got, "PASTED") {
					t.Fatalf("%s reached a file: %q", how, got)
				}
			}
		})
	}
}

// rev1: a restart restores the caret into A, which the load folds (R69a:
// reviewed items are folded when a review loads): the pending selection is
// kept before the first frame and dropped at it. Typing then lands in no
// file the person did not put the caret in.
func TestZZRev1RvRestartIntoFoldedItem(t *testing.T) {
	l, o := newLoop(t)
	s := newSurface(t, l.W)
	s.settle()
	w := l.W
	for name, text := range map[string]string{"nb_first.txt": "alpha_one\nalpha_two\n", "nb_second.txt": "beta_one\nbeta_two\n"} {
		if err := os.WriteFile(filepath.Join(w.cfg.Root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.driver().Press("ctrl-alt-L")
	s.settle()
	n := &nbTwo{l: l, s: s, w: w}
	n.b = n.itemAt(t, "beta_one")
	n.a = n.itemAt(t, "alpha_one")
	hd, _ := w.ReviewComposite().Head(n.a.Content)
	w.ReviewList().ScrollToItem(hd)
	for range 3 {
		s.frame()
	}
	w.codeAction(s.h, hd, reviewcomp.ActMark)
	s.frame()
	if !w.rv.code.fold[n.a.Content] {
		t.Fatalf("premise: A did not fold on its mark (%q)", w.Message())
	}
	w.setFolds(false, n.a.Content) // opened by hand: stays open until a reload
	s.frame()
	n.itemAt(t, "alpha_two")
	_, ed := w.ReviewList().Focused()
	at := strings.Index(ed.Doc.Buf.Snapshot().Text().String(), "alpha_two")
	ed.SelectRange(paneHost{s.h}, at, at+5)
	s.frame()
	l.Close()

	l2, err := OpenLoop(o)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	s2 := newSurface(t, l2.W)
	s2.settle()
	w2 := l2.W
	if !w2.CodeView() {
		t.Skip("premise: the review is not shown after the restart")
	}
	before := map[string]string{}
	for _, name := range []string{"nb_first.txt", "nb_second.txt"} {
		b, _ := os.ReadFile(filepath.Join(w2.cfg.Root, name))
		before[name] = string(b)
	}
	id, _ := w2.ReviewList().Focused()
	it := w2.ReviewComposite().ItemOf(id)
	folded := w2.rv.code.fold[n.a.Content]
	s2.driver().Type("Q")
	s2.frame()
	for name, tab := range w2.tabs {
		got := tab.doc.Buf.Snapshot().Text().String()
		if strings.Contains(got, "Q") && strings.HasSuffix(name, "nb_second.txt") {
			t.Fatalf("after a restart with the caret in A (folded at load: %v), typing went into B, where the person never put the caret: %q (keys in item %v)", folded, got, it != nil && it.Content == n.b.Content)
		}
		if strings.Contains(got, "Q") && folded && strings.HasSuffix(name, "nb_first.txt") {
			t.Fatalf("after a restart with the caret in A, folded at load, typing changed hidden lines of %s: %q", name, got)
		}
	}
}
