package view

import (
	"strings"
	"testing"
)

// Reviewer (rev2-undo-anchor). R84: "edits elsewhere, and the scroll they
// cause, never refuse"; R60a: no press sequence loops. The target line N
// (line 10 of 40, on the screen) is painted; an agent then edits only
// other lines before the press.

func rev2Seen(t *testing.T, edit func(doc *Document, n int), host bool) (bool, string) {
	t.Helper()
	doc, ed, sf, frame := rev3View(t, rev3Lines(40), false)
	tx := doc.Buf.Snapshot().Text()
	a, b := tx.LineStart(9), tx.LineEnd(9) // "line 10"
	if host {
		ed.Jump(sf, a, b)
	} else {
		ed.SelectRange(sf, a, a)
	}
	frame()
	frame()
	edit(doc, 9)
	tx = doc.Buf.Snapshot().Text()
	i := strings.Index(tx.String(), "line 10\n")
	if host {
		return ed.SeenAsIs(i, i+len("line 10"), true), tx.String()[:40]
	}
	return ed.SeenAsIs(i, i, false), tx.String()[:40]
}

func TestZZRev2AnchorEditsElsewhere(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(doc *Document, n int)
	}{
		{"the line right above removed", func(doc *Document, n int) {
			tx := doc.Buf.Snapshot().Text()
			rev3Agent(t, doc, tx.LineStart(n-1), tx.LineStart(n), "")
		}},
		{"a line put below it, as Enter at its end", func(doc *Document, n int) {
			tx := doc.Buf.Snapshot().Text()
			rev3Agent(t, doc, tx.LineEnd(n), tx.LineEnd(n), "\nagent")
		}},
		{"the line right below removed with its break before it", func(doc *Document, n int) {
			tx := doc.Buf.Snapshot().Text()
			rev3Agent(t, doc, tx.LineEnd(n), tx.LineEnd(n+1), "")
		}},
		{"five lines put at its start", func(doc *Document, n int) {
			tx := doc.Buf.Snapshot().Text()
			rev3Agent(t, doc, tx.LineStart(n), tx.LineStart(n), strings.Repeat("agent\n", 5))
		}},
	} {
		for _, host := range []bool{false, true} {
			if ok, txt := rev2Seen(t, c.edit, host); !ok {
				t.Errorf("%s (host selection %v): the target line was painted and is byte-identical, yet refused (%q)", c.name, host, txt)
			}
		}
	}
}

// R60a: the agent removes the line right above the target every frame (a
// block deleted bottom up); the person presses after each edit, before the
// frame. One press must act within the stream.
func TestZZRev2AnchorDeleteAboveStreamLoops(t *testing.T) {
	doc, ed, sf, frame := rev3View(t, rev3Lines(40), false)
	tx := doc.Buf.Snapshot().Text()
	ed.SelectRange(sf, tx.LineStart(29), tx.LineStart(29))
	frame()
	for range 20 {
		tx = doc.Buf.Snapshot().Text()
		i := strings.Index(tx.String(), "line 30\n")
		n := tx.OffsetToPoint(i).Line
		rev3Agent(t, doc, tx.LineStart(n-1), i, "")
		i = strings.Index(doc.Buf.Snapshot().Text().String(), "line 30\n")
		if ed.SeenAsIs(i, i, false) {
			return
		}
		frame()
	}
	t.Fatal("20 presses during a stream deleting the line right above: refused every time, a loop")
}
