package ui

import (
	"testing"
)

// Closing a file must release its buffer from navigation history entries;
// navPlace.view must not keep the closed tab/editor/buffer alive in memory.
func TestZZNeonNavClosedBufferNotPinnedByView(t *testing.T) {
	w, _, s := newNav(t)
	s.navGoto(40)
	buf := w.cur.doc.Buf
	s.open("b.go")
	if err := w.CloseFile(s.h, "a.go"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs["a.go"] != nil {
		t.Fatal("premise: a.go still open")
	}
	for _, p := range append(append([]navPlace(nil), w.nav.back...), w.nav.fwd...) {
		if p.view != nil && (p.view.file != nil && p.view.file.doc != nil && p.view.file.doc.Buf == buf ||
			p.view.ed != nil && p.view.ed.Doc != nil && p.view.ed.Doc.Buf == buf) {
			t.Fatal("closed file's buffer is still pinned by navPlace.view")
		}
	}
}
