package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// R69a lets cmd-E and "read the rest" act with the caret in no item, on
// the aimed head (codeView.lastFold). These tests are of what that aim hits.

// rev11fLand marks item i by the key with the caret in it: the item folds
// and the caret is on its head.
func rev11fLand(r *foldRig, i int) {
	r.t.Helper()
	r.caret(i, false)
	r.s.driver().Press("ctrl-alt-E")
	r.frames()
	r.want(i, reviewdoc.Reviewed, true)
	if it := r.w.targetItem(); it == nil || it.Content != r.content(i) {
		r.t.Fatalf("premise: the folded item %d is not the keys' target", i)
	}
}

func rev11fState(r *foldRig, c reviewdoc.ContentID) reviewdoc.State {
	r.t.Helper()
	it, ok := r.w.rv.shown.Item(c)
	if !ok {
		r.t.Fatalf("no item %v", c)
	}
	return it.State
}

func rev11fPressBox(r *foldRig, i int) {
	r.t.Helper()
	p, ok := r.w.ReviewList().ActionPoint(r.head(i), reviewcomp.ActMark)
	if !ok {
		r.t.Fatalf("premise: item %d's box is not on screen", i)
	}
	r.s.driver().Click(reviewPoint(r.w, p), 1)
	r.frames()
}

// BIG (RISK 9). The person took item A's mark back at its head, then
// pressed B's box. B is what they acted on last; cmd-E marks A reviewed
// and folds it.
func TestZZRev11fMarkKeyAfterPressingAnotherBoxMarksTheOldAim(t *testing.T) {
	r := threeItems(t, -1)
	rev11fLand(r, 0)
	r.s.driver().Press("ctrl-alt-E") // taken back
	r.frames()
	r.want(0, reviewdoc.Unreviewed, false)
	a := r.content(0)

	rev11fPressBox(r, 1)
	r.want(1, reviewdoc.Reviewed, true)
	r.s.driver().Press("ctrl-alt-E")
	r.frames()
	if st := rev11fState(r, a); st != reviewdoc.Unreviewed {
		t.Fatalf("cmd-E after a press on the second item's box made the first item %v: the person did not aim at it", st)
	}
}

// BIG (RISK 9). A is folded with the aim on it; the person presses B's box.
// cmd-E takes back A's mark, made earlier, not B's.
func TestZZRev11fMarkKeyAfterPressingAnotherBoxTakesBackTheOldMark(t *testing.T) {
	r := threeItems(t, -1)
	rev11fLand(r, 0)
	a := r.content(0)

	rev11fPressBox(r, 1)
	r.want(1, reviewdoc.Reviewed, true)
	r.s.driver().Press("ctrl-alt-E")
	r.frames()
	if st := rev11fState(r, a); st != reviewdoc.Reviewed {
		t.Fatalf("cmd-E after a press on the second item's box made the first item %v", st)
	}
}

// BIG. A and C are folded, the aim on A; a press on C's head opens C.
// cmd-E takes back A's mark.
func TestZZRev11fMarkKeyAfterOpeningAnotherHeadActsOnTheOldAim(t *testing.T) {
	r := threeItems(t, -1)
	r.mark(2)
	rev11fLand(r, 0)
	a := r.content(0)

	r.s.driver().Click(headPoint(t, r.w, r.head(2)), 1)
	r.frames()
	r.want(2, reviewdoc.Reviewed, false)
	r.s.driver().Press("ctrl-alt-E")
	r.frames()
	if st := rev11fState(r, a); st != reviewdoc.Reviewed {
		t.Fatalf("cmd-E after a press that opened the third item made the first %v", st)
	}
}

// BIG (RISK 9). The caret is in B, long after A was marked. An agent takes
// B's change out: the caret is in no item, and cmd-E, meant for B, takes
// back A's mark.
func TestZZRev11fMarkKeyAfterTheCaretsItemWentAwayHitsAnOldMark(t *testing.T) {
	r := threeItems(t, -1)
	rev11fLand(r, 0)
	a, w, s := r.content(0), r.w, r.s
	if err := w.CodeGoTo(s.h, "// Point is"); err != nil {
		t.Fatal(err)
	}
	r.frames()
	at := w.caretItem()
	if at == nil || at.Content == a {
		t.Fatal("premise: the caret is not in another item")
	}
	b := at.Content

	p := filepath.Join(w.cfg.Root, Sample)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), "// a line\n// Point is", "// Point is", 1)
	if text == string(data) {
		t.Fatal("premise: the item's line is not in the file")
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("the agent's write in the review", func() bool {
		_, ok := w.rv.shown.Item(b)
		return !w.Busy() && !ok
	})
	r.frames()
	s.driver().Press("ctrl-alt-E")
	r.frames()
	if st := rev11fState(r, a); st != reviewdoc.Reviewed {
		t.Fatalf("the caret's item went away and cmd-E made an item marked earlier %v", st)
	}
}
