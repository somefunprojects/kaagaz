package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
)

// A section's box says how many hidden items it ticked (the manager's
// ruling 1, 2026-12-03), and a press on it ticked unticks every item of the
// section, as an item's box does (ruling 2), never "0 ticked"; no item of
// another section changes.
func TestSectionBoxSaysHiddenAndUnticksOnPress(t *testing.T) {
	l, s, _ := hsSurface(t, 3)
	defer l.Close()
	w := l.W
	press := func(when string) {
		t.Helper()
		id, _ := hsSectionRow(t, w, reviewdoc.SectionGenerated)
		p, ok := w.ReviewList().ActionPoint(id, reviewcomp.ActMarkLane+strconv.Itoa(int(reviewdoc.SectionGenerated)))
		if !ok {
			t.Fatalf("%s: the Generated row has no box", when)
		}
		at := reviewPoint(w, p)
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: at, Clicks: 1})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: at})
		hsSettle(t, w, s, when)
	}
	ticked := func() (gen, other int) {
		for _, it := range w.rv.shown.Items {
			if it.State != reviewdoc.Reviewed {
				continue
			}
			if it.Section() == reviewdoc.SectionGenerated {
				gen++
			} else {
				other++
			}
		}
		return gen, other
	}
	press("first press")
	gen, other := ticked()
	if gen == 0 || other != 0 {
		t.Fatalf("after the first press: %d generated, %d other items ticked", gen, other)
	}
	if want := "(" + strconv.Itoa(gen) + " hidden)"; !strings.Contains(w.Message(), want) {
		t.Fatalf("the strip says %q, not how many hidden items were ticked (%s)", w.Message(), want)
	}
	press("second press")
	if g, o := ticked(); g != 0 || o != 0 {
		t.Fatalf("after the second press: %d generated, %d other items ticked; want none (%q)", g, o, w.Message())
	}
	if !strings.Contains(w.Message(), strconv.Itoa(gen)+" unticked") {
		t.Fatalf("the strip says %q after the untick", w.Message())
	}
}
