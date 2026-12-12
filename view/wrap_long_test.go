package view

import (
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

func scrollDown(px float32) port.ScrollEvent { return port.ScrollEvent{Delta: port.Point{Y: px}} }

// wholeLineStarts wraps one line as a short line is wrapped, by the model's
// brute force over the whole text: no pieces, no view.
func wholeLineStarts(x *wrapHarness, text string) []int {
	e := x.ed
	tabAdv := float32(e.TabWidth) * testCW
	cs := modelCells(text, tabAdv)
	if fakeEnd(cs) <= e.wrapW {
		return []int{0}
	}
	hang := float32(0)
	if e.WrapIndent >= 0 {
		ws := len(text) - len(strings.TrimLeft(text, " \t"))
		for _, c := range modelCells(text[:ws], tabAdv) {
			hang += c.w
		}
		hang = min(hang+float32(e.WrapIndent)*testCW, e.wrapW/2)
	}
	return modelBreak(text, cs, e.wrapW, 0, hang)
}

// viewStarts walks the rows of a line from its first and returns the
// columns they start at, checking that each row begins where the row
// before ended. spanning counts the rows made of more than one piece.
func viewStarts(t *testing.T, e *Editor, line int) (starts []int, spanning int) {
	t.Helper()
	l := e.ln(line)
	at := 0
	for r := 0; r < l.rows(); r++ {
		rr := l.row(r)
		if rr.c0() != at || rr.c1() <= rr.c0() {
			t.Fatalf("row %d of line %d is [%d, %d); the row before ended at %d", r, line, rr.c0(), rr.c1(), at)
		}
		if len(rr.more) > 0 {
			spanning++
		}
		starts = append(starts, rr.c0())
		at = rr.c1()
	}
	if at != l.n {
		t.Fatalf("the rows of line %d end at column %d of %d", line, at, l.n)
	}
	return starts, spanning
}

func firstDiff(a, b []int) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	if len(a) != len(b) {
		return min(len(a), len(b))
	}
	return -1
}

// A long line whose pieces were all wrapped from its start wraps exactly as
// the same text would as a short line: the rows run across the pieces, and
// where a piece ends is not where a row ends. It stays so after an edit near
// its start (every row after it moves, piece after piece) and after one by
// another writer further in.
//
// Tabs are left out: a piece's tab stops count from the piece's start
// (DECISIONS, Text and positions 9), so a tab is not as wide as in a short
// line.
func TestLongLineWrapsAsAShortLineWould(t *testing.T) {
	kinds := map[string]func(r *rand.Rand, n int) string{
		// words longer than a row, and longer than a piece: a cut can fall
		// inside a word whose start is on the same row
		"long words": func(r *rand.Rand, n int) string {
			var sb strings.Builder
			for sb.Len() < n {
				sb.WriteString(strings.Repeat("w", 1+r.Intn(40)*r.Intn(80)))
				sb.WriteString(" ")
			}
			return sb.String()
		},
		"long CJK words": func(r *rand.Rand, n int) string {
			var sb strings.Builder
			for sb.Len() < n {
				sb.WriteString(strings.Repeat("x", r.Intn(4)*r.Intn(900)))
				sb.WriteString([]string{" ", "日本", "。", "「"}[r.Intn(4)])
			}
			return sb.String()
		},
	}
	for name, gen := range longTexts {
		kinds[name] = gen
	}
	for name, gen := range kinds {
		for _, w := range []float32{330, 620, 1210} {
			for _, ind := range []int{0, -1} {
				r := rand.New(rand.NewSource(int64(len(name)) + int64(w)))
				long := strings.ReplaceAll(gen(r, 20000+r.Intn(20000)), "\t", "_")
				if ind == 0 {
					long = "    " + long
				}
				x := newWrapHarness(t, "head\n"+long+"\ntail\n", w, 400)
				e := x.ed
				e.WrapIndent = ind
				x.frame()
				check := func(what string) int {
					t.Helper()
					e.sync()
					ls := e.text.LineStart(1)
					text := e.text.Slice(ls, e.text.LineEnd(1)).String()
					got, spanning := viewStarts(t, e, 1)
					want := wholeLineStarts(x, text)
					if d := firstDiff(got, want); d >= 0 {
						g, m := -1, -1
						if d < len(got) {
							g = got[d]
						}
						if d < len(want) {
							m = want[d]
						}
						t.Fatalf("%s, width %v, indent %d, %s: row %d starts at column %d; as a short line it starts at %d (%d rows, %d as a short line; %d pieces)",
							name, w, ind, what, d, g, m, len(got), len(want), len(longPieces(e, 1)))
					}
					if rows := e.tree.Line(1).Rows; rows != len(want) {
						t.Fatalf("%s, width %v, %s: the tree counts %d rows, the line has %d", name, w, what, rows, len(want))
					}
					return spanning
				}
				spanning := check("opened")
				if n := len(longPieces(e, 1)); n < 4 {
					t.Fatalf("%s: only %d pieces", name, n)
				} else if spanning == 0 && name != "one letter" {
					// (a text with no place to break is cut by arithmetic, and may
					// by chance be cut where rows end)
					t.Logf("%s, width %v: no row spans two of the %d pieces", name, w, n)
				}
				// type near the start: every later row may move
				x.setSel(0, selection.Caret(e.text.LineStart(1)+64))
				x.typ("xy")
				x.frame()
				check("after typing near the start")
				// another writer, further in, between two frames
				at := e.text.ClipOffset(e.text.LineStart(1)+9000, 0)
				at = e.text.LineStart(1) + SnapStop(e.text.Slice(e.text.LineStart(1), e.text.LineEnd(1)).String(), at-e.text.LineStart(1))
				z2Agent(t, x.harness, at, at, "agent was here ")
				x.frame()
				check("after another writer's insert")
				// a new width: everything is wrapped again
				x.w = w - 70
				x.frame()
				check("narrower")
			}
		}
	}
}

// On a row made of parts of several pieces, the caret's x grows with the
// column across the parts, a hit on a caret's x gives that caret, and what
// is painted on the row's baseline is the row's text in order.
func TestRowsAcrossPiecesMapBothWays(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	long := longTexts["prose"](r, 30000)
	x := newWrapHarness(t, "head\n"+long+"\ntail\n", 620, 4000)
	e := x.ed
	c := x.frame()
	ls := e.text.LineStart(1)
	l := e.ln(1)
	seen := 0
	for row := 0; row < l.rows(); row++ {
		rr := l.row(row)
		if len(rr.more) == 0 {
			continue
		}
		seen++
		prev := -1.0
		for col := rr.c0(); col <= rr.c1(); col++ {
			cx := rr.caretX(col)
			if cx <= prev {
				t.Fatalf("row %d: the caret before column %d is at x %v, the one before it at %v", row, col, cx, prev)
			}
			prev = cx
			if got := rr.hit(cx); got != col {
				t.Fatalf("row %d: a hit at the x of column %d gives column %d", row, col, got)
			}
			if col < rr.c1() {
				if gr, gx := e.ln(1).caretRX(col, false); gr != row || gx != cx {
					t.Fatalf("row %d: the caret at column %d is shown on row %d at x %v, want x %v", row, col, gr, gx, cx)
				}
				if off, _ := e.offAtRowX(1, row, cx); off != ls+col {
					t.Fatalf("row %d: a click at the caret of column %d gives offset %d", row, col, off-ls)
				}
			}
		}
		if rr.caretX(rr.c1()) > float64(e.wrapW)+float64(testCW) {
			t.Fatalf("row %d ends at x %v, the wrap width is %v", row, rr.caretX(rr.c1()), e.wrapW)
		}
	}
	if seen < 3 {
		t.Fatalf("only %d rows span pieces", seen)
	}
	// painted: every row of the line in view is one run of text without a gap
	rows := x.painted(c)
	sort.Slice(rows, func(i, j int) bool { return rows[i].y < rows[j].y })
	var sb strings.Builder
	for _, p := range rows[1:] {
		sb.WriteString(p.text)
	}
	if got := sb.String(); !strings.HasPrefix(long+"tail", got) || len(got) < 5000 {
		t.Fatalf("the rows painted are not the line's text in order (%d bytes painted)", len(got))
	}
}

// A keystroke in a long wrapped line re-breaks the piece it is in and the
// pieces after it only as far as the rows move and are looked at: the rest
// of a line, however long, is not laid out again.
func TestLongWrappedKeystrokeDoesNotWrapTheLine(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	const size = 4 << 20
	long := longTexts["prose"](r, size)
	x := newWrapHarness(t, "head\n"+long+"\ntail\n", 620, 400)
	e := x.ed
	x.frame()
	for i := 0; i < 40; i++ { // look at the first few hundred rows
		e.Event(x.host, scrollDown(200))
		x.frame()
	}
	e.Event(x.host, scrollDown(-1e6))
	x.frame()
	x.setSel(0, selection.Caret(e.text.LineStart(1)+10))
	x.frame()
	before := e.scanned
	for i := 0; i < 10; i++ {
		x.typ("k")
		x.frame()
	}
	if read := e.scanned - before; read > 10*96<<10 {
		t.Errorf("%d bytes read for 10 keystrokes at the start of a wrapped line of %d bytes whose first rows were all seen", read, size)
	}
	x.check("after typing at the start")
}
