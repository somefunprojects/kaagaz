package view

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Ruling R7. imeStart begins a composition the way the platform does: the
// first text arrives as plain typing, then the platform marks it.
func imeStart(x *harness, first string) {
	a, b := x.ed.Selection()
	x.ed.ReplaceText(min(a, b), max(a, b), first)
	_, h := x.ed.Selection()
	x.ed.SetMarkedRange(h-len([]rune(first)), h)
}

func imeUpdate(t *testing.T, x *harness, text string) {
	t.Helper()
	ms, me, ok := x.ed.MarkedRange()
	if !ok {
		t.Fatalf("no marked range before the update to %q", text)
	}
	x.ed.ReplaceText(ms, me, text)
}

// While the input method composes, only the main cursor's text changes; the
// others hold what the first keystroke typed and are drawn suspended. The
// commit puts the committed text at every cursor, and all of it is one undo
// step.
func TestIMESeveralCursorsCommit(t *testing.T) {
	for main := 0; main < 3; main++ {
		x := newHarness(t, "aa\nbb\ncc\n")
		x.setSel(main, selection.Caret(2), selection.Caret(5), selection.Caret(8))
		x.pause(2e9)
		imeStart(x, "k")
		x.wantText("aak\nbbk\ncck\n")
		for _, cur := range []string{"か", "かん", "漢"} {
			imeUpdate(t, x, cur)
			want := []string{"aak", "bbk", "cck"}
			want[main] = want[main][:2] + cur
			x.wantText(strings.Join(want, "\n") + "\n")
			if n := len(x.ed.Selections().Ranges()); n != 3 {
				t.Fatalf("main %d: %d cursors during the composition", main, n)
			}
			// the suspended cursors are drawn as such, the main one is not
			c := x.frame()
			dim, lines := 0, 0
			for _, f := range c.fills {
				if f.c == x.ed.Theme.Tertiary {
					if f.r.Max.Y-f.r.Min.Y > 2 {
						dim++
					} else {
						lines++
					}
				}
			}
			if dim != 2*3 || lines != 2 {
				t.Errorf("main %d: %d suspended caret marks and %d underlines drawn, want 6 and 2", main, dim, lines)
			}
			for _, f := range c.fills {
				if f.c == x.ed.Theme.Tints.Selection {
					t.Errorf("main %d: a suspended cursor is drawn as a selection", main)
				}
			}
		}
		imeUpdate(t, x, "漢字")
		x.ed.SetMarkedRange(0, 0)
		x.wantText("aa漢字\nbb漢字\ncc漢字\n")
		rs := x.ed.Selections().Ranges()
		if len(rs) != 3 || x.ed.Selections().MainIndex() != main {
			t.Fatalf("main %d: after the commit %s", main, x.sel())
		}
		for i, r := range rs {
			if want := []int{8, 17, 26}[i]; !r.Empty() || r.Head != want {
				t.Errorf("main %d: cursor %d at %v, want a caret at %d", main, i, r, want)
			}
		}
		x.do("edit.undo")
		x.wantText("aa\nbb\ncc\n")
	}
}

// A cancelled composition leaves nothing anywhere.
func TestIMESeveralCursorsCancel(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(1, selection.Caret(2), selection.Caret(5), selection.Caret(8))
	imeStart(x, "k")
	imeUpdate(t, x, "かん")
	imeUpdate(t, x, "") // the input method takes its text back
	x.ed.SetMarkedRange(0, 0)
	x.wantText("aa\nbb\ncc\n")
	x.wantSel("2 5* 8")
}

// Another writer types beside what a suspended cursor holds: no touch, the
// composition goes on. Then it deletes what one holds: a touch, and the
// composition is cancelled (design 18, the manager's ruling in fix round
// 1): nothing of it lands at any cursor, the other writer's text stays, a
// line says so, and the input method's late update lands nowhere.
func TestIMESuspendedCursorAndAnotherWriter(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(0, selection.Caret(2), selection.Caret(5), selection.Caret(8))
	imeStart(x, "k")               // aak bbk cck
	z2Agent(t, x, 10, 10, "AGENT") // types before the k of the third: ccAGENTk
	if !x.ed.Composing() {
		t.Fatal("text typed beside a suspended cursor ended the composition")
	}
	ms, me, _ := x.ed.MarkedRange()
	z2Agent(t, x, 6, 7, "") // deletes the k of the second cursor
	if x.ed.Composing() || x.ed.msg == "" {
		t.Fatalf("a touch of a suspended cursor's text: composing %v, line %q", x.ed.Composing(), x.ed.msg)
	}
	x.ed.ReplaceText(ms, me, "漢字")
	x.ed.SetMarkedRange(0, 0)
	x.wantText("aa\nbb\nccAGENT\n")
}

// A paste, a click or Escape during a composition ends it as typed: the
// text stays at every cursor and they are carets again.
func TestIMESeveralCursorsEndedByTheEditor(t *testing.T) {
	x := newHarness(t, "aa\nbb\ncc\n")
	x.setSel(2, selection.Caret(2), selection.Caret(5), selection.Caret(8))
	imeStart(x, "k")
	x.ed.Event(x.host, port.Stroke{Key: port.KeyEscape})
	if _, _, ok := x.ed.MarkedRange(); ok {
		t.Fatal("Escape did not end the composition")
	}
	x.wantText("aak\nbbk\ncck\n")
	x.wantSel("3 7 11*")
}
