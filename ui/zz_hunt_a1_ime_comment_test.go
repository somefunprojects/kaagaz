package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Angle 1 — R91 IME composition in the comment box.
// While an IME composition is open in the comment box (w.comp.ed.Composing()),
// Enter and Escape belong to the IME / editor (matching ui/find.go:191 and
// view/command.go:519): Enter must not submit raw uncommitted marked text and
// close the box, and Escape must end the composition in place rather than
// parking and closing the comment box.
func TestZZHuntA1IMECommentBoxEnterAndEscape(t *testing.T) {
	openAndCompose := func(t *testing.T) *defRig {
		t.Helper()
		r := newDefRig(t)
		at := strings.Index(r.text(), "Helper")
		if at < 0 {
			t.Fatal("premise: Helper not found")
		}
		r.w.cur.ed.SelectRange(r.h, at, at+len("Helper"))
		r.frame()
		r.w.Run(r.h, CmdComment)
		r.frame()
		if r.w.comp == nil || r.w.target() != paneComposer {
			t.Fatalf("premise: comment box did not open (msg=%q)", r.w.Message())
		}
		ti := r.w.TextInput()
		ti.ReplaceText(0, 0, "nihon")
		ti.SetMarkedRange(0, 5)
		ti.SetSelection(5, 5)
		r.frame()
		if !r.w.comp.ed.Composing() {
			t.Fatal("premise: comment box is not composing")
		}
		return r
	}

	t.Run("EnterDuringCompositionDoesNotSubmitRawMarkedText", func(t *testing.T) {
		r := openAndCompose(t)
		// Pressing Enter while composing belongs to the IME (candidate confirm),
		// not Workspace.key's confirmComment.
		r.w.Event(r.h, port.Stroke{Key: port.KeyEnter})
		r.frame()
		if r.w.comp == nil {
			t.Fatalf("Enter during IME composition closed the comment box and submitted raw marked text (drafts=%d, msg=%q)",
				r.w.Summary().Drafts, r.w.Message())
		}
		if n := len(r.w.cfg.Book.List("")); n != 0 {
			t.Fatalf("Enter during IME composition added %d comment(s) with uncommitted text", n)
		}
	})

	t.Run("EscapeDuringCompositionEndsCompositionWithoutClosingBox", func(t *testing.T) {
		r := openAndCompose(t)
		// Pressing Escape while composing ends the composition inside the box
		// (view/command.go:520), keeping the comment box open for further editing.
		r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
		r.frame()
		if r.w.comp == nil {
			t.Fatalf("Escape during IME composition closed and parked the comment box instead of ending composition in place (drafts=%d, msg=%q)",
				r.w.Summary().Drafts, r.w.Message())
		}
		if r.w.comp.ed.Composing() {
			t.Fatal("Escape did not end the IME composition in the comment box")
		}
	})
}
