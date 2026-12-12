package view

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// Boxes (box.go; ruling R33). The scenarios in testdata/scenarios show the
// comment boxes of the workspace; these are the text view's own promises
// about any box, which need no workspace.

// boxes makes the editor show the given boxes (key, line, height).
type testBox struct {
	key  string
	line int
	h    float32
}

func setBoxes(x *harness, painted *[]port.Rect, bs ...testBox) {
	x.ed.Boxes = func(snap *buffer.Snapshot, width float32) []Box {
		var out []Box
		for _, b := range bs {
			out = append(out, Box{Key: b.key, At: snap.Text().LineStart(b.line), Height: b.h,
				Paint: func(_ port.Canvas, _ port.Shaper, r, vis port.Rect) {
					if painted != nil {
						*painted = append(*painted, r)
					}
				}})
		}
		return out
	}
}

// lineTops is the view y of the first row of lines [from, to].
func lineTops(x *harness, from, to int) []float32 {
	var out []float32
	for i := from; i <= to; i++ {
		out = append(out, x.ed.lineTop(i))
	}
	return out
}

// Opening, growing and closing a box moves no line at or above its own,
// and every line under it by the box's height: scrolled or not, wrapped or
// not, with the box in view or under the last line. A box above the view
// moves nothing in view: there the lines above it make the room.
func TestBoxNeverMovesTheLinesAboveIt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wrap   bool
		scroll float32 // rows scrolled before the box opens
		line   int     // the box's line
	}{
		{"at the top", false, 0, 3},
		{"scrolled, box in view", false, 7.5, 12},
		{"box above the view", false, 30, 4},
		{"box under the last line", false, 185, 199},
		{"wrapped", true, 7.5, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := numbered(200)
			if tc.wrap {
				text = strings.ReplaceAll(text, "\n", " "+strings.Repeat("word ", 40)+"\n")
			}
			x := newHarness(t, text)
			x.ed.Wrap = tc.wrap
			x.frame()
			x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: tc.scroll * x.ed.lineH}})
			x.frame()
			x.frame()
			before := lineTops(x, 0, 199)
			top := x.ed.TopLine()

			for _, h := range []float32{63, 126, 0} { // open, grow, close
				if h == 0 {
					setBoxes(x, nil)
				} else {
					setBoxes(x, nil, testBox{"b", tc.line, h})
				}
				x.frame()
				x.frame()
				if got := x.ed.TopLine(); got != top {
					t.Fatalf("box %v px: the first line in view was %d, is %d", h, top, got)
				}
				after := lineTops(x, 0, 199)
				for i := range before {
					want := before[i]
					switch {
					case tc.line >= top && i > tc.line:
						want += h
					case tc.line < top && i <= tc.line:
						want -= h // out of view, above
					}
					if after[i] != want {
						t.Fatalf("box %v px under line %d: line %d is at y %v, want %v", h, tc.line, i, after[i], want)
					}
				}
			}
		})
	}
}

// A box is painted under its line, as wide as the text area, and a press
// in it puts no caret anywhere.
func TestBoxIsPaintedUnderItsLineAndTakesNoCaret(t *testing.T) {
	x := newHarness(t, numbered(50))
	var painted []port.Rect
	setBoxes(x, &painted, testBox{"b", 4, 42})
	x.frame()
	painted = painted[:0]
	x.frame()
	if len(painted) != 1 {
		t.Fatalf("the box was painted %d times", len(painted))
	}
	r := painted[0]
	if want := x.ed.lineTop(4) + x.ed.lineH; r.Min.Y != want || r.Dy() != 42 {
		t.Fatalf("the box is at y %v, %v tall; want %v, 42", r.Min.Y, r.Dy(), want)
	}
	if r.Min.X != x.ed.gutterW() || r.Max.X != testW {
		t.Fatalf("the box spans x %v..%v, want the text area %v..%v", r.Min.X, r.Max.X, x.ed.gutterW(), float32(testW))
	}
	if got := x.ed.lineTop(5); got != r.Max.Y {
		t.Fatalf("the next line is at %v, want right under the box at %v", got, r.Max.Y)
	}
	sel := x.sel()
	for _, p := range []port.Point{{X: r.Min.X + 30, Y: r.Min.Y + 1}, {X: 2, Y: r.Max.Y - 1}} { // in the box; in the gutter beside it
		if key, _, ok := x.ed.BoxAt(p); !ok || key != "b" {
			t.Fatalf("BoxAt(%v) = %q, %v", p, key, ok)
		}
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
		x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	}
	if got := x.sel(); got != sel {
		t.Fatalf("a press in the box moved the caret: %s, was %s", got, sel)
	}
	if _, _, ok := x.ed.BoxAt(port.Point{X: r.Min.X + 30, Y: r.Min.Y - 1}); ok {
		t.Fatal("BoxAt names the box for a point on the line above it")
	}
}

// A box taller than the view is scrolled through like text: small wheel
// steps go into it, through it and on to the lines under it, and back.
func TestWheelGoesThroughATallBox(t *testing.T) {
	x := newHarness(t, numbered(100))
	H := x.ed.viewH()
	setBoxes(x, nil, testBox{"tall", 5, 3 * H})
	x.frame()
	step := float32(50)
	seenInside := false
	for i := 0; i < 400 && x.ed.TopLine() < 30; i++ {
		y := x.ed.ScrollY()
		x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: step}})
		x.frame()
		if got := x.ed.ScrollY(); got != y+float64(step) {
			t.Fatalf("step %d: scrolled from %v to %v, want %v", i, y, got, y+float64(step))
		}
		if x.ed.lineTop(5)+x.ed.lineH < 0 && x.ed.lineTop(6) > H {
			seenInside = true // nothing but the box in view
		}
	}
	if !seenInside {
		t.Fatal("the view was never wholly inside the box")
	}
	if x.ed.TopLine() < 30 {
		t.Fatalf("the wheel did not get past the box: first line in view %d", x.ed.TopLine())
	}
	for i := 0; i < 400 && x.ed.ScrollY() > 0; i++ {
		y := x.ed.ScrollY()
		x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: -step}})
		x.frame()
		if got := x.ed.ScrollY(); got != max(0, y-float64(step)) {
			t.Fatalf("back, step %d: scrolled from %v to %v, want %v", i, y, got, max(0, y-float64(step)))
		}
	}
	if x.ed.ScrollY() != 0 {
		t.Fatalf("the wheel did not get back to the top: %v", x.ed.ScrollY())
	}
}

// A view resting inside a box that closes comes to rest on a row; one
// resting inside the box under the last line stays within the text.
func TestBoxClosesUnderTheView(t *testing.T) {
	x := newHarness(t, strings.TrimSuffix(numbered(60), "\n"))
	H := x.ed.viewH()
	setBoxes(x, nil, testBox{"b", 59, 2 * H})
	x.frame()
	x.ed.Event(x.host, port.ScrollEvent{Delta: port.Point{Y: 1e6}})
	x.frame()
	// all the way down: the box's last row's worth is at the top
	if top := x.ed.lineTop(59); top > -H {
		t.Fatalf("scrolled to the end, the box's line is at y %v: the box (%v px) cannot be read to its end", top, 2*H)
	}
	setBoxes(x, nil)
	x.frame()
	x.frame()
	if got := x.ed.lineTop(59); got != 0 {
		t.Fatalf("after the box closed the last line is at y %v, want 0 (the end of the text at the top)", got)
	}
	if x.ed.treeErr != nil || x.ed.unsettled != 0 {
		t.Fatalf("tree error %v, %d unsettled frames", x.ed.treeErr, x.ed.unsettled)
	}
}

// RevealBox brings a box under the last line in view into view, and keeps
// its line in view above it.
func TestRevealBox(t *testing.T) {
	x := newHarness(t, numbered(100))
	H := x.ed.viewH()
	const line = 19 // the last row in view
	setBoxes(x, nil, testBox{"c", line, 105})
	x.ed.RevealBox("c")
	x.frame()
	x.frame()
	r, ok := x.ed.BoxRect("c")
	if !ok || r.Max.Y > H || r.Min.Y < 0 {
		t.Fatalf("the box is at %v (in view: %v), the view is %v tall", r, ok, H)
	}
	if top := x.ed.lineTop(line); top < 0 || top+x.ed.lineH != r.Min.Y {
		t.Fatalf("the box's line is at y %v, the box at %v", top, r.Min.Y)
	}
	// a box in view is not scrolled to
	y := x.ed.ScrollY()
	x.ed.RevealBox("c")
	x.frame()
	if x.ed.ScrollY() != y {
		t.Fatalf("revealing a box in view scrolled from %v to %v", y, x.ed.ScrollY())
	}
}

// ---------------------------------------------------------------- Flow

func flowRows(t *testing.T, text string, width float32) (*Flow, []string, float32) {
	t.Helper()
	f := NewFlow(port.FontSpec{Family: "Mono", Size: 14}, DefaultTheme(true))
	t.Cleanup(f.Close)
	f.SetText(text)
	h := f.Height(fakeShaper{W: testCW}, 2, width)
	return f, f.Rows(), h
}

// cells is the width of s in the fake shaper's cells.
func cells(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r >= 0x1100 {
			n++
		}
	}
	return n
}

// The text of a box wraps at the box's width, in every script: words at
// blanks, wide characters without blanks between two of them, and text
// with right-to-left script row by row. No row is wider than the box; the
// rows together are the text; the height is the rows.
func TestFlowWrapsEveryScript(t *testing.T) {
	const width = 30 * testCW
	for name, text := range map[string]string{
		"words":   "the quick brown fox jumps over the lazy dog and then does it again for good measure",
		"cjk":     strings.Repeat("日本語のテキストは空白なし", 4),
		"rtl":     "שלום עולם זהו טקסט ארוך מספיק כדי שיתפצל לשתי שורות לפחות בתוך התיבה הזאת",
		"mixed":   "see שלום עולם and 日本語のテキスト in one comment that is long enough to wrap twice or so",
		"lines":   "first\n\nthird line that is long enough to need a second row of its own here\n\tindented",
		"escaped": `a\u{202e}b\x1b[2J` + strings.Repeat(` \u{200b}`, 12),
	} {
		t.Run(name, func(t *testing.T) {
			_, rows, h := flowRows(t, text, width)
			if len(rows) < 2 {
				t.Fatalf("rows: %q", rows)
			}
			if want := float32(len(rows)) * 21; h != want {
				t.Fatalf("height %v for %d rows, want %v", h, len(rows), want)
			}
			for i, r := range rows {
				if w := cells(strings.TrimRight(r, " \t")); w > 30 {
					t.Errorf("row %d is %d cells wide, the box 30: %q", i, w, r)
				}
				if !utf8.ValidString(r) {
					t.Errorf("row %d is cut inside a character: %q", i, r)
				}
			}
			if got, want := strings.Join(rows, ""), strings.ReplaceAll(text, "\n", ""); got != want {
				t.Fatalf("the rows are not the text:\n got %q\nwant %q", got, want)
			}
		})
	}
}

// A flow paints only the rows in view, with its own colours, and what it
// is given as it is given: escaping is the caller's (internal/display).
func TestFlowPaintsTheRowsInView(t *testing.T) {
	text := strings.TrimSuffix(numbered(40), "\n")
	f, rows, h := flowRows(t, text, 300)
	if len(rows) != 40 || h != 40*21 {
		t.Fatalf("%d rows, %v px", len(rows), h)
	}
	c := &recCanvas{}
	// the flow's top is 210 px above the view's top; the view is 105 px tall
	f.Paint(&nopHost{}, time.Now(), c, fakeShaper{W: testCW}, port.R(10, -210, 310, -210+h), 0, 105)
	if c.depth != 0 {
		t.Fatalf("unbalanced canvas stack: %d", c.depth)
	}
	var got []string // the rows painted, in order
	for _, g := range c.glyphs {
		if strings.HasPrefix(g.text, "line ") && (len(got) == 0 || got[len(got)-1] != g.text) {
			got = append(got, g.text)
		}
	}
	// rows 10 to 14 are in view; the row that starts at the view's bottom
	// edge may be issued too (it is clipped)
	if n := len(got); n < 5 || n > 6 || strings.Join(got[:5], "|") != strings.Join(rows[10:15], "|") || (n == 6 && got[5] != rows[15]) {
		t.Fatalf("painted %q, want the rows in view %q", got, rows[10:15])
	}
	// nothing of it in view: nothing painted
	c = &recCanvas{}
	f.Paint(&nopHost{}, time.Now(), c, fakeShaper{W: testCW}, port.R(10, 500, 310, 500+h), 0, 105)
	if len(c.glyphs) != 0 || len(c.fills) != 0 {
		t.Fatalf("a flow out of view painted %d glyph runs, %d fills", len(c.glyphs), len(c.fills))
	}
	// a new text is a new layout
	f.SetText("one row")
	if h := f.Height(fakeShaper{W: testCW}, 2, 300); h != 21 {
		t.Fatalf("height after SetText %v, want 21", h)
	}
}
