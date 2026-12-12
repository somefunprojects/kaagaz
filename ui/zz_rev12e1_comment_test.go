package ui

// Reviewer of E1 (R80.1). "Must still be true": comments on code work exactly
// as before after the gutter's +, a mark or a box. In every case here the
// caret (or the selection) is on the code the press was on, so there is no
// old place to guard against; at 49057a1 each of these passes.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// rev12e1Plus presses the + shown on the caret's own line (or selection).
func rev12e1Plus(r *r801Rig, code port.Point) {
	r.t.Helper()
	r.w.Event(r.s.h, port.PointerEvent{Kind: port.PointerMove, Pos: code})
	r.frames()
	_, _, plus, _, ok := r.w.MultibufferCommentButton()
	if !ok {
		r.t.Fatal("premise: no + on the line")
	}
	r.press(plus, 1)
	if r.w.comp == nil {
		r.t.Fatalf("premise: the + opened no box: %q", r.w.Message())
	}
}

// rev12e1Leave ends the box and waits for the frame after it.
func rev12e1Leave(r *r801Rig, typed string) {
	r.t.Helper()
	if typed == "" {
		r.stroke(port.KeyEscape, 0)
	} else {
		r.s.driver().Type(typed)
		r.stroke(port.KeyEnter, 0)
	}
	r.frames()
	if r.w.comp != nil || r.w.target() != paneRight {
		r.t.Fatalf("premise: the keys are not back in the review: %q", r.w.Focus())
	}
}

func rev12e1MBMark(r *r801Rig, id comments.ID) port.Point {
	r.t.Helper()
	for _, m := range r.w.MultibufferMarks() {
		if m.ID == id {
			return m.At
		}
	}
	r.t.Fatal("premise: no mark in the multibuffer")
	return port.Point{}
}

func TestRev12E1PlusOnTheCaretsLineThenCmdK(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		r := newR801(t)
		r.multibuffer()
		code := r.caretPoint()
		r.press(code, 1)
		rev12e1Plus(r, code)
		quote := r.w.comp.sel.Quote
		rev12e1Leave(r, "")
		r.commentsOn("cmd-K after + on the caret's own line", quote)
	})
	t.Run("added", func(t *testing.T) {
		r := newR801(t)
		r.multibuffer()
		code := r.caretPoint()
		r.press(code, 1)
		rev12e1Plus(r, code)
		rev12e1Leave(r, "why two?")
		id := r.w.commentList()[0].ID
		r.cmdK()
		if r.w.comp == nil || r.w.comp.edit != id {
			t.Fatalf("R56a: cmd-K on the line just commented did not open its draft: %q", r.w.Message())
		}
	})
}

func TestRev12E1PlusOnTheSelectionThenCmdK(t *testing.T) {
	r := newR801(t)
	r.multibuffer()
	code := r.caretPoint()
	r.press(code, 1)
	for range 4 {
		r.stroke(port.KeyRight, port.ModShift)
	}
	r.frames()
	rev12e1Plus(r, code)
	quote := r.w.comp.sel.Quote
	rev12e1Leave(r, "")
	r.commentsOn("cmd-K after the selection's own +", quote)
}

func TestRev12E1MarkOnTheCaretsLineThenTheCommentKeys(t *testing.T) {
	for _, where := range []string{"code view", "multibuffer"} {
		for _, key := range []string{CmdComment, CmdCommentBox, CmdCommentEdit} {
			t.Run(where+"/"+key, func(t *testing.T) {
				r := newR801(t)
				r.draft("why two?")
				id := r.w.TraySelected()
				var at port.Point
				if where == "multibuffer" {
					r.multibuffer()
					r.press(r.caretPoint(), 1) // line 3, the draft's
					r.frames()
					at = rev12e1MBMark(r, id)
				} else {
					r.press(r.code, 1)
					r.frames()
					var ok bool
					if at, ok = r.w.CodeMarkOf(id); !ok {
						t.Fatal("premise: no mark")
					}
				}
				r.press(at, 1)
				if !r.w.BoxOpen(id) {
					t.Fatal("premise: the mark opened no box")
				}
				r.frames()
				switch key {
				case CmdCommentBox:
					r.s.driver().Press("ctrl-alt-K")
					if r.w.BoxOpen(id) {
						t.Fatalf("cmd-shift-K did not close the box its mark just opened on the caret's line: %q", r.w.Message())
					}
					return
				case CmdCommentEdit:
					r.s.driver().Press("ctrl-alt-shift-K")
				default:
					r.cmdK()
				}
				if r.w.comp == nil || r.w.comp.edit != id {
					t.Fatalf("%s did not open the draft on the caret's line: %q", key, r.w.Message())
				}
			})
		}
	}
}

func TestRev12E1MarkKeepsTheCloseHint(t *testing.T) {
	r := newR801(t)
	r.draft("why two?")
	id := r.w.TraySelected()
	r.multibuffer()
	r.press(r.caretPoint(), 1)
	r.frames()
	r.press(rev12e1MBMark(r, id), 1)
	r.frames()
	hints := strings.Join(r.w.Hints(), " | ")
	if !strings.Contains(hints, "close comment") {
		t.Fatalf("the key line lost cmd-shift-K for the box open on the caret's line: %q", hints)
	}
}

func TestRev12E1BoxOnTheCaretsLineThenCmdK(t *testing.T) {
	r := newR801(t)
	r.draft("why two?")
	id := r.w.TraySelected()
	r.press(r.code, 1)
	r.s.driver().Press("ctrl-alt-K")
	r.frames()
	var at port.Point
	found := false
	fid, _ := r.w.ReviewList().Focused()
	vt, ok := r.w.ReviewList().TextOrigin(fid)
	if !ok {
		t.Fatal("premise: the caret's excerpt is not painted")
	}
	for _, h := range r.w.box.hits {
		if h.pane == paneRight && h.id == id {
			at, found = reviewPoint(r.w, port.Point{X: (h.r.Min.X + h.r.Max.X) / 2, Y: vt + (h.r.Min.Y+h.r.Max.Y)/2}), true
		}
	}
	if !found {
		t.Fatal("premise: no box on the caret's line")
	}
	r.press(at, 1)
	if r.w.comp == nil || r.w.comp.edit != id {
		t.Fatalf("premise: the box's draft did not open: %q", r.w.Message())
	}
	rev12e1Leave(r, "")
	r.cmdK()
	if r.w.comp == nil || r.w.comp.edit != id {
		t.Fatalf("cmd-K on the draft's line after a press on its box: %q", r.w.Message())
	}
}
