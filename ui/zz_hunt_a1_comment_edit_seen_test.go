package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// Angle 1 — R84 / R93 comment accuracy: CmdCommentEdit (editAtCaret) skips
// codeMoved / SeenAsIs. Both ui/comments.go:572 and view/painted.go:305 state
// that codeMoved/SeenAsIs is the single check for every comment gesture
// (including editing a draft at the caret), yet editAtCaret opens the comment
// box on lines that an agent edited since the last painted frame or that are
// scrolled completely off screen.
func TestZZHuntA1CommentEditBypassesSeenAsIs(t *testing.T) {
	t.Run("AgentEditedLineSinceLastFrame", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, map[string]string{
			"a.go": "package p\n\nfunc Alpha() {\n\treturn\n}\n",
		})
		s.size = port.Point{X: 800, Y: 400}
		w.Event(s.h, port.FocusEvent{Focused: true})
		s.settle()
		if err := w.Open(s.h, "a.go", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		s.frame()

		txt := w.cur.ed.Text()
		off := strings.Index(txt, "func Alpha()")
		if off < 0 {
			t.Fatal("premise: func Alpha() not found")
		}
		if _, err := w.cfg.Book.Add("a.go", comments.Selection{
			Rev:   uint64(w.cur.doc.Buf.Snapshot().Rev()),
			Start: off,
			End:   off + len("func Alpha()"),
			Quote: "func Alpha()",
		}, "check alpha", comments.Human); err != nil {
			t.Fatal(err)
		}
		w.bookChanged()
		w.cur.ed.SelectRange(s.h, off, off)
		s.frame()

		// Agent rewrites the commented line; no frame paints the new text yet.
		if _, err := w.cur.ed.AgentReplace(off, off+len("func Alpha()"), "func Renamed()"); err != nil {
			t.Fatal(err)
		}

		// Control check: CmdComment must refuse the unseen agent-edited line.
		w.Run(s.h, CmdComment)
		if w.Composing() {
			t.Fatal("premise: CmdComment should refuse unseen agent-edited line")
		}
		// Reset hold without painting a new frame (line is still unseen as-is).
		w.unholdKeys(s.h)

		// CmdCommentEdit on the same unseen agent-edited line must also refuse.
		w.Run(s.h, CmdCommentEdit)
		if w.Composing() {
			t.Fatalf("CmdCommentEdit opened the comment box on an unseen agent-edited line (msg=%q)", w.Message())
		}
	})

	t.Run("DraftLineScrolledOffScreen", func(t *testing.T) {
		w, _, s := gatedWorkspace(t, map[string]string{
			"a.go": neonLines(80),
		})
		s.size = port.Point{X: 800, Y: 250}
		w.Event(s.h, port.FocusEvent{Focused: true})
		s.settle()
		if err := w.Open(s.h, "a.go", nil); err != nil {
			t.Fatal(err)
		}
		s.settle()
		s.frame()

		txt := w.cur.ed.Text()
		off := strings.Index(txt, "line 002")
		if off < 0 {
			t.Fatal("premise: line 002 not found")
		}
		if _, err := w.cfg.Book.Add("a.go", comments.Selection{
			Rev:   uint64(w.cur.doc.Buf.Snapshot().Rev()),
			Start: off,
			End:   off + len("line 002 of the file"),
			Quote: "line 002 of the file",
		}, "draft on line 2", comments.Human); err != nil {
			t.Fatal(err)
		}
		w.bookChanged()
		// Place caret on line 2, then scroll way down so line 2 is off screen.
		w.cur.ed.SelectRange(s.h, off, off)
		s.frame()
		w.cur.ed.Event(s.h, port.ScrollEvent{Delta: port.Point{Y: 2000}})
		s.frame()
		if w.cur.ed.TopLine() < 10 {
			t.Fatalf("premise: expected line 2 to be scrolled off screen, TopLine=%d", w.cur.ed.TopLine())
		}

		// Control check: CmdComment must refuse off-screen line 2.
		w.Run(s.h, CmdComment)
		if w.Composing() {
			t.Fatal("premise: CmdComment should refuse off-screen line")
		}
		w.unholdKeys(s.h)

		// CmdCommentEdit must also refuse off-screen line 2.
		w.Run(s.h, CmdCommentEdit)
		if w.Composing() {
			t.Fatalf("CmdCommentEdit opened the comment box on off-screen line 2 (TopLine=%d, msg=%q)", w.cur.ed.TopLine(), w.Message())
		}
	})
}
