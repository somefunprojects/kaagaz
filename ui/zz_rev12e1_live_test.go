package ui

// The four live bugs E1's builder reported and did not fix (a-d): the same
// wrong aim after a press on another file's head.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// rev12e1OtherHead leaves the caret in b.txt and presses a.go's item head.
func rev12e1OtherHead(t *testing.T) *r801Rig {
	t.Helper()
	r := newR801(t)
	it := r.w.ReviewComposite().Doc.Items[0]
	if it.NewPath != "a.go" {
		t.Fatalf("premise: the first head is of %q", it.NewPath)
	}
	r.goTo("b two")
	if c := r.w.caretItem(); c == nil || c.NewPath != "b.txt" {
		t.Fatal("premise: the caret is not in b.txt")
	}
	r.press(r.head(), 1)
	r.frames()
	return r
}

func TestRev12E1LiveAMarkKey(t *testing.T) {
	r := rev12e1OtherHead(t)
	was := r.w.caretItem().State
	r.s.driver().Press("ctrl-alt-E")
	r.s.settle()
	for _, it := range r.w.ReviewComposite().Doc.Items {
		if it.NewPath == "b.txt" && it.State != was {
			t.Fatalf("a: cmd-E after a press on a.go's head marked b.txt's item %v: %q", it.State, r.w.Message())
		}
	}
}

func TestRev12E1LiveBEdits(t *testing.T) {
	t.Skip("listed, not fixed (older, manager narrowed): after a press on a head typing, paste and delete still act at the caret; the full fix is draft fl12-e1-root-wip 8ea44a95 (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	for _, c := range []struct {
		name string
		do   func(r *r801Rig)
	}{
		{"typing", func(r *r801Rig) { r.s.driver().Type("z") }},
		{"paste", func(r *r801Rig) { r.w.Event(r.s.h, port.PasteEvent{Text: "pasted"}) }},
		{"delete", func(r *r801Rig) { r.stroke(port.KeyDelete, 0) }},
		{"cut", func(r *r801Rig) { r.s.driver().Chord('X', 0) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := rev12e1OtherHead(t)
			_, ed := r.w.ReviewList().Focused()
			before := ed.Text()
			c.do(r)
			if got := ed.Text(); got != before {
				t.Fatalf("b: %s after a press on a.go's head edited b.txt: %q, was %q", c.name, got, before)
			}
		})
	}
}

func TestRev12E1LiveCItemToFile(t *testing.T) {
	t.Skip("listed, not fixed (older, manager narrowed): after a press on a head item-to-file opens the place of the caret (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	r := rev12e1OtherHead(t)
	r.w.Run(r.s.h, CmdItemToFile)
	r.s.settle()
	if r.w.cur.path == "b.txt" {
		t.Fatal("c: item-to-file after a press on a.go's head opened b.txt")
	}
}

func TestRev12E1LiveDCommentDelete(t *testing.T) {
	t.Skip("listed, not fixed (older, manager narrowed): comment-delete removes the comment selected in the tray wherever the last press was (twelfth manager, 2026-11-23; see notes/NEXT.md)")
	r := newR801(t)
	r.goTo("b two")
	r.commentsOn("premise", "b two")
	r.s.driver().Type("keep me")
	r.stroke(port.KeyEnter, 0)
	r.frames()
	id := r.w.TraySelected()
	if v, ok := r.w.cfg.Book.Get(id); !ok || v.Path != "b.txt" || r.w.Summary().Drafts != 1 {
		t.Fatal("premise: no draft selected in b.txt")
	}
	r.press(r.head(), 1) // a.go's
	r.frames()
	r.stroke(port.KeyBackspace, port.ModCmd|port.ModAlt|port.ModShift)
	if r.w.Summary().Drafts != 1 {
		t.Fatalf("d: comment-delete after a press on a head removed draft %s", id)
	}
}
