package ui

import (
	"strings"
	"testing"
)

// The reload key's note stands while the reload runs and goes when it
// ends, not 6 s later; a note said meanwhile by something else stays.
func TestZZPaneWordsReloadNoteEnds(t *testing.T) {
	r := unaccOpen(t, map[string]string{})
	w, s := r.l.W, r.s
	if !w.reviewShown() {
		t.Fatal("premise: the review is not shown")
	}
	if !w.Run(s.h, CmdReviewReload) || w.Message() != "Reloading review…" {
		t.Fatalf("premise: the reload key said %q", w.Message())
	}
	s.frame()
	if !w.rv.loading || w.Message() != "Reloading review…" {
		t.Fatalf("premise: a frame in, loading %v, note %q", w.rv.loading, w.Message())
	}
	s.settle()
	if m := w.Message(); m != "" {
		t.Errorf("after the reload: the note %q stands", m)
	}

	// a second press during the first: the note goes after both
	w.Run(s.h, CmdReviewReload)
	s.frame()
	w.Run(s.h, CmdReviewReload)
	s.frame()
	if w.Message() != "Reloading review…" {
		t.Fatalf("premise: second press said %q", w.Message())
	}
	s.settle()
	if m := w.Message(); m != "" {
		t.Errorf("after two reloads: the note %q stands", m)
	}

	// another note said while it runs is not taken away
	w.Run(s.h, CmdReviewReload)
	s.frame()
	w.say("Saved k.txt")
	s.settle()
	if m := w.Message(); m != "Saved k.txt" {
		t.Errorf("a note said during the reload became %q", m)
	}
}

// A tick, and its taking back, say the count once: the header's counter,
// not a note too.
func TestZZPaneWordsTickSaysCountOnce(t *testing.T) {
	r := unaccOpen(t, map[string]string{}) // ticks its one item
	w, s := r.l.W, r.s
	if m := w.Message(); strings.Contains(m, "reviewed") || strings.Contains(m, "open") {
		t.Errorf("after the tick the strip says %q, the counter says %q", m, r.cov())
	}
	w.markItem(w.rv.shown.Items[0])
	s.settle()
	if r.cov() != "0 reviewed · 1 open" {
		t.Fatalf("premise: untick, the counter says %q", r.cov())
	}
	if m := w.Message(); strings.Contains(m, "reviewed") || strings.Contains(m, "open") {
		t.Errorf("after the untick the strip says %q", m)
	}
}
