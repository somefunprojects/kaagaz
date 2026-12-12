package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// rev2-h7-ime: attacks on a composition in a List (the review pane, a
// multibuffer): excerpts that shrink, rebuilds at a new scale.

// rev2Item is a text item over doc whose window the test sets.
func rev2Item(id ItemID, doc *Document, win *Window) Item {
	return Item{ID: id, Kind: TextWindow, EstLines: 3, Text: &TextItem{Doc: doc, Window: func(*buffer.Snapshot) (Window, bool) {
		return *win, true
	}}}
}

func rev2ListGio(t *testing.T, x *listHarness) *h7Gio {
	return h7New(t, x.l.TextInput, func() string {
		if _, ed := x.l.Focused(); ed != nil {
			return ed.Text()
		}
		return ""
	})
}

// Promise 3 and 1 (design 18 (b): "window stops showing it: cancel"): two
// cursors compose in one excerpt; the excerpt shrinks so that the main
// cursor's line is still shown but the suspended cursor's line is not.
// Nothing of the composition may land on the line the excerpt no longer
// shows: the composition is cancelled (nothing anywhere, a line), and the
// platform's late commit lands nowhere.
func TestRev2H7ExcerptShrinksUnderSuspendedCursor(t *testing.T) {
	a := NewDocument(lines(40, "alpha"), buffer.Options{})
	orig := a.Buf.Snapshot().Text().String()
	win := Window{First: 3, Last: 8}
	x := newListHarness(t, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), rev2Item(11, a, &win))
	var said []string
	x.l.Say = func(s string) { said = append(said, s) }
	x.l.FocusItem(x.h, 11)
	_, ea := x.l.Focused()
	ea.sync()
	ea.setSel(0, selection.Caret(offOfLine(a, 5)+2), selection.Caret(offOfLine(a, 8)+2)) // lines 4 and 7 (0-based)
	x.frame()
	g := rev2ListGio(t, x)
	g.marked("k")
	g.marked("かな")
	g.frame()
	if _, ed := x.l.Focused(); ed == nil || !ed.Composing() {
		t.Fatal("premise: composing")
	}
	win = Window{First: 3, Last: 5} // line 7 is no longer shown; line 4 is
	x.src.snap = &listSnap{items: slices.Clone(x.src.snap.items)}
	x.frame()
	g.frame()
	g.marked("かなに")
	g.commit("仮名に")
	g.frame()
	got := a.Buf.Snapshot().Text().String()
	hidden := strings.Split(got, "\n")[7]
	if hidden != "alpha 8" {
		t.Errorf("the line the excerpt no longer shows changed: %q (want %q)", hidden, "alpha 8")
	}
	// retired by the manager's ruling (h7 fix round 2): after the frame that
	// tells the platform about the cancel, the marked/commit that follow are
	// new typing, and swallowing them would break promise 1
	_ = orig
	if !slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, "cancel") }) {
		t.Errorf("no line said the composition was cancelled: %q", said)
	}
}

// Promise 3: a rebuild at a new scale and an agent's edit touching the
// marked text in the same frame (the edit lands before the List's frame).
// The composition is cancelled (by the touch, or by a rebuild that cannot
// carry it): nothing of it lands, the agent's text stays, a line says so,
// and the platform's late update and commit land nowhere. Then two
// rebuilds without the platform hearing in between carry a composition
// the agent left alone.
func TestRev2H7RebuildAndAgentEditSameFrame(t *testing.T) {
	for _, touch := range []bool{true, false} {
		name := "elsewhere"
		if touch {
			name = "touching"
		}
		t.Run(name, func(t *testing.T) {
			a := NewDocument(lines(40, "alpha"), buffer.Options{})
			ia, _ := excerptOf(t, 11, a, offOfLine(a, 5), offOfLine(a, 8))
			x := newListHarness(t, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), ia)
			var said []string
			x.l.Say = func(s string) { said = append(said, s) }
			x.l.FocusItem(x.h, 11)
			_, ea := x.l.Focused()
			ea.sync()
			ea.setSel(0, selection.Caret(offOfLine(a, 5)+2), selection.Caret(offOfLine(a, 6)+2))
			x.frame()
			g := rev2ListGio(t, x)
			g.marked("k")
			g.marked("かな")
			g.frame()
			_, ea = x.l.Focused()
			ea.sync()
			at := ea.markS + len("か")
			if !touch {
				at = offOfLine(a, 7) + 1
			}
			// the agent's edit, then the List's frame at a new scale, then
			// another at another scale, before the platform hears
			s := a.Buf.Snapshot()
			cs, err := change.New(s.Text().Len(), change.Replace{Start: at, End: at, Text: "Z"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			for _, scale := range []float32{2, 3} {
				x.l.Frame(x.h, port.FrameInfo{Now: x.now, Size: port.Point{X: x.W, Y: x.H}, Scale: scale}, &recCanvas{}, fakeShaper{W: 8})
			}
			g.marked("かなに")
			g.commit("仮名に")
			g.frame()
			got := a.Buf.Snapshot().Text().String()
			ls := strings.Split(got, "\n")
			if touch {
				if ls[4] != "alZpha 5" || ls[5] != "alpha 6" {
					t.Errorf("cancelled: lines 4..5 are %q, want %q", ls[4:6], []string{"alZpha 5", "alpha 6"})
				}
				if !slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, "cancel") }) {
					t.Errorf("no line said the composition was cancelled: %q", said)
				}
				return
			}
			if ls[4] != "al仮名にpha 5" || ls[5] != "al仮名にpha 6" || ls[6] != "aZlpha 7" {
				t.Errorf("carried: lines 4..6 are %q", ls[4:7])
			}
		})
	}
}

// Promise 3 ("cancel with one line"): in a List, an agent's edit touching
// the marked text cancels the composition; whatever the platform does next
// (its next update, or nothing until the next frame), the strip says the
// composition was cancelled, and why, once.
func TestRev2H7ListAgentTouchSaysCancelled(t *testing.T) {
	for _, next := range []string{"frame", "update", "commit"} {
		t.Run(next, func(t *testing.T) {
			a := NewDocument(lines(40, "alpha"), buffer.Options{})
			ia, _ := excerptOf(t, 11, a, offOfLine(a, 5), offOfLine(a, 8))
			x := newListHarness(t, headItem(10, HeadFile, HeadCell{Role: CellPath, Text: "a.go"}), ia)
			var said []string
			x.l.Say = func(s string) { said = append(said, s) }
			x.l.FocusItem(x.h, 11)
			_, ea := x.l.Focused()
			ea.sync()
			ea.setSel(0, selection.Caret(offOfLine(a, 5)+2))
			x.frame()
			g := rev2ListGio(t, x)
			g.marked("k")
			g.marked("かな")
			g.frame()
			_, ea = x.l.Focused()
			ea.sync()
			at := ea.markS + len("か")
			s := a.Buf.Snapshot()
			cs, err := change.New(s.Text().Len(), change.Replace{Start: at, End: at, Text: "Z"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Buf.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			said = nil
			switch next {
			case "update":
				g.marked("かなに")
			case "commit":
				g.commit("仮名")
			}
			x.frame()
			g.frame()
			n := 0
			for _, l := range said {
				if strings.Contains(l, "cancel") {
					n++
				}
			}
			if n != 1 {
				t.Errorf("lines said: %q; want one saying the composition was cancelled", said)
			}
			if got := strings.Split(a.Buf.Snapshot().Text().String(), "\n")[4]; got != "alZpha 5" {
				t.Errorf("line 4 %q, want %q", got, "alZpha 5")
			}
		})
	}
}
