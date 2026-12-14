package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// keysOn puts the keys in the review on item it (its first text row), as a
// person's arrows or press would.
func (r *oldRig) keysOn(it *reviewdoc.Item) {
	r.t.Helper()
	r.w.toReview(r.s.h)
	l, snap := r.w.ReviewList(), r.w.ReviewComposite()
	ids := snap.Texts(it.Content)
	if len(ids) == 0 {
		r.t.Fatalf("premise: item %s has no text row", it.NewPath)
	}
	l.FocusItem(paneHost{r.s.h}, ids[0])
	r.frames()
	r.frames()
	if got := r.w.targetItem(); got != it {
		r.t.Fatalf("premise: the keys are not on the item")
	}
}

func reviewDump(w *Workspace) string { return strings.Join(w.ReviewList().Dump(), "\n") }

func TestOldFollowsReview(t *testing.T) {
	r := newOldRig(t)
	w, s := r.w, r.s
	big, added := r.item("big.txt", 2500), r.item("big.txt", 101)
	multi := r.item("multi.txt", -1)
	var fresh *reviewdoc.Item // the added file's item that shows its line
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "new.txt" && it.OldPath == "" && len(w.ReviewComposite().Texts(it.Content)) > 0 {
			fresh = it
		}
	}
	if fresh == nil {
		t.Fatal("premise: no item of new.txt shows text")
	}

	// off (the default): moving in the review opens nothing
	r.keysOn(big)
	if n := len(r.olds()); n != 0 {
		t.Fatalf("off: %d old-version tabs", n)
	}
	before := reviewDump(w)

	if !w.Run(s.h, CmdOldFollow) {
		t.Fatal("the command was not taken")
	}
	r.frames()
	r.frames()
	inReview := func(at string) {
		t.Helper()
		if !w.focusIs(kindReview) || w.targetItem() == nil {
			t.Fatalf("%s: the keys left the review", at)
		}
	}
	inReview("on")
	p := r.only()
	if p.title != "old: big.txt" || !strings.Contains(strings.Join(p.list.Dump(), "\n"), "line 2500") {
		t.Fatalf("on: tab %q, line 2500 in view %v", p.title, strings.Contains(strings.Join(p.list.Dump(), "\n"), "line 2500"))
	}
	if got := reviewDump(w); got != before {
		t.Errorf("the review pane's rows changed when the toggle went on:\nbefore:\n%s\nafter:\n%s", before, got)
	}

	// another item of the same file: the same tab, at its place
	r.keysOn(added)
	inReview("same file")
	if q := r.only(); q.title != "old: big.txt" || !strings.Contains(strings.Join(q.list.Dump(), "\n"), "line 0101") {
		t.Errorf("same file: tab %q, line 0101 not in view:\n%s", q.title, strings.Join(q.list.Dump(), "\n"))
	}

	// another file: its old version, and the followed tab of the first goes
	r.keysOn(multi)
	inReview("another file")
	if q := r.only(); q.title != "old: multi.txt" {
		t.Errorf("another file: tab %q, want old: multi.txt", q.title)
	}

	// an added file: the other side stays, the strip says why
	r.keysOn(fresh)
	inReview("added file")
	if q := r.only(); q.title != "old: multi.txt" {
		t.Errorf("added file: tab %q, want the one that was there", q.title)
	}
	if got, want := w.Message(), "No old version: added file"; got != want {
		t.Errorf("added file: strip %q, want %q", got, want)
	}

	// off: the tab stays where it is and no longer follows
	w.Run(s.h, CmdOldFollow)
	r.keysOn(big)
	if q := r.only(); q.title != "old: multi.txt" {
		t.Errorf("off: tab %q moved", q.title)
	}
}

// A tab the person opened by Open Old Version is theirs: following shows it
// while the keys are on its file and never closes it when it moves on.
func TestOldFollowKeepsThePersonsTab(t *testing.T) {
	r := newOldRig(t)
	w, s := r.w, r.s
	big, multi := r.item("big.txt", 2500), r.item("multi.txt", -1)
	titles := func() string {
		var out []string
		for _, p := range r.olds() {
			out = append(out, p.title)
		}
		return strings.Join(out, ", ")
	}
	r.keysOn(big)
	if !w.Run(s.h, CmdOpenOld) {
		t.Fatal("Open Old Version was not taken")
	}
	r.frames()
	if got := titles(); got != "old: big.txt" {
		t.Fatalf("premise: old tabs %q", got)
	}
	w.Run(s.h, CmdOldFollow)
	r.keysOn(big)
	r.keysOn(multi)
	if got := titles(); !strings.Contains(got, "old: big.txt") || !strings.Contains(got, "old: multi.txt") {
		t.Fatalf("following moved on: old tabs %q, want the person's old: big.txt kept beside old: multi.txt", got)
	}
	r.keysOn(big) // back: the person's tab is shown, the one following made goes
	if got := titles(); got != "old: big.txt" {
		t.Errorf("back on the person's file: old tabs %q, want old: big.txt alone", got)
	}
	r.keysOn(multi)              // made by following again
	if !w.Run(s.h, CmdOpenOld) { // the person takes it over
		t.Fatal("Open Old Version was not taken")
	}
	r.frames()
	r.keysOn(big)
	if got := titles(); !strings.Contains(got, "old: big.txt") || !strings.Contains(got, "old: multi.txt") {
		t.Errorf("a tab the person opened over a followed one went: old tabs %q", got)
	}
}
