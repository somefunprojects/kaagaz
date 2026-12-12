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

// A tab in a long line goes to the tab stop of the line, not to one counted
// from where its piece starts: carets are where the layout of the whole
// line puts them, for text whose x is exact (here: the first 30 KB, which a
// caret makes exact, see exactify).
func TestLongLineTabsGoToTheLinesStops(t *testing.T) {
	sh := kernShaper{W: 8}
	for _, name := range []string{"prose", "blanks and marks", "CJK"} {
		r := rand.New(rand.NewSource(3))
		var sb strings.Builder
		for _, w := range strings.SplitAfter(longTexts[name](r, 48<<10), " ") {
			sb.WriteString(w)
			if r.Intn(30) == 0 {
				sb.WriteString("\t")
			}
		}
		line := sb.String()
		x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
		x.doc = NewDocument("first\n"+line+"\nlast\n", buffer.Options{Now: func() time.Time { return x.now }})
		x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
		e := x.ed
		e.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: testH}, Scale: 2}, &recCanvas{}, sh)
		whole := NewShapeCache().LayoutPlain(sh, line, e.Font, float32(e.TabWidth)*e.charW)
		l := e.ln(1)
		worst, at, n := 0.0, 0, 0
		for _, c := range whole.Clusters {
			col := int(c.Byte)
			if col > 30<<10 {
				break
			}
			if r.Intn(5) != 0 && line[col] != '\t' {
				continue
			}
			n++
			if d := math.Abs(l.flatX(col) - float64(c.X)); d > worst {
				worst, at = d, col
			}
		}
		if worst > 0.05 {
			t.Errorf("%s: of %d caret stops the worst is %.2f px from where the whole line's layout puts it (column %d)", name, n, worst, at)
		}
	}
}

// Review 3, finding 2: a long line is cut at grapheme cluster boundaries
// only, by the segmentation the caret stops use, in text where no place
// can be told a boundary from its two neighbours.

// clusterTexts are kinds of text in which whether a place is a boundary
// depends on more than the two characters around it, or in which there is
// no boundary for longer than a piece.
var clusterTexts = map[string]func(r *rand.Rand, n int) string{
	"flags after an odd indicator": func(_ *rand.Rand, n int) string {
		return "🇳x" + strings.Repeat("🇳🇱", n/8)
	},
	"flags in runs": func(r *rand.Rand, n int) string {
		var sb strings.Builder
		for sb.Len() < n {
			for k := r.Intn(900); k > 0; k-- {
				sb.WriteRune(rune(0x1f1e6 + r.Intn(26)))
			}
			sb.WriteString([]string{"x", " ", "中", "é", ""}[r.Intn(5)])
		}
		return sb.String()
	},
	"decomposed Hangul": func(_ *rand.Rand, n int) string { return strings.Repeat("한글", n/18) },
	"jamo at random": func(r *rand.Rand, n int) string {
		var sb strings.Builder
		for sb.Len() < n {
			sb.WriteRune([]rune{0x1100, 0x1112, 0x1161, 0x1175, 0x11a8, 0x11ab, 0xac00, 0xac01}[r.Intn(8)])
		}
		return sb.String()
	},
	"one cluster": func(_ *rand.Rand, n int) string { return "a" + strings.Repeat("́", n/2) },
	"long clusters between words": func(r *rand.Rand, n int) string {
		var sb strings.Builder
		for sb.Len() < n {
			sb.WriteString("word e")
			sb.WriteString(strings.Repeat("́", r.Intn(4000)))
			sb.WriteString(" 👨‍👩‍👧क्षि")
		}
		return sb.String()
	},
	"joiners and conjuncts": func(r *rand.Rand, n int) string {
		var sb strings.Builder
		for sb.Len() < n {
			sb.WriteString([]string{"👨", "‍", "👩", "क", "्", "ष", "ि", "🇳", "️", "🏽", "؀", "a"}[r.Intn(12)])
		}
		return sb.String()
	},
}

// A place certainBoundary accepts is a boundary of the whole text, whatever
// the text.
func TestCertainBoundaryIsABoundary(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	alphabet := []rune{'a', ' ', '\t', 0x301, 0x200d, 0x1f468, 0x1f469, 0x1f1f3, 0x1f1f1, 0x915, 0x94d, 0x937, 0x93f, 0x1100, 0x1161, 0x11a8, 0xac00, 0xac01,
		0x4e2d, 0xe9, 0x600, 0xfe0f, 0x1f3fd, 0x20e3, '1', 0x903, 0xe01, 0xe33, 0x1f600, 0xa9, 0x1}
	accepted := 0
	for i := 0; i < 20000; i++ {
		var sb strings.Builder
		for k := 2 + r.Intn(12); k > 0; k-- {
			sb.WriteRune(alphabet[r.Intn(len(alphabet))])
		}
		s := sb.String()
		stops := boundaries(s)
		for col := range s {
			if col == 0 {
				continue
			}
			if certainBoundary(runeBefore(s, col), runeAt(s, col)) {
				accepted++
				if !stops[col] {
					t.Fatalf("certainBoundary accepts column %d of %q (%+q), which is inside a cluster", col, s, s)
				}
			}
			if got := safeStart(s, col); !stops[got] || got > col {
				t.Fatalf("safeStart(%+q, %d) = %d, not a boundary at or before it", s, col, got)
			}
			if IsStop(s, col) != stops[col] {
				t.Fatalf("IsStop(%+q, %d) = %v", s, col, !stops[col])
			}
		}
	}
	if accepted == 0 {
		t.Fatal("nothing was accepted")
	}
}

// clusterCheck: the pieces are the line's text, equal those of the text laid
// out afresh, and every piece starts at a cluster boundary.
func clusterCheck(t *testing.T, e *Editor, line int, what string) {
	t.Helper()
	ls := e.text.LineStart(line)
	text := e.text.Slice(ls, e.text.LineEnd(line)).String()
	if len(text) <= longLineBytes {
		return
	}
	e.ln(line)
	got := piecesOf(e, line, e.long[line])
	if strings.Join(got, "") != text {
		t.Fatalf("%s: the pieces of line %d are not its text", what, line)
	}
	fresh := piecesOf(e, line, e.buildLong(ls, len(text)))
	if fmt.Sprint(len(got)) != fmt.Sprint(len(fresh)) {
		t.Fatalf("%s: %d pieces; laid out afresh, %d", what, len(got), len(fresh))
	}
	stops := boundaries(text)
	col := 0
	for k := range got {
		if got[k] != fresh[k] {
			t.Fatalf("%s: piece %d is %d bytes at column %d; laid out afresh, %d bytes", what, k, len(got[k]), col, len(fresh[k]))
		}
		if !stops[col] {
			t.Fatalf("%s: piece %d starts at column %d inside a cluster", what, k, col)
		}
		col += len(got[k])
	}
	// and the pieces the view walks are the ones with text, in order
	l := e.ln(line)
	var walked []string
	for p, ok := l.firstPiece(), true; ok; p, ok = l.nextPiece(p) {
		if l.pText(p) == "" {
			t.Fatalf("%s: the walk forward meets an empty piece %v", what, p)
		}
		if q := l.pieceAt(l.pOff(p)); q != p {
			t.Fatalf("%s: pieceAt(%d) is %v, the piece that starts there is %v", what, l.pOff(p), q, p)
		}
		walked = append(walked, l.pText(p))
	}
	if strings.Join(walked, "") != text {
		t.Fatalf("%s: the pieces walked forward are not the line's text", what)
	}
	n := 0
	for p, ok := l.lastPiece(), true; ok; p, ok = l.prevPiece(p) {
		n++
		if l.pText(p) != walked[len(walked)-n] {
			t.Fatalf("%s: the walk back differs from the walk forward at piece %v", what, p)
		}
	}
	if n != len(walked) {
		t.Fatalf("%s: %d pieces walked back, %d forward", what, n, len(walked))
	}
}

func TestLongLineCutsOnlyAtClusterBoundaries(t *testing.T) {
	for name, mk := range clusterTexts {
		for _, wrap := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/wrap=%v", name, wrap), func(t *testing.T) { clusterRun(t, name, mk, wrap) })
		}
	}
}

func clusterRun(t *testing.T, name string, mk func(r *rand.Rand, n int) string, wrap bool) {
	{
		{
			r := rand.New(rand.NewSource(7))
			size := 40 << 10
			if testing.Short() {
				size = 10 << 10
			}
			x := newHarness(t, "first\n"+mk(r, size)+"\nlast\n")
			x.ed.Wrap = wrap
			x.frame()
			what := fmt.Sprintf("%s, wrap %v", name, wrap)
			clusterCheck(t, x.ed, 1, what)
			e := x.ed
			for step := 0; step < 40; step++ {
				e.sync()
				ls, le := e.text.LineStart(1), e.text.LineEnd(1)
				at := e.snapOff(ls+r.Intn(le-ls+1), false)
				// every caret is on a boundary of the whole line
				text := e.text.Slice(ls, le).String()
				if !boundaries(text)[at-ls] {
					t.Fatalf("%s, step %d: a caret snapped to column %d, inside a cluster", what, step, at-ls)
				}
				x.setSel(0, selection.Caret(at))
				op := r.Intn(8)
				if at == ls && op == 0 {
					op = 7 // not joining the line to the one before
				}
				switch op {
				case 0:
					x.do("delete.charLeft")
				case 1:
					x.do("edit.undo")
				case 2:
					z2Agent(t, x, at, at, []string{"🇳", "́", " ", "ᄒ"}[r.Intn(4)])
				case 3:
					x.do("cursor.lineEnd")
				case 4:
					x.do("cursor.pageDown")
				default:
					x.doArgs("edit.insert", Args{Text: []string{"🇳", "́", " ", "x", "ᅡ", "‍", "word "}[r.Intn(7)]})
				}
				e.touched(x.host, 0)
				x.frame()
				e.sync()
				if e.text.LineCount() < 3 {
					break
				}
				clusterCheck(t, e, 1, fmt.Sprintf("%s, step %d", what, step))
			}
			if e.unsettled != 0 {
				t.Errorf("%s: %d frames painted while something still moved", what, e.unsettled)
			}
		}
	}
}
