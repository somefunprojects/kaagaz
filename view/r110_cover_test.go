package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Replaces retired TestZZRevFixUndoChangeUnderTheBand under R110:
// an edit whose line lies hidden under the sticky band is undone on the
// first press and scrolled below the sticky band so the change and its
// mark are visible.
func TestR110UndoChangeUnderStickyBand(t *testing.T) {
	src := stickySrc()
	x := newSticky(t, src)
	ln := lnF + 12
	at := x.ed.text.LineStart(ln)
	x.setSel(0, selection.Caret(at))
	x.typ("_ = 1; /*XYZ*/ ")
	x.frame()
	// Place ln at the top row (covered by the sticky band).
	x.top(ln, 0)
	if !x.ed.band.ok {
		t.Fatal("setup: no sticky band")
	}
	_, lines := x.ed.PaintedRows()
	for _, pl := range lines {
		if pl.Line == ln && pl.R0 <= pl.R1 {
			t.Fatalf("setup: line %d was already painted whole below the band", ln)
		}
	}

	if _, err := x.ed.Exec(x.host, "edit.undo", Args{}); err != nil {
		t.Fatal(err)
	}
	c := x.frame()
	if strings.Contains(x.ed.Text(), "XYZ") {
		t.Fatal("first cmd-Z did not undo XYZ")
	}
	_, lines = x.ed.PaintedRows()
	seen := false
	for _, pl := range lines {
		if pl.Line == ln && pl.R0 <= pl.R1 {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("after undo, line %d is still hidden under the sticky band (bandBottom=%v)", ln, x.ed.bandBottom())
	}
	bandBot := x.ed.bandBottom()
	barBelowBand := false
	for _, f := range c.fills {
		if f.c == x.ed.Theme.Removed && f.r.Min.Y >= bandBot-0.5 {
			barBelowBand = true
			break
		}
	}
	if !barBelowBand {
		t.Fatalf("join bar not drawn below sticky band (bandBottom=%v)", bandBot)
	}
}

// Replaces retired TestZZRevFixUndoChangePushedAlongItsOwnLine under R110:
// an agent inserts a long prefix on the change's own line before the
// person's edit (pushing it onto later wrapped rows or past the right
// edge while line 5's first row stays painted). One cmd-Z undoes it,
// scrolls to the pushed tail, and paints the join mark there.
func TestR110UndoChangePushedAlongItsOwnLine(t *testing.T) {
	for _, wrap := range []bool{true, false} {
		name := "unwrapped"
		if wrap {
			name = "wrapped"
		}
		t.Run(name, func(t *testing.T) {
			doc, ed, sf, frame := rev3View(t, rev3Lines(10), wrap)
			at := doc.Buf.Snapshot().Text().LineStart(4)
			ed.SelectRange(sf, at+6, at+6) // end of "line 5"
			sf.Type("XYZ")
			frame()
			ed.SelectRange(sf, 0, 0)
			frame()
			rev3Agent(t, doc, at, at, strings.Repeat("agent ", 300))
			frame()
			if rowOf(sf.Grid(), "XYZ") >= 0 {
				t.Fatalf("setup: XYZ is still on screen:\n%s", sf.Dump())
			}

			sf.Send(cmdZ(false))
			frame()
			if strings.Contains(doc.Buf.Snapshot().Text().String(), "XYZ") {
				t.Fatal("first cmd-Z did not undo XYZ")
			}
			g := sf.Grid()
			if n := r110Bars(g, ed.Theme.Removed); n != 1 {
				t.Fatalf("after undo, want 1 visible join bar at the pushed tail, got %d:\n%s", n, sf.Dump())
			}
		})
	}
}

// Replaces retired TestZZRevUndoFinalLargeGroupFrameCost under R110:
// undoing a 20,000-place replace-all highlights visible restored text on
// the first press, and subsequent streamed agent edits at EOF do not make
// frames slow.
func TestR110UndoLargeGroupFrameCost(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Log("(timing; also run in -short: it takes about a second)")
	}
	const n = 20000
	doc, ed, sf, frame := rev3View(t, rev3Lines(n), false)
	hl := ed.Theme.Tints.UndoTarget
	snap := doc.Buf.Snapshot()
	var eds []change.Replace
	tx := snap.Text()
	for i := 0; i < n; i++ {
		s := tx.LineStart(i)
		eds = append(eds, change.Replace{Start: s, End: s + 4, Text: "LINE"})
	}
	cs, err := change.New(tx.Len(), eds...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	ed.sync()
	frame()
	agentEnd := func() {
		s := doc.Buf.Snapshot()
		rev3Agent(t, doc, s.Text().Len(), s.Text().Len(), "x")
	}
	timeFrames := func() time.Duration {
		best := time.Hour
		for range 6 {
			agentEnd()
			t0 := time.Now()
			frame()
			best = min(best, time.Since(t0))
		}
		return best
	}
	base := timeFrames()
	sf.Send(cmdZ(false))
	frame()
	if strings.Contains(doc.Buf.Snapshot().Text().Line(0).String(), "LINE") {
		t.Fatal("first cmd-Z did not undo replace-all")
	}
	if cells, _ := r110HLCells(sf.Grid(), hl); cells == 0 {
		t.Fatalf("no visible highlight after undoing replace-all:\n%s", sf.Dump())
	}
	marked := timeFrames()
	t.Logf("frame while agent streams: %v without highlight, %v with %d-place post-undo highlight", base, marked, n)
	if marked > loadbudget.Budget(8*time.Millisecond) && marked > 20*base {
		t.Errorf("post-undo highlight of %d places makes streamed frame %v (baseline: %v)", n, marked, base)
	}
}

// Replaces retired TestZZRevAnchorPageKeyWins under R110:
// pressing PageDown after an undo clears the post-undo highlight and
// scrolls the view away normally.
func TestR110UndoPageKeyClearsAndScrolls(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		name := "unwrapped"
		if wrap {
			name = "wrapped"
		}
		t.Run(name, func(t *testing.T) {
			doc, ed, sf, frame := rev3View(t, rev3Lines(200), wrap)
			hl := ed.Theme.Tints.UndoTarget
			at := doc.Buf.Snapshot().Text().LineStart(100)
			ed.SelectRange(sf, at, at)
			ed.Exec(sf, "delete.wordRight", Args{})
			frame()
			ed.SelectRange(sf, 0, 0)
			frame()

			sf.Send(cmdZ(false))
			frame()
			row := rowOf(sf.Grid(), "line 101")
			if row < 0 {
				t.Fatalf("undo did not scroll to line 101:\n%s", sf.Dump())
			}
			if n, _ := r110HLCells(sf.Grid(), hl); n == 0 {
				t.Fatalf("restored word not highlighted:\n%s", sf.Dump())
			}

			sf.Send(port.Stroke{Key: port.KeyPageDown})
			frame()
			if n, _ := r110HLCells(sf.Grid(), hl); n != 0 {
				t.Fatalf("PageDown did not clear post-undo highlight:\n%s", sf.Dump())
			}
			if r := rowOf(sf.Grid(), "line 101"); r == row {
				t.Fatalf("PageDown did not scroll away: line 101 still on row %d", r)
			}
		})
	}
}

// R110: undoing (and redoing) a replace-all highlights every visible
// changed occurrence and leaves untouched text and lines unhighlighted.
func TestR110ReplaceAllUndoHighlight(t *testing.T) {
	text := "foo one foo\nuntouched line\nbar foo baz\n"
	doc, ed, sf, frame := onePressView(t, text)
	hl := ed.Theme.Tints.UndoTarget

	snap := doc.Buf.Snapshot()
	var eds []change.Replace
	off := 0
	for {
		i := strings.Index(text[off:], "foo")
		if i < 0 {
			break
		}
		s := off + i
		eds = append(eds, change.Replace{Start: s, End: s + 3, Text: "QUUX"})
		off = s + 3
	}
	res := ed.Replace(sf, snap.Rev(), eds, ReplaceOpts{})
	if res.Stale || res.Why != "" {
		t.Fatalf("replace-all setup failed: %+v", res)
	}
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "QUUX one QUUX\nuntouched line\nbar QUUX baz\n" {
		t.Fatalf("setup: %q", got)
	}

	// Undo replace-all: every restored "foo" is highlighted, nothing else.
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != text {
		t.Fatalf("first cmd-Z did not undo replace-all: %q", got)
	}
	g := sf.Grid()
	n, texts := r110HLCells(g, hl)
	if n != 9 || strings.Join(texts, "") != "foofoofoo" {
		t.Fatalf("undo replace-all highlighted %d cells %q, want 9 cells \"foofoofoo\":\n%s", n, texts, sf.Dump())
	}
	if anyBG(g, rowOf(g, "untouched"), hl) {
		t.Fatalf("untouched line was highlighted:\n%s", sf.Dump())
	}

	// Redo replace-all: every "QUUX" is highlighted, nothing else.
	sf.Send(cmdZ(true))
	frame()
	g = sf.Grid()
	n, texts = r110HLCells(g, hl)
	if n != 12 || strings.Join(texts, "") != "QUUXQUUXQUUX" {
		t.Fatalf("redo replace-all highlighted %d cells %q, want 12 cells \"QUUXQUUXQUUX\":\n%s", n, texts, sf.Dump())
	}
	if anyBG(g, rowOf(g, "untouched"), hl) {
		t.Fatalf("redo: untouched line was highlighted:\n%s", sf.Dump())
	}
}

// R110: deletion/join bars use one color (Theme.Removed) both mid-line
// and at line end, and sit strictly beside the caret (never underneath it).
func TestR110JoinBarBesideCaretAndUniformColor(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   int
		do   func(x *harness)
	}{
		{"mid-line typing", 3, func(x *harness) { x.typ("XY") }},
		{"end-of-line Enter", 6, func(x *harness) { x.do("edit.newline") }},
		{"end-of-line typing", 6, func(x *harness) { x.typ("XY") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newHarness(t, "abcdef\nsecond\n")
			x.setSel(0, selection.Caret(tc.at))
			tc.do(x)
			x.frame()
			x.do("edit.undo")
			c := x.frame()

			var caret, bar port.Rect
			hasCaret, hasBar := false, false
			for _, f := range c.fills {
				switch f.c {
				case x.ed.Theme.You:
					caret, hasCaret = f.r, true
				case x.ed.Theme.Removed:
					bar, hasBar = f.r, true
				case x.ed.Theme.Tints.UndoTarget:
					t.Errorf("unexpected UndoTarget fill %+v on pure deletion undo", f.r)
				}
			}
			if !hasCaret || !hasBar {
				t.Fatalf("hasCaret=%v hasBar=%v, want both", hasCaret, hasBar)
			}
			if bar.Min.Y != caret.Min.Y || bar.Max.Y != caret.Max.Y {
				t.Fatalf("bar Y [%v,%v] != caret Y [%v,%v]", bar.Min.Y, bar.Max.Y, caret.Min.Y, caret.Max.Y)
			}
			if bar.Min.X < caret.Max.X {
				t.Fatalf("join bar [%v,%v] overlaps caret [%v,%v]", bar.Min.X, bar.Max.X, caret.Min.X, caret.Max.X)
			}
		})
	}
}
