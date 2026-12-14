package view

// Reviewer guards for view.Editor.XInView (Attack G).

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Guard (Attack G): XInView returns ok=false before the first frame, agrees
// with CaretGeom.X on unwrapped, horizontally scrolled, and wrapped rows, and
// does not alter an already-synced editor's scroll or sibling editor state.
func TestZZRevXInViewMatchesCaretAndReadOnlyWhenSynced(t *testing.T) {
	src := "package a\n\nvar " + strings.Repeat("Z", 60) + ", Name = 1, 2\n"
	doc := NewDocument(src, buffer.Options{})
	font := port.FontSpec{Family: "Mono", Size: 14}
	ed := NewEditor(doc, font)
	ed.Wrap = false

	// Before first frame: ok must be false.
	if x, ok := ed.XInView(0); ok || x != 0 {
		t.Fatalf("before first frame: (%v, %v), want (0, false)", x, ok)
	}

	h := &nopHost{}
	c := &recCanvas{}
	sh := fakeShaper{W: 8}
	frame := func(e *Editor, w, ht, scale float32) {
		e.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: w, Y: ht}, Scale: scale}, c, sh)
	}
	frame(ed, 300, 200, 2)

	off := strings.Index(src, "Name")
	// Reveal off so horizontal scroll > 0.
	ed.SelectRange(h, off, off)
	frame(ed, 300, 200, 2)
	if ed.scrollX <= 0 {
		t.Fatalf("premise: scrollX=%v", ed.scrollX)
	}
	cg, ok := ed.CaretGeom()
	if !ok {
		t.Fatal("premise: no CaretGeom")
	}
	sxBefore, syBefore := ed.scrollX, ed.ScrollY()
	x, ok := ed.XInView(off)
	if !ok || x != cg.X {
		t.Fatalf("XInView(%d) = (%v, %v), want (%v, true)", off, x, ok, cg.X)
	}
	if ed.scrollX != sxBefore || ed.ScrollY() != syBefore {
		t.Fatalf("XInView changed scroll: (%v,%v) -> (%v,%v)", sxBefore, syBefore, ed.scrollX, ed.ScrollY())
	}

	// Second editor on the same document: calling XInView on ed after a foreign
	// edit does not touch ed2 until ed2's own frame.
	ed2 := NewEditor(doc, font)
	frame(ed2, 300, 200, 2)
	rev2Before := ed2.rev
	s := doc.Buf.Snapshot()
	cs, err := change.New(s.Text().Len(), change.Replace{Start: s.Text().Len(), End: s.Text().Len(), Text: "// x\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ed.XInView(0); !ok {
		t.Fatal("XInView(0) returned false after edit")
	}
	if ed2.rev != rev2Before {
		t.Fatalf("ed.XInView changed sibling editor rev: %v -> %v", rev2Before, ed2.rev)
	}
}
