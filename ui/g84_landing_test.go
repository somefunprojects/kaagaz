package ui

// R84: a definition that lands on a box parks it, and the words that follow
// edit nothing.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

func TestG84DefinitionLandsOnABox(t *testing.T) {
	for name, to := range map[string][]string{"one, in another file": {"b.go"}, "several": {"b.go", "c.go"}} {
		t.Run(name, func(t *testing.T) {
			r := newDefRig(t)
			w := r.w
			text := w.cur.doc.Buf.Snapshot().Text()
			z := text.LineEnd(0)
			v, err := w.cfg.Book.Add("a.go", comments.Selection{Rev: uint64(w.cur.doc.Buf.Snapshot().Rev()), Start: 0, End: z, Quote: text.Slice(0, z).String()}, "a draft", comments.Human)
			if err != nil {
				t.Fatal(err)
			}
			w.bookChanged()
			r.frame()
			a := r.click("Helper")
			w.openDraft(r.h, v.ID, 0, -1) // by a press: no key (R72)
			r.frame()
			a.answer <- defAt(to...)
			r.settle()
			if w.comp != nil {
				t.Fatalf("premise: it did not land: %q", w.Message())
			}
			r.driver().Type("meant for the box")
			w.Event(r.h, port.PasteEvent{Text: "meant for the box"})
			r.frame()
			if d := w.Dirty(); len(d) > 0 {
				t.Errorf("TYPED INTO CODE: %v (%q)", d, w.Message())
			}
		})
	}
}
