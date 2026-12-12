package view

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// longPieces returns the text of every piece of a long line, in order: from
// the view's layout of the line, or, if it has none, from one made afresh.
// It looks at no piece (nothing is laid out or remembered by it).
func longPieces(e *Editor, line int) []string {
	ls := e.text.LineStart(line)
	n := e.text.LineEnd(line) - ls
	L := e.long[line]
	if L == nil || L.n != n {
		L = e.buildLong(ls, n)
	}
	return piecesOf(e, line, L)
}

func piecesOf(e *Editor, line int, L *longLayout) []string {
	ls := e.text.LineStart(line)
	l := lineRef{e: e, i: line, ls: ls, n: L.n, long: L}
	var out []string
	for si := range L.sp {
		for m := 0; m < L.sp[si].pieces(); m++ {
			a, b := l.cutAt(si, m), l.cutAt(si, m+1)
			out = append(out, e.text.Slice(ls+L.off[si]+a, ls+L.off[si]+b).String())
		}
	}
	return out
}

// longTexts are kinds of text a long line is made of. None has a line
// break.
var longTexts = map[string]func(r *rand.Rand, n int) string{
	"prose": func(r *rand.Rand, n int) string {
		var sb strings.Builder
		for i := 0; sb.Len() < n; i++ {
			fmt.Fprintf(&sb, "%s%d ", []string{"lorem", "ipsum", "dolor", "sit", "amet,", "consectetur", "a", "of"}[r.Intn(8)], r.Intn(1000))
		}
		return sb.String()
	},
	"one word repeated": func(_ *rand.Rand, n int) string {
		return strings.Repeat("lorem ipsum dolor sit amet 0123456789 ", n/38)
	},
	"one letter": func(_ *rand.Rand, n int) string { return strings.Repeat("a", n) },
	"no blanks": func(r *rand.Rand, n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"[r.Intn(64)]
		}
		return string(b)
	},
	"CJK": func(r *rand.Rand, n int) string {
		var sb strings.Builder
		for sb.Len() < n {
			sb.WriteRune(rune(0x4e00 + r.Intn(3000)))
			if r.Intn(40) == 0 {
				sb.WriteString("。")
			}
		}
		return sb.String()
	},
	"Devanagari without blanks": func(r *rand.Rand, n int) string {
		syll := []string{"न", "म", "स्ते", "दु", "नि", "या", "कै", "से", "हो", "क्ष", "त्र", "ज्ञ", "श्री", "र्क"}
		var sb strings.Builder
		for sb.Len() < n {
			sb.WriteString(syll[r.Intn(len(syll))])
		}
		return sb.String()
	},
	"every kind of cluster": func(r *rand.Rand, n int) string { return longSample(r, n) },
	"blanks and marks": func(r *rand.Rand, n int) string {
		var sb strings.Builder
		for sb.Len() < n {
			sb.WriteString([]string{" ", "  ", " ́", "é", "\t", "x", "👨‍👩‍👧", "🇳🇱", "각", "가"}[r.Intn(10)])
		}
		return sb.String()
	},
}

// checkCuts holds the view's layout of a long line to what the rule says:
// the pieces are the line's text, laid out afresh the line is cut at the
// same places, and every cut is a place a cut may be.
func checkCuts(t *testing.T, e *Editor, line int, what string) {
	t.Helper()
	ls := e.text.LineStart(line)
	text := e.text.Slice(ls, e.text.LineEnd(line)).String()
	if len(text) <= longLineBytes {
		return
	}
	e.ln(line)
	L := e.long[line]
	got := piecesOf(e, line, L)
	if strings.Join(got, "") != text {
		t.Fatalf("%s: the pieces of line %d are not its text", what, line)
	}
	fresh := piecesOf(e, line, e.buildLong(ls, len(text)))
	if len(got) != len(fresh) {
		t.Fatalf("%s: line %d is in %d pieces; laid out afresh, in %d", what, line, len(got), len(fresh))
	}
	stops := boundaries(text)
	col := 0
	var tab glueTab
	for k := range got {
		if got[k] != fresh[k] {
			t.Fatalf("%s: piece %d of line %d is %d bytes at column %d; laid out afresh, %d bytes", what, k, line, len(got[k]), col, len(fresh[k]))
		}
		if k > 0 {
			if !stops[col] {
				t.Fatalf("%s: piece %d of line %d starts at column %d, inside a grapheme cluster (%q | %q)", what, k, line, col, text[max(0, col-12):col], text[col:min(len(text), col+12)])
			}
			if p, c := runeBefore(text, col), runeAt(text, col); tab.cutClass(p, c) == 0 {
				t.Fatalf("%s: piece %d of line %d starts at column %d, which is not a place to cut (%q | %q)", what, k, line, col, text[max(0, col-12):col], text[col:min(len(text), col+12)])
			}
		}
		if len(got[k]) > cutL*3/2+cutSnap+8 || (len(got[k]) < cutL/2-cutSnap && len(got) > 1 && len(text) > 2*cutL) {
			t.Fatalf("%s: piece %d of line %d is %d bytes", what, k, line, len(got[k]))
		}
		col += len(got[k])
	}
}

// Where a long line is cut is a function of its text. Not of how the rope
// stores it, and not of the edits that made it: after any run of edits, by
// one cursor or several, by the human or by another writer, two between
// frames or one, the view's pieces are those of the same text opened
// afresh. Every cut is at a grapheme cluster boundary, at a place the rule
// allows.
func TestLongLineCutsAreAFunctionOfTheText(t *testing.T) {
	seeds := 3
	if testing.Short() {
		seeds = 1
	}
	for name, mk := range longTexts {
		for seed := int64(1); seed <= int64(seeds); seed++ {
			r := rand.New(rand.NewSource(seed))
			x := newHarness(t, "first\n"+mk(r, 40<<10)+"\nlast\n")
			what := fmt.Sprintf("%s, seed %d", name, seed)
			checkCuts(t, x.ed, 1, what)
			for step := 0; step < 60; step++ {
				x.ed.sync()
				ls, le := x.ed.text.LineStart(1), x.ed.text.LineEnd(1)
				at := func() int { return x.ed.snapOff(ls+r.Intn(le-ls+1), false) }
				ins := func() string {
					switch r.Intn(5) {
					case 0:
						return strings.ReplaceAll(mk(r, 1+r.Intn(3000)), "\n", "")
					case 1:
						return " "
					case 2:
						return strings.ReplaceAll(randText(r, 3), "\n", "")
					}
					return string(rune('a' + r.Intn(26)))
				}
				var rs []selection.Range
				for range 1 + r.Intn(4) {
					a := at()
					h := a
					if r.Intn(3) == 0 {
						h = x.ed.snapOff(min(le, a+r.Intn(2000)), false)
					}
					rs = append(rs, selection.Range{Anchor: a, Head: h})
				}
				x.setSel(0, rs...)
				switch r.Intn(7) {
				case 0:
					x.do("delete.charLeft")
				case 1:
					x.do("edit.undo")
				case 2: // another writer, twice before the view looks
					for range 2 {
						a := at()
						x.ed.Doc.Buf.Snapshot()
						z2Agent(t, x, a, x.ed.snapOff(min(le, a+r.Intn(50)), false), ins())
						ls, le = x.doc.Buf.Snapshot().Text().LineStart(1), x.doc.Buf.Snapshot().Text().LineEnd(1)
						x.ed.sync()
						if r.Intn(2) == 0 {
							x.frame()
						}
					}
				default:
					x.doArgs("edit.insert", Args{Text: ins()})
				}
				if r.Intn(3) == 0 {
					x.frame()
				}
				x.ed.sync()
				if x.ed.text.LineCount() < 3 {
					break
				}
				checkCuts(t, x.ed, 1, fmt.Sprintf("%s, step %d", what, step))
			}
			// and the same text in another rope: opened afresh
			x.ed.sync()
			y := newHarness(t, x.text())
			a, b := longPieces(x.ed, 1), longPieces(y.ed, 1)
			if fmt.Sprint(a) != fmt.Sprint(b) {
				t.Fatalf("%s: the edited line is in %d pieces; the same text opened afresh, in %d, or they differ", what, len(a), len(b))
			}
		}
	}
}

// kernShaper is a shaper whose advances depend on context, as a real one's
// do: inside a word every character after the first is half a pixel
// narrower, and a grapheme cluster is one cluster whose width depends on
// how many characters it has. Shaping a text in two parts gives the same
// positions as shaping it whole only if the cut is between words and
// between clusters.
type kernShaper struct{ W float32 }

func (f kernShaper) FontMetrics(port.FontSpec) port.Metrics {
	return port.Metrics{Ascent: 10, Descent: 3}
}

func (f kernShaper) ShapeLine(s string, _ []port.FontRun) *port.ShapedLine {
	l := &port.ShapedLine{Text: s, Metrics: f.FontMetrics(port.FontSpec{})}
	x := float32(0)
	prevWord := false
	for i := 0; i < len(s); {
		j := NextStop(s, i)
		r := runeAt(s, i)
		w := f.W + float32(len([]rune(s[i:j]))-1)*1.25
		if r >= 0x1100 {
			w += f.W
		}
		word := classOf(r) == classWord && r < 0x1100
		if word && prevWord {
			w -= 0.5
		}
		prevWord = word
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(j - i), X: x, Adv: w})
		x += w
		i = j
	}
	l.Width = x
	return l
}

// A caret in a long line is where shaping the whole line in one piece
// would put it: within 0.05 px for every caret stop of the first 30 KB
// (further in, it is so once the text before it has been seen; see
// exactify). The shaper is one whose advances depend on context.
func TestLongLineCaretsMatchTheWholeLine(t *testing.T) {
	sh := kernShaper{W: 8}
	for _, name := range []string{"prose", "every kind of cluster", "CJK", "blanks and marks"} {
		r := rand.New(rand.NewSource(3))
		// (tabs aside: on a long line they go to stops counted from the
		// piece's start, DECISIONS item 9)
		line := strings.ReplaceAll(longTexts[name](r, 48<<10), "\t", " ")
		x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
		x.doc = NewDocument("first\n"+line+"\nlast\n", buffer.Options{Now: func() time.Time { return x.now }})
		x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
		e := x.ed
		e.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: testH}, Scale: 2}, &recCanvas{}, sh)
		whole := sh.ShapeLine(line, nil)
		l := e.ln(1)
		worst, at := 0.0, 0
		n := 0
		for _, c := range whole.Clusters {
			col := int(c.Byte)
			if col > 30<<10 {
				break
			}
			if r.Intn(7) != 0 {
				continue
			}
			n++
			if d := math.Abs(l.flatX(col) - float64(c.X)); d > worst {
				worst, at = d, col
			}
		}
		if worst > 0.05 {
			t.Errorf("%s: of %d caret stops the worst is %.2f px from where the whole line's shaping puts it (column %d)", name, n, worst, at)
		}
	}
}

// What a keystroke and a frame cost on a long line does not grow with the
// line, and grows with the number of cursors no faster than their number.
//
//	read:   the text within 3*cutR+32 bytes of each edit (edits closer than
//	        that share a reading), the text an edit removes or inserts, and
//	        the pieces in view;
//	shaped: the segment an edit is in and what else of the pieces in view
//	        was not shaped before;
//	plus one pass over the line's spans (a few numbers per 2.5 KB of line)
//	to renumber them, which is not counted here: BenchmarkLongLine times it.
func TestLongLineCostDoesNotGrowWithTheLine(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an 8 MB line")
	}
	type cost struct{ read, shaped int }
	measure := func(name string, size, cursors int, agent bool) cost {
		r := rand.New(rand.NewSource(5))
		x := newHarness(t, longTexts[name](r, size))
		e := x.ed
		shaped := 0
		sh := countShaper{fakeShaper{W: testCW}, &shaped}
		frame := func() {
			e.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: testH}, Scale: 2}, &recCanvas{}, sh)
		}
		n := e.text.Len()
		var rs []selection.Range
		for c := 0; c < cursors; c++ {
			rs = append(rs, selection.Caret(e.snapOff(n/2+c*(n/4/cursors), false)))
		}
		x.setSel(0, rs...)
		e.touched(x.host, 0)
		frame()
		worst := cost{}
		for i := 0; i < 12; i++ {
			e.scanned, shaped = 0, 0
			if agent {
				for range 2 { // another writer, twice between two frames
					z2Agent(t, x, e.snapOff(n/2-5000-i*7, false), e.snapOff(n/2-5000-i*7, false), "zz")
				}
			} else {
				x.doArgs("edit.insert", Args{Text: "k"})
			}
			frame()
			worst.read, worst.shaped = max(worst.read, e.scanned), max(worst.shaped, shaped)
		}
		return worst
	}
	for _, name := range []string{"prose", "one word repeated", "no blanks", "CJK"} {
		small, big := measure(name, 256<<10, 1, false), measure(name, 8<<20, 1, false)
		t.Logf("%-18s one cursor: 256 KB line reads %d and shapes %d bytes per keystroke; 8 MB line %d and %d", name, small.read, small.shaped, big.read, big.shaped)
		const perEdit = 32<<10 + 2*(3*cutR+32) // a group read whole, or the reach on both sides
		if big.read > perEdit+3*cutL*3/2 || big.read > 2*small.read+4096 {
			t.Errorf("%s: a keystroke reads %d bytes of an 8 MB line and %d of a 256 KB line", name, big.read, small.read)
		}
		if big.shaped > 2*cutL*3/2 || big.shaped > 2*small.shaped+1024 {
			t.Errorf("%s: a keystroke shapes %d bytes of an 8 MB line and %d of a 256 KB line", name, big.shaped, small.shaped)
		}
		many := measure(name, 8<<20, 16, false)
		t.Logf("%-18s 16 cursors in the 8 MB line: reads %d, shapes %d", name, many.read, many.shaped)
		if many.read > 16*perEdit || many.shaped > 2*cutL*3/2+16*segHard {
			t.Errorf("%s: with 16 cursors a keystroke reads %d and shapes %d bytes", name, many.read, many.shaped)
		}
		ag := measure(name, 8<<20, 1, true)
		t.Logf("%-18s two edits by another writer, then a frame: reads %d, shapes %d", name, ag.read, ag.shaped)
		if ag.read > 2*perEdit+3*cutL*3/2 || ag.shaped > 2*cutL*3/2 {
			t.Errorf("%s: two edits by another writer and a frame read %d and shape %d bytes of an 8 MB line", name, ag.read, ag.shaped)
		}
	}
}
