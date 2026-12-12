package view

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// longSample is a line well past longLineBytes with every kind of cluster
// in it, so that windows and pieces start in awkward places.
func longSample(r *rand.Rand, n int) string {
	var sb strings.Builder
	for sb.Len() < n {
		sb.WriteString(strings.ReplaceAll(strings.ReplaceAll(randText(r, 6), "\n", " "), "\t", " "))
		sb.WriteString("word ")
	}
	return sb.String()
}

// On a long line the caret stops, found in windows of the rope, are exactly
// the grapheme boundaries a segmenter finds in the whole line; word motions
// agree with the whole-string functions.
func TestLongLineStopsMatchTheWholeLine(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for range 6 {
		line := longSample(r, 3*longLineBytes)
		x := newHarness(t, "short\n"+line+"\nafter\n")
		x.ed.sync()
		lt := x.ed.lt()
		b := boundaries(line)
		var want []int
		for off := range b {
			want = append(want, off)
		}
		sort.Ints(want)
		got := []int{0}
		for col := 0; col < len(line); {
			col = lt.nextStop(1, col)
			got = append(got, col)
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("nextStop visits %d stops, a segmenter finds %d", len(got), len(want))
		}
		for i := len(want) - 1; i > 0; i-- {
			if p := lt.prevStop(1, want[i]); p != want[i-1] {
				t.Fatalf("prevStop(%d) = %d, want %d", want[i], p, want[i-1])
			}
		}
		for col := 0; col <= len(line); col += 1 + r.Intn(40) {
			if got, want := lt.snap(1, col, false), SnapStop(line, col); got != want {
				t.Fatalf("snap(%d) = %d, want %d", col, got, want)
			}
			if !b[col] {
				continue
			}
			if got, want := lt.wordRight(1, col), WordRight(line, col); got != want {
				t.Fatalf("wordRight(%d) = %d, want %d", col, got, want)
			}
			if got, want := lt.wordLeft(1, col), WordLeft(line, col); got != want {
				t.Fatalf("wordLeft(%d) = %d, want %d", col, got, want)
			}
			ga, gb := lt.wordAt(1, col)
			if wa, wb := WordAt(line, col); ga != wa || gb != wb {
				t.Fatalf("wordAt(%d) = %d..%d, want %d..%d", col, ga, gb, wa, wb)
			}
		}
	}
}

// The piece-wise layout of a long line, kept up to date by splicing, is at
// every step what laying the line out from scratch gives; what is painted
// is the text in view; carets and clicks agree.
func TestLongLineLayoutStaysExact(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		r := rand.New(rand.NewSource(seed))
		x := newHarness(t, "first\n"+longSample(r, 5*longLineBytes)+"\nlast\n")
		for step := 0; step < 120; step++ {
			x.ed.sync()
			n := x.ed.text.Len()
			var rs []selection.Range
			for range 1 + r.Intn(2) {
				a := x.ed.snapOff(r.Intn(n+1), false)
				h := a
				if r.Intn(4) == 0 {
					h = x.ed.snapOff(min(n, a+r.Intn(30)), false)
				}
				rs = append(rs, selection.Range{Anchor: a, Head: h})
			}
			x.setSel(0, rs...)
			switch r.Intn(8) {
			case 0:
				x.do("delete.charLeft")
			case 1:
				x.do("delete.wordRight")
			case 2:
				x.do("edit.newline")
			case 3:
				x.doArgs("edit.paste", Args{Text: longSample(r, 700)})
			case 4:
				x.do("edit.undo")
			case 5:
				x.ed.AgentReplace(r.Intn(n/2), r.Intn(n/2)+n/2-1, "") // a big deletion: the line may become short
				x.do("agent.undoTurn")
			default:
				x.doArgs("edit.insert", Args{Text: strings.ReplaceAll(randText(r, 2), "\n", "")})
			}
			x.do("cursor.lineEnd") // far to the right: the view scrolls there
			c := x.frame()
			e := x.ed
			for line, l := range e.long {
				if line >= e.text.LineCount() {
					t.Fatalf("seed %d step %d: layout kept for line %d of %d", seed, step, line, e.text.LineCount())
				}
				ls := e.text.LineStart(line)
				want := e.text.Slice(ls, e.text.LineEnd(line)).String()
				if got := strings.Join(longPieces(e, line), ""); got != want {
					t.Fatalf("seed %d step %d: the pieces of line %d are not its text (%d vs %d bytes)", seed, step, line, len(got), len(want))
				}
				// Laid out afresh the line is cut at the same places (the
				// cuts are a function of the text, not of the edits that led
				// to it) and counts the same. Widths are no longer compared
				// here: a piece that was looked at has its exact width and
				// one that was not an estimate, so the two layouts differ by
				// what was looked at; TestLongLineCaretsMatchTheWholeLine
				// compares positions with the whole line's.
				fresh := e.buildLong(ls, len(want))
				if got, want := piecesOf(e, line, l), piecesOf(e, line, fresh); fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("seed %d step %d: line %d is in %d pieces, laid out afresh in %d, or they differ", seed, step, line, len(got), len(want))
				}
				if fmt.Sprint(l.off) != fmt.Sprint(fresh.off) {
					t.Fatalf("seed %d step %d: line %d is cut at %v, laid out afresh at %v", seed, step, line, l.off, fresh.off)
				}
				// (a span longer than an edit reads holds, after the edit split
				// it, a share of the old counts: marked approx, never plain)
				for k := range l.sp {
					a, b := l.sp[k], fresh.sp[k]
					if a.approx {
						if a.n < 3*cutR || a.odd == 0 {
							t.Fatalf("seed %d step %d: span %d of line %d (%d bytes, odd %d) is marked as counted by share", seed, step, k, line, a.n, a.odd)
						}
						continue
					}
					if a.cols != b.cols || a.odd != b.odd || a.est < b.est-0.01 || a.est > b.est+0.01 {
						t.Fatalf("seed %d step %d: span %d of line %d counts %d/%d/%v, laid out afresh %d/%d/%v", seed, step, k, line, a.cols, a.odd, a.est, b.cols, b.odd, b.est)
					}
				}
			}
			// what was painted of the main caret's line is text of that line, in view
			p := e.pt(e.sel.Main().Head)
			lr := e.ln(p.Line)
			if lr.long == nil {
				continue
			}
			lineText := e.text.Slice(lr.ls, lr.ls+lr.n).String()
			drawn := 0
			for _, g := range c.glyphs {
				if g.origin.Y == e.baseline(p.Line) && len(g.text) > 3 {
					drawn++
					if !strings.Contains(lineText, g.text) {
						t.Fatalf("seed %d step %d: drew %q, which is not in the line", seed, step, g.text)
					}
				}
			}
			if drawn == 0 || drawn > 12*4 {
				t.Fatalf("seed %d step %d: %d glyph runs drawn for the long line (only the pieces in view should be)", seed, step, drawn)
			}
			// a click on the caret is the caret
			cx := e.viewX(lr.caretX(p.Col))
			x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: port.Point{X: cx + 0.5, Y: e.lineTop(p.Line) + 5}, Clicks: 1})
			x.release()
			if got := e.sel.Main().Head; got != lr.ls+p.Col {
				t.Fatalf("seed %d step %d: a click at the caret (column %d) landed on column %d", seed, step, p.Col, got-lr.ls)
			}
		}
	}
}

// A 4e7 px wide line: what is drawn near its end is on exact device pixels.
func TestLongLineFarRightIsOnDevicePixels(t *testing.T) {
	x := newHarness(t, strings.Repeat("0123456789 ", 5<<20/11))
	x.do("cursor.lineEnd")
	x.doN("cursor.charLeft", 3)
	c := x.frame()
	n := 0
	for _, f := range c.fills {
		if f.c == x.ed.Theme.You && !x.inLane(f.r) {
			n++
			if d := float64(f.r.Min.X+0.5) * 2; d != float64(int(d)) {
				t.Errorf("caret at x=%v: not a device pixel", f.r.Min.X+0.5)
			}
			if f.r.Min.X < 60 || f.r.Min.X > testW {
				t.Errorf("caret at x=%v: not in view", f.r.Min.X)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d carets drawn", n)
	}
	for _, g := range c.glyphs {
		if g.origin.X > 56 && g.origin.Y < 30 {
			if d := float64(g.origin.X) * 2; d != float64(int(d)) {
				t.Errorf("text at x=%v: not a device pixel", g.origin.X)
			}
		}
	}
}
