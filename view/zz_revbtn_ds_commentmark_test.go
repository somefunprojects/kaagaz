package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// Found by an independent reviewer (rev-btn-acp), re-run and kept.
// zz_ds: Feature 1 (comment button, R47.7). When the pane takes no comment
// now (CommentReady false: the workspace's comment box is open), btnOn is
// false and no button is painted. The gutter cell of a commented line then
// belongs to the comment's mark again, as it does when OnComment is nil
// (TestCommentButtonNoPaneNoButton). But markX1 still cuts the mark off at
// the button's column whenever OnComment is set, so the right half of a
// comment's gutter mark is dead: hovering it no longer names the comment
// and a press there is not the mark's.
func TestZZDSCommentMarkKeepsTheGutterWhileNoButton(t *testing.T) {
	doc := NewDocument("one\ntwo\nthree\n", buffer.Options{})
	t.Cleanup(doc.Close)
	ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.NoStats, ed.NoStatus = true, true
	ed.OnComment = func(port.Host, TextView, int, int) {}
	ed.CommentReady = func() bool { return false } // a comment box is open: no button
	ed.Marks = func(snap *buffer.Snapshot, from, to int) []decor.Mark {
		ls := snap.Text().LineStart(1) // a comment on line 2
		return []decor.Mark{{From: ls, To: ls + 1, Shape: decor.MarkDiamond, Color: ed.Theme.NeedsYou, ID: "c1"}}
	}
	sf := textsurface.New(ed, textsurface.Options{Cols: 30, Rows: 6})
	sf.Frame(time.Unix(1000, 0))
	if _, _, _, ok := ed.CommentButton(); ok {
		t.Fatal("a button was shown while CommentReady is false")
	}
	// x = 15 is the right half of the comment cell, the button's part when
	// one shows on the line; with no button there (and as with OnComment
	// nil) it is the mark's own target. (Amended for Piyush's gutter of
	// 2026-11-21, comment cell left of the number: was x = 30, the old
	// button part right of the mark column.)
	p := port.Point{X: 15, Y: 1*21 + 10}
	if id, ok := ed.MarkAt(p); !ok || id != "c1" {
		t.Errorf("MarkAt(%v) = %q, %v; the mark lost part of its gutter to a button that is not there", p, id, ok)
	}
}
