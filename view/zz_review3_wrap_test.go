package view

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review 3, soft wrap: every (line, column) <-> (row, x) mapping, checked by
// brute force over every caret stop of small random texts. The builder's
// TestRandomWrap compares painted rows and the main caret with a model; it
// does not check that motions, hit testing and painting agree with each
// other at every stop, and its fake shaper makes one cluster per rune. Here
// the properties are stated on the view's own answers, and the shaper makes
// one cluster per grapheme cluster, as a real one does.

// zzr3Shaper: one cluster per grapheme cluster; W per ASCII character, 2W
// for anything from U+1100, a tab to the next multiple of 4W.
type zzr3Shaper struct{ W float32 }

func (f zzr3Shaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 10, Descent: 3}
}

func (f zzr3Shaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	l := &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{})}
	x := float32(0)
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		a, b := g.Positions()
		r, _ := utf8.DecodeRuneInString(s[a:b])
		w := f.W
		switch {
		case r == '\t':
			w = (float32(int(x/(4*f.W)))+1)*4*f.W - x
		case r >= 0x1100:
			w *= 2
		}
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(a), Len: int32(b - a), X: x, Adv: w})
		x += w
	}
	l.Width = x
	return l
}

type zzr3Wrap struct {
	t    *testing.T
	x    *harness
	w, h float32
	sh   port.Shaper
}

func zzr3NewWrap(t *testing.T, text string, w, h float32, sh port.Shaper) *zzr3Wrap {
	// a fresh editor whose shape cache never saw another shaper
	x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
	x.doc = NewDocument(text, buffer.Options{Now: func() time.Time { return x.now }})
	x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	return &zzr3Wrap{t: t, x: x, w: w, h: h, sh: sh}
}

func (z *zzr3Wrap) frame() *recCanvas {
	c := &recCanvas{}
	z.x.ed.Frame(z.x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: z.w, Y: z.h}, Scale: 2}, c, z.sh)
	return c
}

// zzr3Stop is one place a caret can be shown.
type zzr3Stop struct {
	off       int
	up        bool
	line, row int
	x         float64
}

// stops lists every place a caret can be shown, in reading order: every
// grapheme boundary of every line, and at a soft break both sides.
func (z *zzr3Wrap) stops() (all []zzr3Stop, rows [][]zzr3Stop) {
	e := z.x.ed
	e.sync()
	for line := 0; line < e.text.LineCount(); line++ {
		l := e.ln(line)
		text := e.text.Line(line).String()
		var cols []int
		g := uniseg.NewGraphemes(text)
		for g.Next() {
			a, _ := g.Positions()
			cols = append(cols, a)
		}
		cols = append(cols, len(text))
		for r := 0; r < l.rows(); r++ {
			rr := l.row(r)
			var row []zzr3Stop
			for _, c := range cols {
				if c < rr.c0() || c > rr.c1() {
					continue
				}
				if c == rr.c1() && rr.soft && c == rr.c0() {
					continue
				}
				s := zzr3Stop{off: l.ls + c, up: rr.soft && c == rr.c1(), line: line, row: r}
				if c == rr.c0() && r > 0 {
					s.up = false
				}
				row = append(row, s)
			}
			rows = append(rows, row)
		}
	}
	for i := range rows {
		for j := range rows[i] {
			s := &rows[i][j]
			z.put(*s)
			_, _, s.x = e.caretPos(s.off)
			all = append(all, *s)
		}
	}
	return all, rows
}

// put places the one caret at a stop.
func (z *zzr3Wrap) put(s zzr3Stop) {
	e := z.x.ed
	e.sync()
	e.setSel(0, selection.Caret(s.off))
	if s.up {
		e.setUp(s.off)
	}
	e.goalsOK = false
}

func (z *zzr3Wrap) shown() zzr3Stop {
	e := z.x.ed
	e.sync()
	h := e.sel.Main().Head
	l, r, x := e.caretPos(h)
	return zzr3Stop{off: h, up: e.isUp(h), line: l, row: r, x: x}
}

func (s zzr3Stop) String() string {
	return fmt.Sprintf("offset %d (up %v) line %d row %d x %v", s.off, s.up, s.line, s.row, s.x)
}

func zzr3Nearest(row []zzr3Stop, x float64) (best []zzr3Stop) {
	d := -1.0
	for _, s := range row {
		dd := s.x - x
		if dd < 0 {
			dd = -dd
		}
		switch {
		case d < 0 || dd < d:
			d, best = dd, []zzr3Stop{s}
		case dd == d:
			best = append(best, s)
		}
	}
	return best
}

func zzr3Has(ss []zzr3Stop, s zzr3Stop) bool {
	for _, t := range ss {
		if t.off == s.off && t.row == s.row && t.line == s.line {
			return true
		}
	}
	return false
}

var zzr3Alphabet = []string{
	"a", "b", "c", " ", " ", " ", "  ", "_", ".", "(", ")", ",", "é", "é", "日", "本", "。", "「",
	"👍🏽", "👨‍👩‍👧", "🇳🇱", "x", "fn", "\t", "word", "longerword", "averyveryverylongwordindeed", "\n",
}

func zzr3Text(r *rand.Rand, n int) string {
	var sb strings.Builder
	if r.Intn(2) == 0 {
		sb.WriteString(strings.Repeat(" ", r.Intn(6)))
	}
	for range n {
		sb.WriteString(zzr3Alphabet[r.Intn(len(zzr3Alphabet))])
	}
	return sb.String()
}

// zzr3Check runs the properties on one text and width and reports the
// first failures of each kind.
func zzr3Check(t *testing.T, name, text string, w float32, ind int, sh port.Shaper) {
	z := zzr3NewWrap(t, text, w, 4000, sh)
	e := z.x.ed
	e.Wrap, e.WrapIndent = true, ind
	z.frame()
	all, rows := z.stops()
	seen := map[string]bool{}
	fail := func(kind, f string, a ...any) {
		if !seen[kind] {
			seen[kind] = true
			t.Errorf("%s (width %v, indent %d, text %q): %s: %s", name, w, ind, text, kind, fmt.Sprintf(f, a...))
		}
	}
	// 1. A caret is shown where it was put, and its x is inside the row.
	for _, s := range all {
		z.put(s)
		if g := z.shown(); g.line != s.line || g.row != s.row {
			fail("caret row", "a caret put at %v is shown at %v", s, g)
		}
		if s.x < 0 || s.x > float64(e.wrapW) {
			fail("caret x", "%v is outside the row [0, %v]", s, e.wrapW)
		}
	}
	// 1b. No row is wider than the wrap width (W4: "rows no wider than
	// width"), blanks at its end and a single cluster wider than the row
	// apart. With wrap on there is no horizontal scroll (W3), so what is
	// past the edge cannot be seen at all.
	for line := 0; line < e.text.LineCount(); line++ {
		l := e.ln(line)
		lt := e.text.Line(line).String()
		for r := 0; r < l.rows(); r++ {
			rr := l.row(r)
			end := rr.c0() + len(strings.TrimRight(lt[rr.c0():rr.c1()], " \t"))
			if uniseg.GraphemeClusterCount(lt[rr.c0():end]) < 2 {
				continue
			}
			if x := rr.caretX(end); x > float64(e.wrapW)+0.01 {
				fail("row width", "row %d of line %d (%q) ends at x %v, the wrap width is %v", r, line, lt[rr.c0():end], x, e.wrapW)
			}
		}
	}
	// 2. Within a row x never decreases; the first stop of a continuation
	// row is at the hanging indent.
	for _, row := range rows {
		for j := 1; j < len(row); j++ {
			if row[j].x < row[j-1].x {
				fail("order", "%v is left of %v", row[j], row[j-1])
			}
		}
	}
	// 3. Hit testing: a click exactly on a caret's x in its row gives that
	// caret (or another stop of the row with the same x).
	// (Blanks hanging past the edge have their caret drawn at the edge, W4:
	// such carets are not where their text is, and are left out.)
	edge := func(s zzr3Stop) bool { return s.x >= float64(e.wrapW) }
	for _, s := range all {
		if edge(s) {
			continue
		}
		off, up := e.offAtRowX(s.line, s.row, s.x)
		ok := off == s.off && up == s.up
		if !ok {
			for _, o := range rows[zzr3RowIndex(rows, s)] {
				if o.x == s.x && o.off == off && o.up == up {
					ok = true
				}
			}
		}
		if !ok {
			fail("hit", "a hit at the x of %v gives offset %d (up %v)", s, off, up)
		}
	}
	// 4. Down goes to the nearest stop of the next row, and up from there
	// comes back to the row it left, at the nearest stop to the same x.
	for i, row := range rows {
		for _, s := range row {
			z.put(s)
			z.x.do("cursor.lineDown")
			g := z.shown()
			if i+1 == len(rows) {
				if g.off != len(text) {
					fail("down at the end", "down from %v on the last row gives %v, want the end of the text", s, g)
				}
				continue
			}
			if last := rows[i+1][len(rows[i+1])-1]; edge(last) && !edge(g) && g.row == last.row && g.line == last.line {
				continue // the next row ends past the edge: its last stops are not where they are drawn
			}
			if want := zzr3Nearest(rows[i+1], s.x); !zzr3Has(want, g) {
				fail("down", "down from %v gives %v, want %v", s, g, want)
				continue
			}
			if edge(s) {
				continue
			}
			z.x.do("cursor.lineUp")
			b := z.shown()
			if want := zzr3Nearest(row, s.x); !zzr3Has(want, b) {
				fail("down then up", "down then up from %v gives %v, want %v (goal x %v)", s, b, want, s.x)
			}
		}
	}
	// 5. End goes to the last stop of the row, Home to its first (on a
	// line's first row: first non-blank or column 0, either is accepted).
	for _, row := range rows {
		for _, s := range row {
			z.put(s)
			z.x.do("cursor.lineEnd")
			g := z.shown()
			last := row[len(row)-1]
			if s.off != last.off && (g.off != last.off || g.row != last.row || g.line != last.line) {
				fail("End", "End from %v gives %v, want %v", s, g, last)
			}
			z.put(s)
			z.x.do("cursor.lineStart")
			g = z.shown()
			if s.row > 0 && s.off != row[0].off && (g.off != row[0].off || g.row != s.row) {
				fail("Home", "Home from %v gives %v, want %v", s, g, row[0])
			}
		}
	}
	// 6. Right from every stop walks through every stop's offset in order
	// and never leaves a caret shown on a row that does not hold it.
	z.put(all[0])
	for range len(all) + 2 {
		before := z.shown()
		z.x.do("cursor.charRight")
		g := z.shown()
		if g.off == before.off {
			break
		}
		if !zzr3Has(all, g) {
			fail("right", "right from %v shows the caret at %v, which is no stop of that row", before, g)
		}
	}
	// 7. Selection painting: a selection from one stop to a later one in
	// the same row is one fill, from the one caret's x to the other's.
	for _, row := range rows {
		if len(row) < 3 {
			continue
		}
		a, b := row[0], row[len(row)-1]
		for len(row) > 0 && edge(row[len(row)-1]) {
			row = row[:len(row)-1]
		}
		if len(row) < 3 {
			continue
		}
		b = row[len(row)-1]
		if a.x == b.x {
			continue
		}
		e.sync()
		e.setSel(0, selection.Range{Anchor: a.off, Head: b.off})
		if b.up {
			e.setUp(b.off)
		}
		c := z.frame()
		top := e.rowTop(a.line, a.row)
		var got []port.Rect
		for _, f := range c.fills {
			if f.c == e.Theme.Tints.Selection && f.r.Max.X > f.r.Min.X {
				got = append(got, f.r)
			}
		}
		x0, x1 := e.viewX(a.x), e.viewX(b.x)
		if len(got) != 1 || got[0].Min.Y != top || got[0].Min.X != x0 || got[0].Max.X != x1 {
			fail("selection", "the selection from %v to %v is painted as %v, want one box from x %v to %v at y %v", a, b, got, x0, x1, top)
		}
	}
}

func zzr3RowIndex(rows [][]zzr3Stop, s zzr3Stop) int {
	for i, row := range rows {
		if len(row) > 0 && row[0].line == s.line && row[0].row == s.row {
			return i
		}
	}
	return 0
}

func zzr3RunWrap(t *testing.T, sh port.Shaper, seeds int, extra ...string) {
	for seed := 1; seed <= seeds; seed++ {
		r := rand.New(rand.NewSource(int64(seed)))
		text := zzr3Text(r, 5+r.Intn(60))
		if len(extra) > 0 { // sprinkle the extra pieces in
			parts := strings.SplitAfter(text, " ")
			for i := range parts {
				if r.Intn(3) == 0 {
					parts[i] += extra[r.Intn(len(extra))]
				}
			}
			text = strings.Join(parts, "")
		}
		w := float32(90 + r.Intn(370))
		ind := []int{-1, 0, 0, 2, 40}[r.Intn(5)]
		zzr3Check(t, fmt.Sprintf("seed %d", seed), text, w, ind, sh)
		if t.Failed() {
			return
		}
	}
}

// Lines with right-to-left script are laid out row by row when they wrap
// (W9); the builder's randomized test leaves them out.
func TestZZReview3WrapMappingsRTL(t *testing.T) {
	zzr3RunWrap(t, zzr3Shaper{W: testCW}, 100, "שלום", "עולם ", "مرحبا ", "\t", "אב\tג")
}
