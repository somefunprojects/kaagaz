package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Done and the review text in a build's window (brought from
// t3/done-refused-tick, wip/review/done-refused-tick 346c654e5): R121, a
// shown item lapses by its own lines, a file with no rows by its whole
// tab. progressNow reads the ticks of the shown document and the drift
// of the painted snapshot.

// dwEditBody types an unsaved edit inside g0's lines in gen/g.go's tab.
func dwEditBody(t *testing.T, w *Workspace) {
	t.Helper()
	tb := w.tabs["gen/g.go"]
	bs := tb.doc.Buf.Snapshot()
	i := strings.Index(bs.Text().String(), "return 2")
	if i < 0 {
		t.Fatal("premise: no g0 body")
	}
	cs, err := change.New(bs.Text().Len(), change.Replace{Start: i + 7, End: i + 8, Text: "3"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
}

// dwSays is what the head and the review text say now; the text's item
// lines must agree with the head's counts.
func dwSays(t *testing.T, w *Workspace, when string) (done bool, lapsed int) {
	t.Helper()
	p := w.progressNow()
	_, whole, paged := tlsText(t, w)
	if whole != paged {
		t.Errorf("%s: the text's two paths differ", when)
	}
	if got := strings.Count(whole, "\n[x] "); got != p.Reviewed {
		t.Errorf("%s: the text says %d [x], the head %d reviewed (%+v):\n%s", when, got, p.Reviewed, p, whole)
	}
	if got := strings.Count(whole, "\n[!] "); got != p.LapsedItems {
		t.Errorf("%s: the text says %d [!], the head %d lapsed (%+v):\n%s", when, got, p.LapsedItems, p, whole)
	}
	return p.Done(), p.LapsedItems
}

// The review text an agent reads (reviewTextIn, both paths) says what the
// head says during a build whose ticks' patch was refused (a theme change
// rebuilds the composite), the painted document holding them open.
func TestDoneWindowTextAgreesWithHeadMidBuild(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	dsOpenG(t, w, s)
	hstTickA(w, s)
	hstShow(t, w, s, true)
	prev := codeStep
	codeStep = 50
	defer func() { codeStep = prev }()
	w.applyTheme(w.th)
	if !w.codeBuilding() {
		t.Fatal("premise: no build")
	}
	var c tickCount
	if err := w.tickSome(append(hstItems(w, "gen/g.go"), hstItems(w, "gen/h.go")...), true, &c); err != nil {
		t.Fatal(err)
	}
	if !w.codeBuilding() || w.ReviewComposite().Doc == w.rv.shown {
		t.Fatalf("premise: the tick's patch was not refused mid-build (building %v)", w.codeBuilding())
	}
	dwEditBody(t, w)
	dwSays(t, w, "mid-build")
}

// The last tick, no build under way: Done in the same frame, the text too.
func TestDoneWindowLastTickDoneSameFrame(t *testing.T) {
	l, s := hstRig(t)
	w := l.W
	hstTickA(w, s)
	hstShow(t, w, s, true)
	var c tickCount
	if err := w.tickSome(append(hstItems(w, "gen/g.go"), hstItems(w, "gen/h.go")[:0]...), true, &c); err != nil {
		t.Fatal(err)
	}
	hstSettle(w, s)
	if d, _ := dwSays(t, w, "one open"); d {
		t.Fatal("premise: Done with gen/h.go open")
	}
	w.markItem(hstItems(w, "gen/h.go")[0])
	if d, n := dwSays(t, w, "after the last tick"); !d || n != 0 {
		t.Errorf("the last tick, no frame since: Done=%v lapsed %d, want Done", d, n)
	}
}

// A hide's build with ticks made meanwhile: Done mid-build says what it
// says once the build lands. Red on editor (the patch hides gen/g.go in the
// painted composite: not Done mid-build, Done once landed, g.go Kept
// shown for its unsaved edit); green under t3/patch-painted-options.
func TestDoneWindowHideRefusedTickAgreesWithLanded(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edit   func(*testing.T, *Workspace)
		done   bool
		lapsed int
	}{
		{"edit above every item", dsEdit, true, 0},
		{"edit in g0", dwEditBody, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, s := hstRig(t)
			w := l.W
			dsOpenG(t, w, s)
			hstTickA(w, s)
			hstShow(t, w, s, true)
			prev := codeStep
			codeStep = 50
			defer func() { codeStep = prev }()
			w.hideSection(reviewdoc.SectionGenerated, true)
			if !w.codeBuilding() {
				t.Fatal("premise: no build")
			}
			var c tickCount
			if err := w.tickSome(append(hstItems(w, "gen/g.go"), hstItems(w, "gen/h.go")...), true, &c); err != nil {
				t.Fatal(err)
			}
			tc.edit(t, w)
			midDone, midLapsed := dwSays(t, w, "mid-build")
			codeStep = prev
			for range 40 {
				s.frame()
			}
			s.until("the builds landed", func() bool { return !w.codeBuilding() && w.ReviewComposite().Doc == w.rv.shown })
			for range 3 {
				s.frame()
			}
			done, lapsed := dwSays(t, w, "landed")
			if midDone != tc.done || midLapsed != tc.lapsed || done != tc.done || lapsed != tc.lapsed {
				t.Errorf("Done/lapsed mid-build %v/%d, landed %v/%d, want %v/%d both", midDone, midLapsed, done, lapsed, tc.done, tc.lapsed)
			}
		})
	}
}
