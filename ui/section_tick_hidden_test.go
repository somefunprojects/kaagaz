package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// TestSectionTickTicksTheHiddenItems: a hidden section's row keeps its box
// (the manager, 2026-12-02), and a press on it ticks every item of the
// section, hidden ones too (unlike the other bulk ticks, which tick what
// is shown); the section stays hidden, its box ticked, and no item of
// another section is ticked.
func TestSectionTickTicksTheHiddenItems(t *testing.T) {
	l, s, _ := hsSurface(t, 3)
	defer l.Close()
	w := l.W
	id, words := hsSectionRow(t, w, reviewdoc.SectionGenerated)
	if !strings.HasSuffix(words, "hidden") {
		t.Fatalf("premise: the generated row says %q", words)
	}
	act := reviewcomp.ActMarkLane + strconv.Itoa(int(reviewdoc.SectionGenerated))
	p, ok := w.ReviewList().ActionPoint(id, act)
	if !ok {
		t.Fatal("the hidden Generated row has no box to press")
	}
	// pressed where it is painted, as the reader does
	at := reviewPoint(w, p)
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
	w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
	hsSettle(t, w, s, "the hidden section ticked")
	for _, it := range w.rv.shown.Items {
		gen := it.Section() == reviewdoc.SectionGenerated
		if got := it.State == reviewdoc.Reviewed; got != gen {
			t.Fatalf("after the Generated box: %s (%v) ticked %v", it.Header.Title, it.Section(), got)
		}
	}
	if got := strings.Join(hsShown(w), " "); strings.Contains(got, "gen/g.go") {
		t.Fatalf("the ticked section is shown: %q", got)
	}
	if strings.Contains(w.Message(), "hidden skipped") {
		t.Fatalf("the section's box skipped its hidden items: %q", w.Message())
	}
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if x := snap.Item(i); x.ID == id {
			for _, c := range x.Head.Cells {
				if c.Role == view.CellMark && c.Mark != view.MarkDone {
					t.Fatalf("the hidden row's box is %v after it ticked all", c.Mark)
				}
			}
		}
	}
}
