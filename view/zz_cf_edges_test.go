package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// SMALL: edit.moveLineDown on a folded head swaps the head with unseen hidden
// line lnF+1.
func TestZZCF_MoveLineAtFoldEdge(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.ed.FoldAll()
	x.frame()
	headBefore := x.ed.line(lnF)
	bodyBefore := x.ed.line(lnF + 1)
	x.goTo(x.ed.text.LineStart(lnF))
	x.frame()
	x.do("edit.moveLineDown")
	x.frame()
	if x.ed.line(lnF) == bodyBefore && x.ed.line(lnF+1) == headBefore {
		t.Errorf("edit.moveLineDown on folded head swapped head with unseen hidden line %d (%q)", lnF+1, bodyBefore)
	}
}

// SMALL: when the last line of the file is hidden inside a fold, MaxScroll uses
// RowTop(n-1) == Total(), pushing the last visible line almost wholly off-screen.
func TestZZCF_MaxScrollLastLineFolded(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n")
	for i := range 30 {
		fmt.Fprintf(&b, "// line %d\n", i)
	}
	b.WriteString("func F() {\n\tx := 1\n\ty := 2\n}")
	x := newSticky(t, b.String())
	x.frame()
	x.ed.FoldAll()
	x.frame()
	headLine := 31
	x.ed.scrollBy(ToUnits(100000))
	x.frame()
	if top := x.ed.lineTop(headLine); top < -1 {
		t.Errorf("scrolling to bottom with last line folded pushed last visible line (%d) off top: lineTop=%.2f", headLine, top)
	}
}

// SMALL: clicking '>' after an unpainted agent edit inside a fold passes Aim
// (head line unchanged) and re-folds F over the unseen agent edit.
func TestZZCF_AimStaleClickRefoldsAgentEdit(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.ed.FoldAll()
	x.frame()
	at := port.Point{X: x.ed.foldColX() + x.ed.foldColW()/2, Y: x.ed.lineTop(lnF) + 5}
	snap := x.doc.Buf.Snapshot()
	o := snap.Text().LineStart(lnF + 5)
	ch, err := change.New(snap.Text().Len(), change.Replace{Start: o, End: o, Text: "// agent note\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: ch}); err != nil {
		t.Fatal(err)
	}
	if to, ok := x.ed.Aim(at); ok {
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: to, Clicks: 1})
		x.release()
		x.frame()
		if x.ed.Folded(lnF) != 0 {
			t.Errorf("clicking '>' after an unpainted agent edit inside F re-folded F over the unseen edit (Folded=%d)", x.ed.Folded(lnF))
		}
	}
}

// SMALL: Shift+Down from a folded head ends at LineStart(endF+1); selLine backs
// up onto hidden line endF, making the selection's '+' comment button vanish.
func TestZZCF_SelectionSpanningFoldCommentButton(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.ed.OnComment = func(_ port.Host, _ TextView, from, to int) {}
	x.ed.FoldAll()
	x.goTo(x.ed.text.LineStart(lnF))
	x.frame()
	x.key(port.KeyDown, port.ModShift)
	x.frame()
	if line, _, sel, ok := x.ed.CommentButton(); !ok || !sel {
		t.Errorf("comment button vanished for Shift+Down selection spanning fold (ok=%v sel=%v line=%d)", ok, sel, line)
	}
}

// NIT: hovering over a fold caret in the gutter returns UnderNothing (arrow)
// instead of UnderAction (hand).
func TestZZCF_UnderAtFoldCaret(t *testing.T) {
	x := newSticky(t, stickySrc())
	x.frame()
	at := port.Point{X: x.ed.foldColX() + x.ed.foldColW()/2, Y: x.ed.lineTop(lnF) + 5}
	if u := x.ed.UnderAt(at); u.Kind != UnderAction {
		t.Errorf("UnderAt on fold caret = %v, want UnderAction", u.Kind)
	}
}
