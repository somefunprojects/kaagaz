package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// R115: a tick is a tick ("every tick folds its item; a changed item un-ticks
// and comes back open"). Bulk-ticking a file while one of its items has
// unsaved buffer edits (Drifted) currently writes a tick for that item's stale
// on-disk bytes, leaves it unfolded, prints a self-contradictory status line
// ("3 ticked · 2 reviewed · 1 open · 1 lapsed"), and on save turns that stale
// tick into a fake "changed since tick" for an edit made before the click.
func TestZZNeonR115BulkTickSkipsDriftedItem(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	c0, c1, c2 := r.content(0), r.content(1), r.content(2)

	if err := w.CodeGoTo(s.h, "// Point is"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.driver().Type("/*unsaved*/ ")
	s.frame()
	if !w.ReviewComposite().Drifted(c1) {
		t.Fatal("premise: item 1 did not drift after unsaved edit")
	}

	p, ok := w.CodeActionPoint(1, reviewcomp.ActMarkFile)
	if !ok {
		t.Fatal("premise: no markFile control painted")
	}
	s.driver().Click(p, 1)
	s.frame()

	if !w.rv.code.fold[c0] || !w.rv.code.fold[c2] {
		t.Fatalf("clean items did not fold: 0=%v 2=%v", w.rv.code.fold[c0], w.rv.code.fold[c2])
	}
	if sm := w.Summary(); sm.Lapsed != 0 {
		t.Errorf("bulk tick recorded a stale mark on drifted item 1: summary=%+v msg=%q", sm, w.Message())
	}
	if strings.Contains(w.Message(), "3 ticked") {
		t.Errorf("bulk tick claimed 3 ticked when item 1 is unsaved/unfolded: %q", w.Message())
	}

	w.FileEditor().Doc.Save(false)
	s.until("save and reload", func() bool {
		return !w.Document().Modified() && !w.Busy() && strings.Contains(w.ReviewText(), "/*unsaved*/")
	})
	s.frame()
	if sm := w.Summary(); sm.Lapsed != 0 || strings.Contains(w.ReviewText(), "changed since tick") {
		t.Errorf("saving an edit made before bulk tick produced a fake lapsed tick: summary=%+v", sm)
	}
}

// R115: clicking tick on an unticked item that already has unsaved buffer
// edits (Drifted) currently writes a stale tick for its pre-edit on-disk bytes
// without folding it, silently reporting 1 lapsed, and after save flags the
// pre-tick edit as "changed since tick".
func TestZZNeonR115TickDriftedItemDoesNotRecordStaleMark(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	c0 := r.content(0)

	if err := w.CodeGoTo(s.h, "func Zero()"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.driver().Type("/*unsaved*/ ")
	s.frame()
	if !w.ReviewComposite().Drifted(c0) {
		t.Fatal("premise: item 0 did not drift after unsaved edit")
	}

	it0, _ := w.rv.shown.Item(c0)
	w.markItem(it0)
	s.frame()

	if sm := w.Summary(); sm.Lapsed != 0 {
		t.Errorf("ticking an unticked drifted item wrote a stale mark that immediately lapsed: summary=%+v msg=%q folded=%v",
			sm, w.Message(), w.rv.code.fold[c0])
	}

	w.FileEditor().Doc.Save(false)
	s.until("save and reload", func() bool {
		return !w.Document().Modified() && !w.Busy() && strings.Contains(w.ReviewText(), "/*unsaved*/")
	})
	s.frame()
	if sm := w.Summary(); sm.Lapsed != 0 || strings.Contains(w.ReviewText(), "changed since tick") {
		t.Errorf("saving an edit made before ticking produced a fake lapsed tick: summary=%+v", sm)
	}
}
