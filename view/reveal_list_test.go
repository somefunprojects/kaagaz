package view

import (
	"fmt"
	"math"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// The jump rule in a List (a multibuffer, the review pane): Editor.Jump in
// an item and List.RevealOffset (find in the multibuffer) centre a target
// off screen and scroll nothing for one wholly on it.

// listRow is the screen span of the row of byte off of item id, from the
// last frame.
func listRow(t *testing.T, x *listHarness, id ItemID, off int) (top, bot float32, ok bool) {
	t.Helper()
	for _, v := range x.l.vis {
		if v.id == id {
			ed := x.l.EditorOf(id)
			rt, rb := ed.offsetSpan(off)
			return v.top + float32(rt.Px()), v.top + float32(rb.Px()), true
		}
	}
	return 0, 0, false
}

func listLanded(t *testing.T, x *listHarness, what string, id ItemID, off int, stay bool, before []visItem) {
	t.Helper()
	top, bot, ok := listRow(t, x, id, off)
	if !ok || top < -0.5 || bot > x.H+0.5 {
		t.Fatalf("%s: target row %v at %.1f..%.1f of %.1f: not wholly in view", what, ok, top, bot, x.H)
	}
	if stay {
		if len(before) == 0 || before[0].id != x.l.vis[0].id || before[0].top != x.l.vis[0].top {
			t.Fatalf("%s: target on screen, yet the list scrolled", what)
		}
		return
	}
	if mid := (top + bot) / 2; math.Abs(float64(mid-x.H/2)) > float64(bot-top)/2+0.5 {
		t.Fatalf("%s: target row's middle at %.1f, the view's at %.1f: not centred", what, mid, x.H/2)
	}
}

func longList(t *testing.T) (*listHarness, []*Document) {
	var items []Item
	var docs []*Document
	for i := range 40 {
		doc := NewDocument(lines(60, fmt.Sprintf("f%d", i)), buffer.Options{})
		docs = append(docs, doc)
		head := headItem(ItemID(1000+i), HeadFile, HeadCell{Role: CellPath, Text: fmt.Sprintf("f%d.go", i)})
		it, _ := excerptOf(t, ItemID(i+1), doc, offOfLine(doc, 5), offOfLine(doc, 15))
		items = append(items, head, it)
	}
	return newListHarness(t, items...), docs
}

func TestJumpRuleListRevealOffset(t *testing.T) {
	x, docs := longList(t)
	before := append([]visItem(nil), x.l.vis...)
	off := offOfLine(docs[0], 8)
	x.l.RevealOffset(1, off)
	x.frame()
	listLanded(t, x, "list: reveal on screen", 1, off, true, before)
	off = offOfLine(docs[30], 9)
	x.l.RevealOffset(31, off)
	x.frame()
	listLanded(t, x, "list: reveal below", 31, off, false, nil)
	off = offOfLine(docs[3], 9)
	x.l.RevealOffset(4, off)
	x.frame()
	listLanded(t, x, "list: reveal above", 4, off, false, nil)
}

func TestJumpRuleListEditorJump(t *testing.T) {
	x, docs := longList(t)
	x.l.FocusItem(x.h, 25)
	x.frame()
	ed := x.l.EditorOf(25)
	if ed == nil {
		t.Fatal("no editor for item 25")
	}
	off := offOfLine(docs[24], 10)
	ed.Jump(listHost{x.h}, off, off)
	x.frame()
	listLanded(t, x, "list: jump in item 25", 25, off, false, nil)
	before := append([]visItem(nil), x.l.vis...)
	off = offOfLine(docs[24], 12)
	ed.Jump(listHost{x.h}, off, off)
	x.frame()
	listLanded(t, x, "list: jump on screen", 25, off, true, before)
	// a person's wheel between a jump and the frame wins
	x.l.FocusItem(x.h, 5)
	x.frame()
	ed = x.l.EditorOf(5)
	before = append([]visItem(nil), x.l.vis...)
	ed.Jump(listHost{x.h}, offOfLine(docs[4], 10), offOfLine(docs[4], 10))
	x.l.Event(x.h, port.ScrollEvent{Delta: port.Point{Y: 30}})
	x.frame()
	if x.l.vis[0].id != before[0].id || math.Abs(float64(x.l.vis[0].top-(before[0].top-30))) > 0.5 {
		t.Fatalf("list: wheel of 30 after a jump: first item %d at %.1f, was %d at %.1f", x.l.vis[0].id, x.l.vis[0].top, before[0].id, before[0].top)
	}
}
