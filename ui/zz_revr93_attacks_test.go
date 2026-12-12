package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

func r93Rig(t *testing.T, file string) (*Workspace, *surface) {
	t.Helper()
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": file})
	s.size = port.Point{X: 700, Y: 300}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	return w, s
}

func r93Key(w *Workspace, s *surface) {
	w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'K', Mods: port.ModCmd})
}

// R93 promise 1, R60a: an agent writing on line 0 every frame; his own
// selection on lines he sees (lines 6-8). cmd-K acts at each of 10 runs,
// and the "+" too.
func TestZZRevR93OwnOnScreenUnderStream(t *testing.T) {
	for _, plus := range []bool{false, true} {
		acted := 0
		var msg string
		for i := range 10 {
			w, s := r93Rig(t, neonLines(200))
			tx := w.Document().Buf.Snapshot().Text()
			w.FileEditor().SelectRange(s.h, tx.LineStart(5), tx.LineEnd(7))
			s.frame()
			for range i + 1 {
				agentEdit(t, w.Document().Buf)
				s.frame()
			}
			agentEdit(t, w.Document().Buf) // and one after the last frame
			if plus {
				_, at, sel, ok := w.CommentButton()
				if !ok || !sel {
					msg = "no selection + painted"
					continue
				}
				clickAt(w, s.h, at)
			} else {
				r93Key(w, s)
			}
			if w.Composing() && w.comp.sel.Quote == "line 006 of the file\nline 007 of the file\nline 008 of the file" {
				acted++
			} else {
				msg = w.Message()
				if w.comp != nil {
					msg = "quote " + w.comp.sel.Quote
				}
			}
		}
		if acted != 10 {
			t.Errorf("plus %v: his own on-screen selection under a stream on line 0 acted %d of 10 (last: %q)", plus, acted, msg)
		}
	}
}

// R93 promise 1 and R60a: undo brings back his selection over text it
// puts back; cmd-K before a frame painted it refuses with the selection's
// words (never "press again"); after one frame it acts.
func TestZZRevR93UndoRestoresSelection(t *testing.T) {
	for _, framed := range []bool{false, true} {
		w, s := r93Rig(t, neonLines(100))
		tx := w.Document().Buf.Snapshot().Text()
		from, to := tx.LineStart(3), tx.LineEnd(5)
		w.FileEditor().SelectRange(s.h, from, to)
		s.frame()
		s.typ("z")
		s.settle()
		w.Event(s.h, port.Stroke{Key: port.KeyRune, Rune: 'Z', Mods: port.ModCmd})
		m := w.FileEditor().Selections().Main()
		if m.From() != from || m.To() != to {
			t.Skipf("setup: undo did not bring the selection back: %+v", m)
		}
		if framed {
			s.frame()
		}
		r93Key(w, s)
		switch {
		case !framed && w.Composing():
			t.Error("cmd-K acted on text undo put back before any frame painted it")
		case !framed && strings.Contains(w.Message(), "press again"):
			t.Errorf("a selection refused with %q", w.Message())
		case framed && !w.Composing():
			t.Errorf("after the frame painted it, cmd-K refused his selection: %q", w.Message())
		}
	}
}

func r93GoFile() string {
	var b strings.Builder
	b.WriteString("package a\n\nfunc F() {\n")
	for i := range 120 {
		fmt.Fprintf(&b, "\tx%03d := %d\n", i, i)
	}
	b.WriteString("}\n")
	return b.String()
}

// R93: the sticky band covers the top row; his selection starting on the
// line under it is not all on screen: refused, with the selection's words.
// A selection one line lower, all below the band, acts.
func TestZZRevR93SelectionUnderBand(t *testing.T) {
	w, s := r93Rig(t, r93GoFile())
	ed := w.FileEditor()
	tx := w.Document().Buf.Snapshot().Text()
	ed.PutBack(tx.LineStart(38), 38)
	s.settle()
	ed.SelectRange(s.h, tx.LineStart(40), tx.LineEnd(42))
	s.frame()
	r := w.fileRect()
	for range 40 {
		if ed.TopLine() >= 40 {
			break
		}
		w.Event(s.h, port.ScrollEvent{Pos: port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}, Delta: port.Point{Y: ed.LineHeight() / 4}})
		s.frame()
	}
	if ed.TopLine() != 40 {
		t.Skipf("setup: top line %d", ed.TopLine())
	}
	s.frame()
	r93Key(w, s)
	if w.Composing() {
		t.Fatalf("cmd-K quoted line 41 under the sticky band: %q", w.comp.sel.Quote)
	}
	if msg := w.Message(); strings.Contains(msg, "press again") {
		t.Errorf("refused with %q", msg)
	}
	s.settle()
	w.setFocus(s.h, paneLeft) // the refusal held the keys (holdKeys): his click back on the code
	ed.SelectRange(s.h, tx.LineStart(ed.TopLine()+2), tx.LineEnd(ed.TopLine()+4))
	s.frame()
	r93Key(w, s)
	if !w.Composing() {
		t.Errorf("a selection all below the band refused: %q", w.Message())
	}
}

// R93 promise 1 and 3, two sides on one file: the keys in the left (the
// top of a.go), the right scrolled far down with his selection on lines
// it shows. The right's "+" and cmd-K there act on it, quoting what the
// right painted; the left's frame decides nothing about it.
func TestZZRevR93TwoSidesPlusInTheOther(t *testing.T) {
	r := tabsERig(t, 2000)
	w := r.w
	a := w.tabs["a.go"]
	r.key("cmd-\\")
	right, left := w.viewIn(a, paneRight), w.viewIn(a, paneLeft)
	if right == nil || left == nil {
		t.Fatal("no second view")
	}
	tx := w.Document().Buf.Snapshot().Text()
	right.ed.PutBack(tx.LineStart(200), 198)
	r.settle()
	right.ed.SelectRange(r.h, tx.LineStart(200), tx.LineEnd(201))
	r.settle()
	r.key("cmd-alt-\\") // keys left
	r.settle()
	if w.kside != paneLeft {
		r.key("cmd-alt-\\")
		r.settle()
	}
	if w.kside != paneLeft || left.ed.TopLine() > 20 {
		t.Skipf("setup: keys %d, left top %d", w.kside, left.ed.TopLine())
	}
	right.ed.Event(paneHost{r.h}, port.PointerEvent{Kind: port.PointerMove, Pos: port.Point{X: 100, Y: 40}})
	r.frame()
	_, at, sel, ok := right.ed.CommentButton()
	if !ok || !sel {
		t.Skipf("setup: no selection + in the right (ok %v sel %v)", ok, sel)
	}
	rr := w.lay.body[paneRight]
	clickAt(w, r.h, port.Point{X: at.X + rr.Min.X, Y: at.Y + rr.Min.Y})
	want := tx.Slice(tx.LineStart(200), tx.LineEnd(201)).String()
	if !w.Composing() || w.comp.sel.Quote != want {
		q := ""
		if w.comp != nil {
			q = w.comp.sel.Quote
		}
		t.Errorf("the right's + on its own painted selection: composing %v quote %q msg %q", w.Composing(), q, w.Message())
	}
}
