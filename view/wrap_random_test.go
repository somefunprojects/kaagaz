package view

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// The randomized wrap test plays random typing, deleting, motions, clicks,
// scrolls, window sizes, hanging-indent settings and edits by another
// writer on an editor with soft wrap on, and after every step compares the
// frame with a brute-force wrap of the whole text (wrapHarness.model, which
// shares no code with the view's breaking):
//
//   - the rows painted are the model's rows from the one that starts at the
//     scroll anchor's byte, in order, each at its y, starting at its x, with
//     its text; the anchor is at a row start, dy is within the row;
//   - the row tree has as many lines as the text and was never rebuilt, and
//     no row count changed while a frame was painting;
//   - the main caret is shown in the model's row at the model's x, and
//     after a step that moves it, that row is inside the view;
//   - a click on a caret stop of a painted row lands on it;
//   - an edit by another writer in lines above the first visible line
//     changes nothing that is painted.
//
// Lines with right-to-left script are not in the alphabet: their wrapped
// rows are laid out one by one, which a fake shaper cannot tell from the
// model (TestWrappedRTLLine covers the path). DT_SEEDS sets the number of
// seeds.

var wrapAlphabet = []string{
	"a", "b", "c", " ", " ", " ", " ", "_", ".", "(", ")", ",", "é", "日", "本", "。", "「", "👍🏽", "👨‍👩‍👧", "x", "fn", "\t", "word", "longerword", "\n",
}

func wrapText(r *rand.Rand, n int) string {
	var sb strings.Builder
	for range n {
		sb.WriteString(wrapAlphabet[r.Intn(len(wrapAlphabet))])
	}
	return sb.String()
}

func TestRandomWrap(t *testing.T) {
	seeds := 30
	if testing.Short() {
		seeds = 6
	}
	if n, err := strconv.Atoi(os.Getenv("DT_SEEDS")); err == nil {
		seeds = n
	}
	for seed := 1; seed <= seeds; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { randomWrapRun(t, int64(seed)) })
	}
}

// modelCaret is where the model shows a caret at off: the index of its row
// and its x from the text area's left edge.
func (x *wrapHarness) modelCaret(rows []modelRow, off int, up bool) (int, float32) {
	e := x.ed
	i := sort.Search(len(rows), func(i int) bool { return rows[i].start > off }) - 1
	if up && i > 0 && rows[i].start == off && rows[i-1].line == rows[i].line {
		i--
	}
	r := rows[i]
	return i, min(r.indent+x.cellX(r, off-r.start), e.wrapW)
}

func randomWrapRun(t *testing.T, seed int64) {
	r := rand.New(rand.NewSource(seed))
	var sb strings.Builder
	for i := 0; i < 60; i++ {
		if i%7 == 3 {
			sb.WriteString(strings.Repeat(" ", 2*r.Intn(5)))
		}
		sb.WriteString(wrapText(r, 5+r.Intn(60)))
		sb.WriteString("\n")
	}
	if seed%5 == 0 {
		s := strings.ReplaceAll(sb.String(), "\n", "\r\n")
		sb.Reset()
		sb.WriteString(s)
	}
	x := newWrapHarness(t, sb.String(), float32(200+r.Intn(500)), float32(120+r.Intn(400)))
	e := x.ed
	var trace []string
	step := 0
	fail := func(format string, a ...any) {
		t.Helper()
		n := max(0, len(trace)-14)
		t.Fatalf("seed %d step %d: %s\nlast steps:\n  %s", seed, step, fmt.Sprintf(format, a...), strings.Join(trace[n:], "\n  "))
	}
	randOff := func() int {
		n := e.text.Len()
		off := r.Intn(n + 1)
		s := e.Text()
		for off < n && !utf8.RuneStart(s[off]) {
			off++
		}
		return off
	}
	motions := []string{}
	for n := range Motions {
		motions = append(motions, n)
	}
	slices.Sort(motions)
	foreign := func(from, to int, txt string) {
		cs, err := change.New(e.text.Len(), change.Replace{Start: from, End: to, Text: txt})
		if err != nil {
			fail("foreign edit: %v", err)
		}
		if _, err := x.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: x.doc.Buf.Snapshot().Rev(), Changes: cs}); err != nil {
			fail("foreign edit: %v", err)
		}
	}
	x.check("start")

	for step = 0; step < 160; step++ {
		x.pause(time.Second)
		moved := false         // the step moves the caret and so reveals it
		var still []paintedRow // set: the step must leave the painted rows as they are
		switch k := r.Intn(100); {
		case k < 18:
			txt := wrapText(r, 1+r.Intn(4))
			trace = append(trace, fmt.Sprintf("insert %q at %s", txt, x.sel()))
			x.doArgs("edit.insert", Args{Text: txt})
			moved = true
		case k < 21:
			txt := wrapText(r, 30+r.Intn(60))
			trace = append(trace, fmt.Sprintf("insert long %q at %s", txt, x.sel()))
			x.doArgs("edit.insert", Args{Text: strings.ReplaceAll(txt, "\n", " ")})
			moved = true
		case k < 23 && seed%3 == 0: // a line past longLineBytes
			txt := strings.ReplaceAll(wrapText(r, 1500+r.Intn(1500)), "\n", " ")
			trace = append(trace, fmt.Sprintf("insert %d bytes at %s", len(txt), x.sel()))
			x.doArgs("edit.insert", Args{Text: txt})
			moved = true
		case k < 30:
			name := []string{"delete.charLeft", "delete.charRight", "delete.wordLeft", "delete.lineEnd", "delete.lineStartHard"}[r.Intn(5)]
			trace = append(trace, name+" at "+x.sel())
			x.do(name)
			moved = true
		case k < 33:
			trace = append(trace, "newline at "+x.sel())
			x.do("edit.newline")
			moved = true
		case k < 37:
			name := []string{"edit.undo", "edit.redo"}[r.Intn(2)]
			trace = append(trace, name)
			x.do(name)
		case k < 55:
			name := "cursor." + motions[r.Intn(len(motions))]
			switch r.Intn(6) {
			case 0, 1:
				name = "select." + name[len("cursor."):]
			case 2:
				name = []string{"select.addCursorBelow", "select.addCursorAbove", "select.collapse", "select.word", "select.line"}[r.Intn(5)]
			}
			n := 1 + r.Intn(3)
			trace = append(trace, fmt.Sprintf("%s x%d at %s", name, n, x.sel()))
			moved = x.doArgs(name, Args{Count: n}) != NotApplicable

		case k < 65: // scroll
			d := float32(r.Intn(200)-100) + float32(r.Intn(64))/64
			switch r.Intn(8) {
			case 0:
				d *= 20
			case 1:
				d = float32(r.Intn(3)-1) * 1e7
			}
			trace = append(trace, fmt.Sprintf("scroll %v", d))
			e.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: d, X: float32(r.Intn(40) - 20)}})
		case k < 73: // window size
			x.w = float32(150 + r.Intn(700))
			if r.Intn(3) == 0 {
				x.h = float32(80 + r.Intn(500))
			}
			trace = append(trace, fmt.Sprintf("resize to %vx%v", x.w, x.h))
		case k < 76:
			e.WrapIndent = []int{-1, 0, 0, 2, 40}[r.Intn(5)]
			trace = append(trace, fmt.Sprintf("wrap indent %d", e.WrapIndent))
		case k < 78:
			trace = append(trace, "wrap off and on")
			e.Wrap = false
			x.frame()
			if e.tree.Rows() != e.text.LineCount() {
				fail("wrap off: %d rows for %d lines", e.tree.Rows(), e.text.LineCount())
			}
			e.Wrap = true
		case k < 90: // another writer
			x.frame()
			from := randOff()
			to := from
			if r.Intn(3) == 0 {
				to = min(e.text.Len(), from+r.Intn(40))
				s := e.Text()
				for to < len(s) && !utf8.RuneStart(s[to]) {
					to++
				}
			}
			txt := wrapText(r, r.Intn(30))
			if r.Intn(4) == 0 {
				txt = strings.Repeat(txt, 6)
			}
			first := e.text.LineStart(e.pt(e.anchorOff).Line)
			above := to < first && e.text.LineCount() < 900 // wholly in lines above the first visible one
			trace = append(trace, fmt.Sprintf("foreign %d..%d -> %q (first visible line starts at %d, above=%v)", from, to, txt, first, above))
			if above {
				still = x.painted(x.frame())
			}
			foreign(from, to, txt)
		default: // click on a caret stop of a painted row
			x.frame()
			rows := x.model()
			a := sort.Search(len(rows), func(i int) bool { return rows[i].start > e.anchorOff }) - 1
			vis := int(e.viewH()/e.lineH) + 1
			i := a + r.Intn(max(1, min(vis, len(rows)-a)))
			row := rows[i]
			top := float32(i-a)*e.lineH - e.snapPx(e.anchor.dy)
			if top+10 < 0 || top+10 >= e.viewH() {
				continue
			}
			text := e.text.Slice(row.start, row.end).String()
			b := boundaries(e.text.Slice(e.text.LineStart(row.line), e.text.LineEnd(row.line)).String())
			ls := e.text.LineStart(row.line)
			var stops []int
			for c := 0; c <= len(text); c++ {
				if b[row.start-ls+c] {
					stops = append(stops, c)
				}
			}
			c := stops[r.Intn(len(stops))]
			cx := row.indent + x.cellX(row, c)
			if c == len(text) && c > 0 {
				cx = row.indent + x.cellX(row, len(text)-1) + fakeWidth(text[len(text)-1:]) // right of the last character
				if rn, _ := utf8.DecodeLastRuneInString(text); rn == '\t' || rn >= 0x80 {
					continue // its width is not that of its last byte: skip
				}
			}
			p := port.Point{X: e.textLeft() + cx + 1, Y: top + 10}
			trace = append(trace, fmt.Sprintf("click at %v,%v: row %d of line %d, column %d of %q", p.X, p.Y, row.row, row.line, c, text))
			e.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
			e.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
			if got := e.sel.Main().Head; got != row.start+c {
				fail("the click landed on offset %d, want %d", got, row.start+c)
			}
		}
		x.check(fmt.Sprintf("seed %d step %d (%s)", seed, step, trace[len(trace)-1]))
		if still != nil {
			if now := x.painted(x.frame()); fmt.Sprint(now) != fmt.Sprint(still) {
				fail("an edit above the first visible line changed what is painted:\nbefore %v\nafter  %v", still, now)
			}
		}
		// the main caret, against the model
		rows := x.model()
		head := e.sel.Main().Head
		mi, mx := x.modelCaret(rows, head, e.isUp(head))
		l, rr, cx := e.caretPos(head)
		// (the number of a row within a line past longLineBytes counts the
		// pieces not laid out at their estimates: the row is known by where
		// it starts)
		if start, _, _ := e.rowBounds(head); l != rows[mi].line || start != rows[mi].start || float32(cx) != mx {
			fail("caret at offset %d (up=%v) is shown on line %d in the row starting at %d (row %d) at x=%v; the model has line %d, the row starting at %d (row %d), x=%v",
				head, e.isUp(head), l, start, rr, cx, rows[mi].line, rows[mi].start, rows[mi].row, mx)
		}
		a := sort.Search(len(rows), func(i int) bool { return rows[i].start > e.anchorOff }) - 1
		if want := float32(mi-a)*e.lineH - e.snapPx(e.anchor.dy); mi >= a && want < e.viewH() && e.rowTop(l, rr) != want {
			fail("the caret's row is at y=%v, the model's at %v", e.rowTop(l, rr), want)
		}
		if moved {
			if top := e.rowTop(l, rr); top < 0 || top+e.lineH > e.viewH() && e.viewH() >= e.lineH {
				fail("after a caret step the caret's row is at y=%v..%v, outside the view (height %v)", top, top+e.lineH, e.viewH())
			}
		}
		if e.gen == 0 {
			fail("no layout")
		}
	}
}
