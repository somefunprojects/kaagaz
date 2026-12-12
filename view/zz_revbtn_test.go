package view

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Reviewer (rev-btn-acp): the comment button's places follow edits
// with rope.Left (btnFollowEdits). A line start kept with Left stays before
// text inserted exactly there, so when an agent inserts whole lines at the
// start of the line the drag began on, the drag's first line becomes the
// agent's new line, not the line the person pressed. What the person sees:
// they drag the button from "three" to "four", an agent adds a line above
// "three" meanwhile, and the comment box opens on "new".."four".
func TestZZRevBtnDragStartFollowsItsLineAcrossAgentInsert(t *testing.T) {
	doc := NewDocument("one\ntwo\nthree\nfour\n", buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.NoStats, ed.NoStatus = true, true
	var got []string
	ed.OnComment = func(_ port.Host, tv TextView, from, to int) {
		got = append(got, fmt.Sprintf("%q", tv.Text.String()[from:to]))
	}
	sf := textsurface.New(ed, textsurface.Options{Cols: 30, Rows: 8})
	now := time.Unix(1000, 0)
	frame := func() { now = now.Add(20 * time.Second); sf.Frame(now) }
	frame()

	sf.Send(port.PointerEvent{Kind: port.PointerMove, Pos: at(2, 20)}) // over "three"
	frame()
	l, p, _, ok := ed.CommentButton()
	if !ok || l != 2 {
		t.Fatalf("button on line %d (%v), want 2", l, ok)
	}
	sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	sf.Send(port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: p.Y + 21}}) // onto "four"
	frame()

	// an agent inserts a whole line at the start of "three"
	cur := doc.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: 8, End: 8, Text: "new\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	frame()
	sf.Send(port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: p.X, Y: p.Y + 2*21}}) // "four", one row lower now
	if len(got) != 1 || got[0] != `"three\nfour"` {
		t.Fatalf("commented %v, want [\"three\\nfour\"] (the lines dragged over)", got)
	}
}

// Reviewer (rev-btn-acp): with a selection, a press on the number of
// another line does nothing at all. btnPress takes it as "show the button
// there" (tapOK) and swallows it, but btnWant keeps the selection's button,
// so nothing shows, the caret does not move, the selection stays. Before
// the button the press put the caret on that line. What the person sees: a
// click (or a tap) on a line number while text is selected is dead.
func TestZZRevBtnPressOnAnotherLinesNumberWithSelectionIsNotDead(t *testing.T) {
	x := newBtnRig(t, "one\ntwo\nthree\nfour\n", false)
	x.sf.Send(port.PointerEvent{Kind: port.PointerPress, Pos: at(1, 8), Clicks: 3}, port.PointerEvent{Kind: port.PointerRelease, Pos: at(1, 8)})
	x.frame()
	if b := x.button(); b != "1 sel" {
		t.Fatalf("button = %s, want 1 sel", b)
	}
	before := x.ed.Selections().Main()
	num := port.Point{X: 30, Y: 3*21 + 10} // the number of line 4
	x.send(port.PointerPress, num, time.Second)
	x.send(port.PointerRelease, num, time.Second)
	x.frame()
	if x.ed.Selections().Main() == before && x.button() == "1 sel" && len(x.got) == 0 {
		t.Fatalf("a press on line 4's number changed nothing: selection %v, button %s, no comment", before, x.button())
	}
}
