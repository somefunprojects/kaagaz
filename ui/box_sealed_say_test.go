package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// A draft that stops being one while it is in the comment box is named by
// what happened to it (fix2-fl2-box round 2): "removed" when it is gone,
// its state otherwise, not "sent" whatever it was. Text typed there is a
// new draft either way, and nothing typed is lost.
func TestBoxSaysWhatBecameOfItsDraft(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		act        func(b *comments.Book, id comments.ID) error
	}{
		{"removed", "was removed", func(b *comments.Book, id comments.ID) error { return b.Delete(id) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n\nfunc A() {}\n"})
			s.landed()
			d := s.driver()
			if err := d.GoTo("func A"); err != nil {
				t.Fatal(err)
			}
			d.Chord('K', port.ModCmd)
			d.Type("first words")
			d.Key(port.KeyEnter, 0)
			s.frame()
			var v comments.View
			for _, c := range w.commentList() {
				if c.Body == "first words" {
					v = c
				}
			}
			if v.ID == "" {
				t.Fatal("no draft was made")
			}
			w.openDraft(s.h, v.ID, 0, -1)
			s.frame()
			if w.comp == nil || w.comp.edit != v.ID {
				t.Fatal("the box did not open on the draft")
			}
			if err := tc.act(w.cfg.Book, v.ID); err != nil {
				t.Fatal(err)
			}
			d.Key(port.KeyEnd, 0)
			d.Type(" and more")
			d.Key(port.KeyEnter, 0)
			s.frame()
			if w.comp != nil {
				t.Fatal("enter left the box open")
			}
			if msg := w.Message(); !strings.Contains(msg, tc.want) || !strings.Contains(msg, "new draft") {
				t.Fatalf("the strip says %q, want %q and a new draft", msg, tc.want)
			}
			n := 0
			for _, c := range w.commentList() {
				if c.Body == "first words and more" && c.State == comments.Open {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("%d drafts hold what was typed, want 1", n)
			}
		})
	}
}
