package view

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// The four colours a host may set apart (Theme.Caret, Tints.ListRow,
// FindTick, Thumb): never filled; unset, each is read at paint as its
// source (CaretColor, ...); set, only its own uses change.

// apartPairs are the four as painted (their methods), each beside its source.
func apartPairs(th Theme) [][3]any {
	return [][3]any{
		{"Caret/You", th.CaretColor(), th.You}, {"ListRow/Selection", th.ListRowColor(), th.Tints.Selection},
		{"FindTick/FindCurrent", th.FindTickColor(), th.Tints.FindCurrent}, {"Thumb/Pill", th.ThumbColor(), th.Tints.Pill},
	}
}

// Never filled; read at paint, each is its source as the theme holds it
// then, however the look was built.
func TestZZFourColoursFallBackToTheSourceAtPaint(t *testing.T) {
	const red, green, blue, grey = port.Color(0xFF0000FF), port.Color(0x00FF00FF), port.Color(0x0000FFFF), port.Color(0x808080FF)
	for _, light := range []bool{false, true} {
		def := DefaultTheme(!light)
		changed := def // built on DefaultTheme (resolved), the sources changed after
		changed.You, changed.Tints.Selection, changed.Tints.FindCurrent, changed.Tints.Pill = red, green, blue, grey
		for i, th := range []Theme{def, (Theme{Light: light}).Resolve(), (Theme{Light: light}).Resolve().Resolve(), changed, changed.Resolve(),
			Theme{Light: light, You: red, Tints: Tints{Selection: green, FindCurrent: blue, Pill: grey}}.Resolve()} {
			if th.Caret != 0 || th.Tints.ListRow != 0 || th.Tints.FindTick != 0 || th.Tints.Thumb != 0 {
				t.Errorf("light=%v look %d: a field was filled", light, i)
			}
			for _, p := range apartPairs(th) {
				if p[1] != p[2] || p[1] == port.Color(0) {
					t.Errorf("light=%v look %d: %s: %08x, want its source %08x", light, i, p[0], p[1], p[2])
				}
			}
		}
		if r := changed.Resolve(); r.CaretColor() != red || r.ListRowColor() != green || r.FindTickColor() != blue || r.ThumbColor() != grey {
			t.Errorf("light=%v: DefaultTheme then changed: %v", light, apartPairs(r))
		}
		// You alone: Selection is a share of it, and so is the list row
		y := Theme{Light: light, You: red}.Resolve()
		if y.ListRowColor() != y.Tints.Selection || y.ListRowColor() == def.Tints.Selection || y.CaretColor() != red {
			t.Errorf("light=%v: You alone: %v", light, apartPairs(y))
		}
		// set: kept, sources alone; with alpha, as given; resolving twice
		s := Theme{Light: light, Caret: 0x11223380, Tints: Tints{ListRow: green, FindTick: blue, Thumb: 0x44556680}}.Resolve()
		if s.CaretColor() != 0x11223380 || s.ListRowColor() != green || s.FindTickColor() != blue || s.ThumbColor() != 0x44556680 {
			t.Errorf("light=%v: set fields not kept: %v", light, apartPairs(s))
		}
		if s.You != def.You || s.Tints.Selection != def.Tints.Selection || s.Tints.FindCurrent != def.Tints.FindCurrent || s.Tints.Pill != def.Tints.Pill {
			t.Errorf("light=%v: setting the four moved a source", light)
		}
		if s.Resolve() != s || y.Resolve() != y || changed.Resolve().Resolve() != changed.Resolve() {
			t.Errorf("light=%v: resolving twice changed a theme", light)
		}
		// Check: the two new pairs only for a field set
		bad := Theme{Light: light, Caret: def.Canvas, Tints: Tints{ListRow: def.Text}}.Check()
		var got []string
		for _, i := range bad {
			got = append(got, i.Pair)
		}
		for _, want := range []string{"caret on canvas", "text on list row"} {
			if !strings.Contains(strings.Join(got, "|"), want) {
				t.Errorf("light=%v: %q not reported: %v", light, want, got)
			}
		}
	}
}

// With none of the four set, Check says exactly what editor's said for the
// same looks (testdata/zz_four_colours_check_editor.txt: written by this
// list's Check on editor 938152dac).
func TestZZFourColoursCheckAsOnEditor(t *testing.T) {
	d := DefaultTheme(true)
	d.You = 0x202020FF
	looks := []Theme{{}, {Light: true}, {Canvas: 0x202020FF, Text: 0x303030FF}, {You: 0x303030FF},
		{Light: true, Tints: Tints{Selection: 0x1E1F21FF}}, d}
	b, err := os.ReadFile("testdata/zz_four_colours_check_editor.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != len(looks) {
		t.Fatalf("%d lines for %d looks", len(lines), len(looks))
	}
	for i, l := range looks {
		var s []string
		for _, is := range l.Check() {
			s = append(s, is.String())
		}
		if got := fmt.Sprintf("%d %q", i, strings.Join(s, " | ")); got != lines[i] {
			t.Errorf("look %d: Check is\n%s\non editor\n%s", i, got, lines[i])
		}
	}
}

// The scan of literals_test.go finds a direct read of the four, and leaves
// a package's Caret, a ScrollLayout's Thumb and the methods (*Theme's in
// theme.go only) alone, whatever the variable is called.
func TestZZFourColoursScanFindsDirectReads(t *testing.T) {
	const src = `package p

import "example.com/selection"

func (l *Theme) CaretColor() Color { return or(l.Caret, l.You) }

func paint(th *Theme, ti Tints, g ScrollLayout) {
	_ = th.Caret
	_ = ti.Thumb
	_ = th.Tints.ListRow
	_ = th.Tints.FindTick
	_ = selection.Caret(0)
	_ = th.CaretColor()
	_ = g.Thumb
	if l := LayoutScroll(); l.Thumb {
		l := th.Tints
		_ = l.Thumb
	}
	var v view.ScrollLayout
	_ = v.Thumb
}
`
	for _, c := range []struct{ name, want string }{
		{themeFile, "line 8: th.Caret, line 9: ti.Thumb, line 10: th.Tints.ListRow, line 11: th.Tints.FindTick, line 17: l.Thumb"},
		{"ui/x.go", "line 5: l.Caret, line 8: th.Caret, line 9: ti.Thumb, line 10: th.Tints.ListRow, line 11: th.Tints.FindTick, line 17: l.Thumb"},
	} {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "p.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(apartReads(fset, f, c.name), ", "); got != c.want {
			t.Errorf("%s: found %q, want %q", c.name, got, c.want)
		}
	}
}

// laneFills are the fills painted in the lane (the right Space.Lane px).
func laneFills(c *recCanvas, th *Theme) map[port.Color]int {
	m := map[port.Color]int{}
	for _, f := range c.fills {
		if f.r.Min.X >= testW-th.Space.Lane {
			m[f.c]++
		}
	}
	return m
}

// caretFills counts the fills 1.5 px wide left of the lane: carets.
func caretFills(c *recCanvas, th *Theme, col port.Color) int {
	n := 0
	for _, f := range c.fills {
		if f.c == col && f.r.Dx() == 1.5 && f.r.Max.X < testW-th.Space.Lane {
			n++
		}
	}
	return n
}

// Caret: the caret and its tick; the selection, and every other use of You,
// stay. Then a look with it unset: back to You on the next frame.
func TestZZFourColoursCaretAlone(t *testing.T) {
	r := newGripRig(t, 400)
	const caret = port.Color(0xCC3300FF)
	th := Theme{SolidCaret: true, Caret: caret, Code: r.ed.Font}
	r.ed.SetTheme(th)
	r.ed.SelectRange(r.h, 10, 14) // a selection, caret at its head
	r.frame()
	res := r.ed.Theme
	if caretFills(r.c, &res, caret) != 1 || caretFills(r.c, &res, res.You) != 0 {
		t.Fatalf("caret fills: %d of Caret, %d of You", caretFills(r.c, &res, caret), caretFills(r.c, &res, res.You))
	}
	if lane := laneFills(r.c, &res); lane[caret] == 0 || lane[res.You] != 0 {
		t.Errorf("the caret's tick is not Caret: lane %v", lane)
	}
	sel := false
	for _, f := range r.c.fills {
		sel = sel || f.c == res.Tints.Selection
	}
	if !sel || res.Tints.Selection != DefaultTheme(true).Tints.Selection {
		t.Error("the selection is no longer Tints.Selection")
	}
	th.Caret = 0
	r.ed.SetTheme(th)
	r.frame()
	res = r.ed.Theme
	if caretFills(r.c, &res, res.You) != 1 || laneFills(r.c, &res)[caret] != 0 {
		t.Error("unset again, the caret is not You on the next frame")
	}
}

// FindTick: a find span's tick, kept between frames by the lane's cache
// (LaneKey unchanged), follows a new look on the next frame; the match's
// own background stays FindCurrent.
func TestZZFourColoursFindTickFollowsANewLook(t *testing.T) {
	r := newGripRig(t, 1000)
	r.ed.LaneKey = func() any { return 1 } // nothing moves the cache but the theme
	find := func(snap *buffer.Snapshot) []decor.Span {
		at := snap.Text().LineStart(600)
		return []decor.Span{{From: at, To: at + 4, Bg: r.ed.Theme.Tints.FindCurrent, Tick: decor.TickFind}}
	}
	r.ed.LaneSpans = find
	r.ed.Decor = func(snap *buffer.Snapshot, _, _ int) []decor.Span { return find(snap) }
	r.ed.SelectRange(r.h, r.ed.Doc.Buf.Snapshot().Text().LineStart(600), r.ed.Doc.Buf.Snapshot().Text().LineStart(600)) // the match in view
	r.frame()
	def := r.ed.Theme
	if laneFills(r.c, &def)[def.Tints.FindCurrent] == 0 {
		t.Fatalf("premise: no find tick of FindCurrent: lane %v", laneFills(r.c, &def))
	}
	const tick = port.Color(0x0055AAFF)
	r.ed.SetTheme(Theme{Tints: Tints{FindTick: tick}, Code: r.ed.Font})
	r.frame()
	res := r.ed.Theme
	lane := laneFills(r.c, &res)
	if lane[tick] == 0 {
		t.Fatalf("FindTick set: no tick of it on the next frame: lane %v", lane)
	}
	bg := false
	for _, f := range r.c.fills {
		bg = bg || f.c == res.Tints.FindCurrent && f.r.Max.X < testW-res.Space.Lane
	}
	if !bg {
		t.Error("the match's background is no longer FindCurrent")
	}
	// light, unset: the light look's FindCurrent
	r.ed.SetTheme(Theme{Light: true, Code: r.ed.Font})
	r.frame()
	res = r.ed.Theme
	if lane := laneFills(r.c, &res); lane[res.Tints.FindCurrent] == 0 || lane[tick] != 0 {
		t.Errorf("light, unset: lane %v, want light FindCurrent %08x", lane, res.Tints.FindCurrent)
	}
}

// Thumb: the idle thumb, painted as given (alpha too); the active thumb
// stays ThumbActive; the Markdown badge stays Pill.
func TestZZFourColoursThumbAlone(t *testing.T) {
	r := newGripRig(t, 400)
	const thumb = port.Color(0x44556680)
	r.ed.SetTheme(Theme{Tints: Tints{Thumb: thumb}, Code: r.ed.Font})
	r.frame()
	res := r.ed.Theme
	if lane := laneFills(r.c, &res); lane[thumb] == 0 || lane[res.Tints.Pill] != 0 {
		t.Fatalf("idle thumb: lane %v, want %08x and no Pill", lane, thumb)
	}
	r.drag(port.Point{X: laneX, Y: 40}) // the pointer near the lane: active
	r.press(port.Point{X: testW - 3, Y: 40}, 0)
	if lane := laneFills(r.c, &res); lane[res.Tints.ThumbActive] == 0 || lane[thumb] != 0 {
		t.Errorf("active thumb: lane %v, want ThumbActive %08x", lane, res.Tints.ThumbActive)
	}
	r.release(port.Point{X: testW - 3, Y: 40})

	b := newProse1bRig(t, "```go\nx := 1\n```\n", 800, 400)
	b.ed.SetTheme(Theme{Tints: Tints{Thumb: thumb}, Code: b.ed.Font})
	if got, ok := b.badgeAt(); !ok || got != "go" {
		t.Errorf("the badge is not Pill with Thumb set: %q %v", got, ok)
	}
}

// The case the first build got wrong: a look built on DefaultTheme, You
// changed after, handed over: the caret and its tick are the new You.
// Then light, dark and light again, nothing set: each look's You.
func TestZZFourColoursCaretFollowsAChangedYou(t *testing.T) {
	r := newGripRig(t, 400)
	l := DefaultTheme(true)
	l.SolidCaret, l.Code, l.You = true, r.ed.Font, 0xCC3300FF
	for i, th := range []Theme{l, {Light: true, SolidCaret: true, Code: r.ed.Font}, {SolidCaret: true, Code: r.ed.Font}, {Light: true, SolidCaret: true, Code: r.ed.Font}} {
		r.ed.SetTheme(th)
		r.frame()
		res := r.ed.Theme
		if caretFills(r.c, &res, res.You) != 1 || laneFills(r.c, &res)[res.You] == 0 {
			t.Errorf("look %d: caret and its tick are not You %08x", i, uint32(res.You))
		}
	}
	if DefaultTheme(false).You == DefaultTheme(true).You {
		t.Fatal("premise: the light and dark You differ")
	}
}
