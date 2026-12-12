package view

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// recordingShaper extends scaledShaper by recording every FontSpec passed to
// ShapeLine and returning genuinely proportional advances for non-mono fonts
// so Phase 1B typography, x-height scaling, and >4 KB prose layout tests verify
// real font families, sizes, weights, and proportional measurement.
type recordingShaper struct {
	baseSize float32
	baseW    float32
	seen     map[string][]port.FontSpec
}

func newRecordingShaper(baseSize, baseW float32) *recordingShaper {
	return &recordingShaper{baseSize: baseSize, baseW: baseW, seen: map[string][]port.FontSpec{}}
}

func (s *recordingShaper) scaleOf(f port.FontSpec) float32 {
	if f.Size <= 0 || s.baseSize <= 0 {
		return 1
	}
	return f.Size / s.baseSize
}

func (s *recordingShaper) FontMetrics(f port.FontSpec) port.Metrics {
	k := s.scaleOf(f)
	return port.Metrics{Ascent: 11 * k, Descent: 3 * k}
}

func (s *recordingShaper) ShapeLine(str string, runs []port.FontRun) *port.ShapedLine {
	l := &port.ShapedLine{Text: str}
	var x float32
	base := 0
	for _, r := range runs {
		s.seen[str[base:base+r.Len]] = append(s.seen[str[base:base+r.Len]], r.Font)
		k := s.scaleOf(r.Font)
		m := s.FontMetrics(r.Font)
		l.Metrics.Ascent = max(l.Metrics.Ascent, m.Ascent)
		l.Metrics.Descent = max(l.Metrics.Descent, m.Descent)
		sub := str[base : base+r.Len]
		isMono := strings.Contains(r.Font.Family, "Mono")
		for i, ch := range sub {
			w := s.baseW * k
			if !isMono {
				switch ch {
				case 'i', 'l', '!', '.', ',', ':', ';', '|', ' ':
					w *= 0.55
				case 'm', 'w', 'M', 'W':
					w *= 1.25
				}
			}
			if ch >= 0x1100 {
				w *= 2
			}
			l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(base + i), Len: int32(utf8.RuneLen(ch)), X: x, Adv: w})
			x += w
		}
		base += r.Len
	}
	if len(runs) == 0 {
		l.Metrics = s.FontMetrics(port.FontSpec{Size: s.baseSize})
	}
	l.Width = x
	return l
}

type prose1bRig struct {
	t      testing.TB
	doc    *Document
	ed     *Editor
	host   *nopHost
	shaper *recordingShaper
	size   port.Point
}

func newProse1bRig(t testing.TB, text string, w, h float32) *prose1bRig {
	t.Helper()
	d := NewDocument(text, buffer.Options{})
	d.Path = "doc.md"
	ed := NewEditor(d, port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
	ed.Markdown = true
	ed.Prose = true
	ed.Wrap = true
	ed.focused = true
	return &prose1bRig{
		t:      t,
		doc:    d,
		ed:     ed,
		host:   &nopHost{},
		shaper: newRecordingShaper(14, 8),
		size:   port.Point{X: w, Y: h},
	}
}

type colorGlyph struct {
	text     string
	from, to int
	origin   port.Point
	col      port.Color
}

type colorFill struct {
	r   port.Rect
	col port.Color
}

type colorCanvas struct {
	glyphs []colorGlyph
	fills  []colorFill
}

func (c *colorCanvas) Fill(r port.Rect, col port.Color)  { c.fills = append(c.fills, colorFill{r, col}) }
func (c *colorCanvas) FillPath([]port.Point, port.Color) {}
func (c *colorCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, col port.Color) {
	c.glyphs = append(c.glyphs, colorGlyph{l.Text, from, to, o, col})
}
func (c *colorCanvas) PushClip(port.Rect)        {}
func (c *colorCanvas) PushTransform(port.Affine) {}
func (c *colorCanvas) Pop()                      {}

func (r *prose1bRig) frame() *colorCanvas {
	c := &colorCanvas{}
	r.ed.Frame(r.host, port.FrameInfo{Size: r.size, Scale: 1, Now: time.Unix(1, 0)}, c, r.shaper)
	return c
}

func (r *prose1bRig) settle() *colorCanvas {
	r.frame()
	return r.frame()
}

func (r *prose1bRig) pressKey(k port.Key, mods port.Mods) {
	r.ed.Event(r.host, port.KeyEvent{Key: k, Mods: mods})
}

func (r *prose1bRig) runCmd(name string, args Args) Result {
	res, err := r.ed.Exec(r.host, name, args)
	if err != nil {
		r.t.Fatalf("Exec(%q): %v", name, err)
	}
	return res
}

// ---------------------------------------------------------------- Category 1: Typography, R78 Scaling, Viewport-Width Wrap, >4 KB Prose

func TestProse1BTypographyAndHeadings(t *testing.T) {
	src := strings.Join([]string{
		"# H1 Heading",
		"## H2 Heading",
		"### H3 Heading",
		"#### H4 Heading",
		"##### H5 Heading",
		"###### H6 Heading",
		"Body prose with `inlineCode()` inside.",
		"```go",
		"func main() {}",
		"```",
		"| Col A | Col B |",
		"| --- | --- |",
		"| Val 1 | Val 2 |",
	}, "\n") + "\n"

	rig := newProse1bRig(t, src, 900, 700)
	c := rig.settle()

	baseSize := rig.ed.Font.Size
	// Body & H1-H3 use proportional "Go"; code & tables use "Go Mono" at ~0.92x.
	if got := rig.ed.proseMet[proseBody].font; got.Family != "Go" || got.Size != baseSize {
		t.Fatalf("proseBody font = %+v, want Go @ %.2f", got, baseSize)
	}
	wantHead := []struct {
		slot  proseSlot
		scale float32
	}{
		{proseH1, 1.60},
		{proseH2, 1.35},
		{proseH3, 1.15},
	}
	for _, wh := range wantHead {
		got := rig.ed.proseMet[wh.slot].font
		if got.Family != "Go" || got.Weight != 700 || math.Abs(float64(got.Size-baseSize*wh.scale)) > 0.01 {
			t.Fatalf("slot %d font = %+v, want Go Bold @ %.2f", wh.slot, got, baseSize*wh.scale)
		}
	}
	if got := rig.ed.proseMet[proseCode].font; got.Family != "Go Mono" || math.Abs(float64(got.Size-baseSize*proseCodeScale)) > 0.01 {
		t.Fatalf("proseCode font = %+v, want Go Mono @ %.2f", got, baseSize*proseCodeScale)
	}

	// Verify 3 distinct heading sizes for H1-H3, while H4-H6 stay body-size.
	_, painted := rig.ed.PaintedRows()
	rowH := func(ln int) float32 {
		for _, pl := range painted {
			if pl.Line == ln {
				return pl.RowH
			}
		}
		t.Fatalf("line %d not painted", ln)
		return 0
	}
	h1, h2, h3, h4, h5, h6, body := rowH(0), rowH(1), rowH(2), rowH(3), rowH(4), rowH(5), rowH(6)
	if !(h1 > h2 && h2 > h3 && h3 > body) {
		t.Fatalf("heading row heights not strictly ordered H1>H2>H3>body: %.1f %.1f %.1f %.1f", h1, h2, h3, body)
	}
	if h4 != body || h5 != body || h6 != body {
		t.Fatalf("H4-H6 must share body height %.1f, got %.1f %.1f %.1f", body, h4, h5, h6)
	}

	// H5 and H6 text must be muted (Theme.Secondary), while H4 stays Theme.Text.
	glyphCol := func(needle string) (port.Color, bool) {
		for _, g := range c.glyphs {
			if strings.Contains(g.text[g.from:g.to], needle) {
				return g.col, true
			}
		}
		return 0, false
	}
	if col, ok := glyphCol("H4 Heading"); !ok || col != rig.ed.Theme.Text {
		t.Fatalf("H4 color = %#x (ok=%v), want Theme.Text %#x", col, ok, rig.ed.Theme.Text)
	}
	for _, needle := range []string{"H5 Heading", "H6 Heading"} {
		if col, ok := glyphCol(needle); !ok || col != rig.ed.Theme.Secondary {
			t.Fatalf("%s color = %#x (ok=%v), want Theme.Secondary %#x", needle, col, ok, rig.ed.Theme.Secondary)
		}
	}

	// Inline code on body line uses "Go Mono" at ~0.92x, while surrounding prose uses "Go".
	llBody := rig.ed.layout(6)
	var sawGo, sawMono bool
	for _, cf := range llBody.chunkF {
		if cf.Family == "Go" && math.Abs(float64(cf.Size-baseSize)) < 0.01 {
			sawGo = true
		}
		if cf.Family == "Go Mono" && math.Abs(float64(cf.Size-baseSize*proseCodeScale)) < 0.01 {
			sawMono = true
		}
	}
	if !sawGo || !sawMono {
		t.Fatalf("inline code line chunk fonts = %+v, want both Go and scaled Go Mono", llBody.chunkF)
	}

	// Fence, FenceBody, and all GFM table lines (THead, TDelim, TRow) use proseCode slot.
	for _, ln := range []int{7, 8, 9, 10, 11, 12} {
		if got := rig.ed.lineSlot(ln); got != proseCode {
			t.Fatalf("line %d slot = %d, want proseCode (%d)", ln, got, proseCode)
		}
	}

	// R78 zoom scaling: zooming font to 20 scales H1-H3, body, and code proportionally.
	th := rig.ed.Theme
	th.Code.Size = 20
	rig.ed.SetTheme(th)
	rig.settle()
	if got := rig.ed.proseMet[proseH1].font.Size; math.Abs(float64(got-20*1.60)) > 0.01 {
		t.Fatalf("after zoom to 20, H1 size = %.2f, want %.2f", got, 20*1.60)
	}
	if got := rig.ed.proseMet[proseCode].font.Size; math.Abs(float64(got-20*proseCodeScale)) > 0.01 {
		t.Fatalf("after zoom to 20, proseCode size = %.2f, want %.2f", got, 20*proseCodeScale)
	}
}

func TestProse1BLongLineStaysProportional(t *testing.T) {
	// A >4 KB prose paragraph must keep proportional "Go" font and non-mono estTab.
	longPara := strings.Repeat("illuminate prose typography cleanly ", 150) // ~5.4 KB > longLineBytes
	if len(longPara) <= longLineBytes {
		t.Fatalf("premise: line len %d <= longLineBytes %d", len(longPara), longLineBytes)
	}
	rig := newProse1bRig(t, longPara+"\n", 900, 400)
	rig.settle()

	ll := rig.ed.long[0]
	if ll == nil {
		t.Fatal("premise: expected >4 KB line to use longLayout")
	}
	if ll.t.mono {
		t.Fatal(">4 KB prose line longLayout used mono estTab, want proportional (mono == false)")
	}
	foundGo := false
	for text, fonts := range rig.shaper.seen {
		if strings.Contains(text, "illuminate") {
			for _, f := range fonts {
				if f.Family != "Go" {
					t.Fatalf(">4 KB prose piece shaped with %q, want proportional Go", f.Family)
				}
				foundGo = true
			}
		}
	}
	if !foundGo {
		t.Fatal("did not observe >4 KB prose piece shaped in proportional Go")
	}
}

func TestProse1BViewportWidthWrapNeverClampedTo760(t *testing.T) {
	para := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 35) + "\n"
	rig := newProse1bRig(t, para, 600, 600)
	rig.settle()
	narrowWrapW := rig.ed.wrapW
	_, pNarrow := rig.ed.PaintedRows()
	narrowRows := pNarrow[0].Rows

	rig.size.X = 1400
	rig.settle()
	wideWrapW := rig.ed.wrapW
	_, pWide := rig.ed.PaintedRows()
	wideRows := pWide[0].Rows

	if wideWrapW <= 1100 {
		t.Fatalf("at viewW=1400, wrapW = %.1f (clamped?); want viewport-width wrap > 1100 px", wideWrapW)
	}
	if wideWrapW <= narrowWrapW*2 {
		t.Fatalf("wrapW did not widen across 600->1400: narrow=%.1f wide=%.1f", narrowWrapW, wideWrapW)
	}
	if wideRows >= narrowRows {
		t.Fatalf("rows did not decrease on widening 600->1400: narrow=%d wide=%d", narrowRows, wideRows)
	}
}

// ---------------------------------------------------------------- Category 2: Margins, ProseGutter, Outdent, R84/R87

func TestProse1BMarginsGutterOutdentAndR87Cursor(t *testing.T) {
	src := strings.Join([]string{
		"# Top Heading",
		"Plain paragraph line here.",
		"      - Nested list item indented right",
		"> # Quoted heading stays inside contentLeft",
	}, "\n") + "\n"

	rig := newProse1bRig(t, src, 900, 400)
	rig.ed.OnComment = func(h port.Host, tv TextView, from, to int) {}
	rig.ed.Decor = func(snap *buffer.Snapshot, from, to int) []decor.Span {
		return []decor.Span{{From: 0, To: 5, Bar: rig.ed.Theme.Agent}}
	}
	c := rig.settle()

	gw := rig.ed.gutterW()
	cl := rig.ed.contentLeft()
	if !(cl > gw+16) {
		t.Fatalf("expected breathing left margin: gutterW=%.1f contentLeft=%.1f", gw, cl)
	}
	if !rig.ed.btnOn() || !rig.ed.hasLane() {
		t.Fatalf("ProseGutter broke comment button or scrollbar: btnOn=%v hasLane=%v", rig.ed.btnOn(), rig.ed.hasLane())
	}
	// ProseGutter must suppress line numbers in [0, gw).
	for _, g := range c.glyphs {
		if g.origin.X < gw && g.origin.Y < rig.ed.viewH() {
			txt := strings.TrimSpace(g.text[g.from:g.to])
			if txt == "1" || txt == "2" || txt == "3" || txt == "4" {
				t.Fatalf("ProseGutter painted line number %q at x=%.1f (gw=%.1f)", txt, g.origin.X, gw)
			}
		}
	}
	// Agent change bar still painted in the gutter [0, gw).
	sawBar := false
	for _, f := range c.fills {
		if f.col == rig.ed.Theme.Agent && f.r.Min.X >= 0 && f.r.Max.X <= gw {
			sawBar = true
			break
		}
	}
	if !sawBar {
		t.Fatal("ProseGutter suppressed agent change bar in gutter")
	}

	// Blank left margin left of contentLeft on a plain paragraph returns UnderNothing (arrow per R87).
	paraY := rig.ed.lineTop(1) + rig.ed.lineMetrics(1).rowH/2
	if u := rig.ed.UnderAt(port.Point{X: (gw + cl) / 2, Y: paraY}); u.Kind != UnderNothing {
		t.Fatalf("blank left margin UnderAt = %v, want UnderNothing", u.Kind)
	}
	if u := rig.ed.UnderAt(port.Point{X: cl + 10, Y: paraY}); u.Kind != UnderText {
		t.Fatalf("paragraph text UnderAt = %v, want UnderText", u.Kind)
	}

	// Top-level ATX heading outdents left of contentLeft when wide, keeping all Cluster.X >= 0.
	out0 := rig.ed.lineOutdent(0, nil)
	if out0 <= 0 {
		t.Fatalf("expected top-level H1 '# ' to outdent at viewW=900, got %.1f", out0)
	}
	for _, clu := range rig.ed.layout(0).Clusters {
		if clu.X < 0 {
			t.Fatalf("negative Cluster.X %.2f on outdented heading", clu.X)
		}
	}
	h1Y := rig.ed.lineTop(0) + rig.ed.lineMetrics(0).rowH/2
	// Hovering over the outdented '#' returns UnderText; blank margin left of '#' returns UnderNothing.
	if u := rig.ed.UnderAt(port.Point{X: cl - out0 + 2, Y: h1Y}); u.Kind != UnderText {
		t.Fatalf("outdented '#' UnderAt = %v, want UnderText", u.Kind)
	}
	if cl-out0-gw > 4 {
		if u := rig.ed.UnderAt(port.Point{X: gw + 2, Y: h1Y}); u.Kind != UnderNothing {
			t.Fatalf("margin left of outdented '#' UnderAt = %v, want UnderNothing", u.Kind)
		}
	}
	// Clicking on outdented '#' hits byte 0; clicking at contentLeft hits byte 2 ('T').
	offHash, ok := rig.ed.OffsetAt(port.Point{X: cl - out0 + 1, Y: h1Y})
	if !ok || offHash != 0 {
		t.Fatalf("click on outdented '#' landed at %d (ok=%v), want 0", offHash, ok)
	}
	offT, ok := rig.ed.OffsetAt(port.Point{X: cl + 1, Y: h1Y})
	if !ok || offT != 2 {
		t.Fatalf("click at contentLeft on H1 landed at %d (ok=%v), want 2", offT, ok)
	}
	// SeenAsIs holds for the entire outdented heading line including '# '.
	if !rig.ed.SeenAsIs(0, len("# Top Heading"), true) {
		t.Fatal("SeenAsIs false for visible outdented H1 heading")
	}

	// Nested list & quoted heading never outdent (move rightward from contentLeft).
	if got := rig.ed.lineOutdent(2, nil); got != 0 {
		t.Fatalf("nested list outdent = %.1f, want 0", got)
	}
	if got := rig.ed.lineOutdent(3, nil); got != 0 {
		t.Fatalf("quoted heading outdent = %.1f, want 0", got)
	}

	// On a narrow 400 px split, margins shrink gracefully and wide '### ' falls back inline.
	rigNarrow := newProse1bRig(t, "### Narrow Heading\nBody text\n", 400, 400)
	rigNarrow.settle()
	if got := rigNarrow.ed.lineOutdent(0, nil); got != 0 {
		t.Fatalf("narrow 400px split '### ' outdent = %.1f, want 0 (inline fallback)", got)
	}
	if rigNarrow.ed.contentLeft() <= rigNarrow.ed.gutterW() {
		t.Fatalf("expected graceful non-zero breathing margin at 400px: gw=%.1f cl=%.1f", rigNarrow.ed.gutterW(), rigNarrow.ed.contentLeft())
	}
}

func TestProse1BAimAcrossOutdentMutation(t *testing.T) {
	// R84: an agent removes '# ' from a wrapped heading; Aim must map a click
	// on the heading's word to its new position accurately.
	src := "# " + strings.Repeat("alpha beta ", 20) + "\n"
	rig := newProse1bRig(t, src, 650, 400)
	rig.settle()
	if rig.ed.lineOutdent(0, nil) <= 0 {
		t.Fatal("premise: expected '# ' to outdent at 650px")
	}
	h1Y := rig.ed.lineTop(0) + rig.ed.lineMetrics(0).rowH/2
	// Aim a click on row 0 in the heading text after an agent inserts a paragraph above.
	p := port.Point{X: rig.ed.contentLeft() + 40, Y: h1Y}
	wantOff, ok := rig.ed.OffsetAt(p)
	if !ok {
		t.Fatal("premise: OffsetAt failed")
	}
	if _, err := rig.ed.AgentReplace(0, 0, "inserted line\n"); err != nil {
		t.Fatal(err)
	}
	to, ok := rig.ed.Aim(p)
	if !ok {
		t.Fatal("Aim refused on unchanged outdented heading shifted down by agent")
	}
	gotOff, ok := rig.ed.OffsetAt(to)
	if !ok || gotOff-len("inserted line\n") != wantOff {
		t.Fatalf("Aim landed at %d, want %d (shifted by %d)", gotOff-len("inserted line\n"), wantOff, len("inserted line\n"))
	}
}

// ---------------------------------------------------------------- Category 3: Block Visuals, Fence Highlighting & Gio Run Cap

func TestProse1BBlockVisualsAndRunCap(t *testing.T) {
	wideCode := strings.Repeat("x + 1 + ", 200) // ~600 highlight tokens
	wideTableHead := "|" + strings.Repeat(" c |", 200)
	wideTableDelim := "|" + strings.Repeat("---|", 200)
	wideTableRow := "|" + strings.Repeat(" v |", 200)
	src := strings.Join([]string{
		"> level 1 quote",
		"> > level 2 quote",
		"---",
		"```go",
		"func demo() { return 42 }",
		wideCode,
		"```",
		"| H1 | H2 |",
		"| --- | --- |",
		"| a | b |",
		"",
		wideTableHead,
		wideTableDelim,
		wideTableRow,
	}, "\n") + "\n"

	rig := newProse1bRig(t, src, 900, 900)
	c := rig.settle()

	// 1. Blockquote nesting depth: 1 vertical bar on line 0, 2 vertical bars on line 1, muted text color.
	countBarsOnLine := func(ln int) int {
		y0 := rig.ed.lineTop(ln)
		y1 := y0 + rig.ed.lineMetrics(ln).rowH
		n := 0
		for _, f := range c.fills {
			if f.col == rig.ed.Theme.ControlBorder && f.r.Min.Y >= y0-0.5 && f.r.Max.Y <= y1+0.5 && f.r.Dx() <= 6 && f.r.Dy() >= rig.ed.lineMetrics(ln).rowH-1 {
				n++
			}
		}
		return n
	}
	if b1, b2 := countBarsOnLine(0), countBarsOnLine(1); b1 != 1 || b2 != 2 {
		t.Fatalf("blockquote bars: line0=%d (want 1), line1=%d (want 2)", b1, b2)
	}
	for _, g := range c.glyphs {
		if strings.Contains(g.text[g.from:g.to], "level 1 quote") && g.col != rig.ed.Theme.Secondary {
			t.Fatalf("blockquote text color = %#x, want muted Theme.Secondary %#x", g.col, rig.ed.Theme.Secondary)
		}
	}

	// 2. Thematic break ('---' on line 2): dimmed '---' visible + horizontal hairline rule drawn.
	hrY0 := rig.ed.lineTop(2)
	hrY1 := hrY0 + rig.ed.lineMetrics(2).rowH
	sawHR := false
	for _, f := range c.fills {
		if f.col == rig.ed.Theme.ControlBorder && f.r.Min.Y >= hrY0 && f.r.Max.Y <= hrY1 && f.r.Dx() > 100 && f.r.Dy() <= 2 {
			sawHR = true
			break
		}
	}
	if !sawHR {
		t.Fatal("thematic break '---' did not draw a horizontal hairline rule")
	}
	sawDashes := false
	for _, g := range c.glyphs {
		if g.text[g.from:g.to] == "---" && g.col == rig.ed.Theme.Style(StyleMarkup) {
			sawDashes = true
			break
		}
	}
	if !sawDashes {
		t.Fatal("thematic break '---' raw bytes were not drawn dimmed")
	}

	// 3. Fenced code block: tinted Panel card, quiet "go" language badge, and HighlightLine runs on FenceBody.
	fenceY0 := rig.ed.lineTop(3)
	fenceY1 := fenceY0 + rig.ed.lineMetrics(3).rowH
	sawPanel, sawBadge := false, false
	for _, f := range c.fills {
		if f.col == rig.ed.Theme.Panel && f.r.Min.Y >= fenceY0-0.5 && f.r.Max.Y <= fenceY1+0.5 && f.r.Dx() > 100 {
			sawPanel = true
		}
	}
	for _, g := range c.glyphs {
		if g.text[g.from:g.to] == "go" && g.origin.X > rig.ed.contentLeft()+200 {
			sawBadge = true
		}
	}
	if !sawPanel {
		t.Fatal("fenced code block did not paint Panel card surface")
	}
	if !sawBadge {
		t.Fatal("opening code fence did not paint quiet 'go' language badge")
	}

	llCode := rig.ed.layout(4)
	sawKW, sawNum := false, false
	for _, run := range llCode.Runs {
		if run.Style == StyleKeyword {
			sawKW = true
		}
		if run.Style == StyleNumber {
			sawNum = true
		}
	}
	if !sawKW || !sawNum {
		t.Fatalf("FenceBody heuristic HighlightLine missing keyword/number styles: kw=%v num=%v runs=%+v", sawKW, sawNum, llCode.Runs)
	}

	// 4. Gio pathCache budget cap: <= 128 runs/line on wide FenceBody and 200-col GFM table.
	if n := len(rig.ed.layout(5).Runs); n > maxProseRuns {
		t.Fatalf("wide FenceBody produced %d runs, exceeds cap %d", n, maxProseRuns)
	}
	for _, ln := range []int{11, 13} {
		if n := len(rig.ed.layout(ln).Runs); n > maxProseRuns {
			t.Fatalf("200-col table line %d produced %d runs, exceeds cap %d", ln, n, maxProseRuns)
		}
	}

	// 5. GFM table header bottom rule drawn under THead (line 7).
	thY0 := rig.ed.lineTop(7)
	thY1 := thY0 + rig.ed.lineMetrics(7).rowH
	sawHeadRule := false
	for _, f := range c.fills {
		if f.col == rig.ed.Theme.ControlBorder && f.r.Min.Y >= thY1-3 && f.r.Max.Y <= thY1+1 && f.r.Dx() > 100 && f.r.Dy() <= 2 {
			sawHeadRule = true
			break
		}
	}
	if !sawHeadRule {
		t.Fatal("GFM THead did not paint bottom header rule")
	}
}

// ---------------------------------------------------------------- Category 4: Smart Prose Editing

func TestProse1BNoAutoBracketsInProseButYesInFence(t *testing.T) {
	// Enter inside '- [| ]' must NOT split into 3 lines with extra indent.
	rig := newProse1bRig(t, "- [ ] task\n", 800, 400)
	rig.settle()
	rig.ed.SelectRange(rig.host, 3, 3) // between '[' and ' ]'
	rig.pressKey(port.KeyEnter, 0)
	if got := rig.ed.Text(); got != "- [\n ] task\n" {
		t.Fatalf("Enter inside '- [| ]' = %q, want %q (must not auto-bracket-split)", got, "- [\n ] task\n")
	}

	// Enter after '(' in prose must NOT insert 4-space ICode indent.
	rig2 := newProse1bRig(t, "See note (\n", 800, 400)
	rig2.settle()
	rig2.ed.SelectRange(rig2.host, len("See note ("), len("See note ("))
	rig2.pressKey(port.KeyEnter, 0)
	if got := rig2.ed.Text(); got != "See note (\n\n" {
		t.Fatalf("Enter after '(' in prose = %q, want %q (no indent)", got, "See note (\n\n")
	}

	// Inside a code fence, code auto-brackets still work!
	rig3 := newProse1bRig(t, "```go\nfunc f() {}\n```\n", 800, 400)
	rig3.settle()
	pos := strings.Index(rig3.ed.Text(), "{}") + 1
	rig3.ed.SelectRange(rig3.host, pos, pos)
	rig3.pressKey(port.KeyEnter, 0)
	if !strings.Contains(rig3.ed.Text(), "{\n\t\n}") && !strings.Contains(rig3.ed.Text(), "{\n  \n}") && !strings.Contains(rig3.ed.Text(), "{\n    \n}") {
		t.Fatalf("Enter inside '{}' in FenceBody lost code auto-brackets: %q", rig3.ed.Text())
	}
}

func TestProse1BSmartEnterBackspaceAutoLeaveAndShiftEnter(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"dash", "- hello", "- hello\n- "},
		{"star", "* hello", "* hello\n* "},
		{"plus", "+ hello", "+ hello\n+ "},
		{"ordered", "1. first", "1. first\n2. "},
		{"ordered9", "9) ninth", "9) ninth\n10) "},
		{"task-open", "- [ ] todo", "- [ ] todo\n- [ ] "},
		{"task-checked-x", "- [x] done", "- [x] done\n- [ ] "},
		{"task-checked-X", "- [X] done", "- [X] done\n- [ ] "},
		{"quote", "> quoted", "> quoted\n> "},
		{"nested-quote", "> > deep", "> > deep\n> > "},
		{"quote-task", "> - [x] task", "> - [x] task\n> - [ ] "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newProse1bRig(t, tc.in, 800, 400)
			rig.settle()
			rig.ed.SelectRange(rig.host, len(tc.in), len(tc.in))
			rig.pressKey(port.KeyEnter, 0)
			if got := rig.ed.Text(); got != tc.want {
				t.Fatalf("Enter on %q = %q, want %q", tc.in, got, tc.want)
			}

			// Backspace at end of empty auto-inserted prefix removes it in one press.
			rig.pressKey(port.KeyBackspace, 0)
			if got := rig.ed.Text(); got != tc.in+"\n" {
				t.Fatalf("one Backspace after auto-prefix = %q, want %q", got, tc.in+"\n")
			}
		})
	}

	// Enter on empty prefix clears top-level prefix, and outdents nested prefixes.
	t.Run("empty-prefix-clear-and-outdent", func(t *testing.T) {
		rig := newProse1bRig(t, "- item", 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len("- item"), len("- item"))
		rig.pressKey(port.KeyEnter, 0) // "- item\n- "
		rig.pressKey(port.KeyEnter, 0) // clears "- " -> "- item\n"
		if got := rig.ed.Text(); got != "- item\n" {
			t.Fatalf("second Enter on empty '- ' = %q, want %q", got, "- item\n")
		}

		rigQ := newProse1bRig(t, "> > deep", 800, 400)
		rigQ.settle()
		rigQ.ed.SelectRange(rigQ.host, len("> > deep"), len("> > deep"))
		rigQ.pressKey(port.KeyEnter, 0) // "> > deep\n> > "
		rigQ.pressKey(port.KeyEnter, 0) // outdents to "> > deep\n> "
		if got := rigQ.ed.Text(); got != "> > deep\n> " {
			t.Fatalf("second Enter on empty '> > ' = %q, want %q", got, "> > deep\n> ")
		}
		rigQ.pressKey(port.KeyEnter, 0) // clears to "> > deep\n"
		if got := rigQ.ed.Text(); got != "> > deep\n" {
			t.Fatalf("third Enter on empty '> ' = %q, want %q", got, "> > deep\n")
		}
	})

	// Leaving an untouched auto-inserted prefix strips it cleanly (R87 autoLine rule).
	t.Run("autoLeave-strips-untouched-prefix", func(t *testing.T) {
		rig := newProse1bRig(t, "- first\n", 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len("- first"), len("- first"))
		rig.pressKey(port.KeyEnter, 0) // "- first\n- \n"
		if got := rig.ed.Text(); got != "- first\n- \n" {
			t.Fatalf("setup: after Enter = %q", got)
		}
		rig.pressKey(port.KeyUp, 0) // leave line without typing
		if got := rig.ed.Text(); got != "- first\n\n" {
			t.Fatalf("after leaving untouched '- ' line = %q, want %q", got, "- first\n\n")
		}
	})

	// Shift+Enter inserts a plain newline (no list continuation).
	t.Run("shift-enter-plain-newline", func(t *testing.T) {
		rig := newProse1bRig(t, "- item", 800, 400)
		rig.settle()
		rig.ed.SelectRange(rig.host, len("- item"), len("- item"))
		rig.pressKey(port.KeyEnter, port.ModShift)
		if got := rig.ed.Text(); got != "- item\n" {
			t.Fatalf("Shift+Enter on '- item' = %q, want %q", got, "- item\n")
		}
	})
}

func TestProse1BSpaceIndentNotTabsEvenWithGoFence(t *testing.T) {
	// A .md file containing a tab-indented Go code fence makes detectIndent
	// return "\t". Tab / indent in Markdown prose outside FenceBody/ICode MUST
	// insert spaces, never '\t'.
	src := strings.Join([]string{
		"```go",
		"func a() {",
		"\tx := 1",
		"\ty := 2",
		"\tz := x + y",
		"\t_ = z",
		"}",
		"```",
		"",
		"- list item",
	}, "\n") + "\n"

	rig := newProse1bRig(t, src, 800, 400)
	rig.settle()
	if rig.ed.unit() != "\t" {
		t.Fatalf("premise: expected detectIndent to return '\\t' from Go fence, got %q", rig.ed.unit())
	}
	listOff := strings.Index(src, "- list item")
	rig.ed.SelectRange(rig.host, listOff, listOff)
	rig.pressKey(port.KeyTab, 0)
	lines := strings.Split(rig.ed.Text(), "\n")
	if lines[9] != "  - list item" {
		t.Fatalf("Tab on prose list line = %q, want %q (spaces, never tab)", lines[9], "  - list item")
	}

	// Inside FenceBody, Tab still respects the Go fence's '\t'.
	codeOff := strings.Index(rig.ed.Text(), "\tx := 1")
	rig.ed.SelectRange(rig.host, codeOff, codeOff)
	rig.pressKey(port.KeyTab, 0)
	lines = strings.Split(rig.ed.Text(), "\n")
	if !strings.HasPrefix(lines[2], "\t\tx := 1") {
		t.Fatalf("Tab inside Go FenceBody = %q, want leading tabs preserved", lines[2])
	}
}

func TestProse1BMotionLineStartSymmetric(t *testing.T) {
	src := "  - Hello world\n# Heading text\n"
	rig := newProse1bRig(t, src, 800, 400)
	rig.settle()

	for _, tc := range []struct {
		name     string
		line     int
		content  int
		startCol int
	}{
		{"list", 0, 4, 12},
		{"heading", 1, 2, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ls := rig.ed.text.LineStart(tc.line)
			// cursor.lineStart: startCol -> content -> 0 -> content
			rig.ed.SelectRange(rig.host, ls+tc.startCol, ls+tc.startCol)
			rig.runCmd("cursor.lineStart", Args{})
			c1 := rig.ed.Selections().Main().Head - ls
			rig.runCmd("cursor.lineStart", Args{})
			c2 := rig.ed.Selections().Main().Head - ls
			rig.runCmd("cursor.lineStart", Args{})
			c3 := rig.ed.Selections().Main().Head - ls

			// select.lineStart: must land on the exact same stops!
			rig.ed.SelectRange(rig.host, ls+tc.startCol, ls+tc.startCol)
			rig.runCmd("select.lineStart", Args{})
			s1 := rig.ed.Selections().Main().Head - ls
			rig.runCmd("select.lineStart", Args{})
			s2 := rig.ed.Selections().Main().Head - ls
			rig.runCmd("select.lineStart", Args{})
			s3 := rig.ed.Selections().Main().Head - ls

			if c1 != tc.content || c2 != 0 || c3 != tc.content {
				t.Fatalf("cursor.lineStart stops = (%d,%d,%d), want (%d,0,%d)", c1, c2, c3, tc.content, tc.content)
			}
			if s1 != c1 || s2 != c2 || s3 != c3 {
				t.Fatalf("select.lineStart (%d,%d,%d) != cursor.lineStart (%d,%d,%d)", s1, s2, s3, c1, c2, c3)
			}
		})
	}
}

func TestProse1BExcerptsNeverEnableProse(t *testing.T) {
	// Guard: view.List excerpts must keep ed.Prose == false even on .md files.
	srcText := "# Heading\n\nSome prose\n"
	d := NewDocument(srcText, buffer.Options{})
	d.Path = "notes.md"
	it, _ := excerptOf(t, 1, d, 0, len(srcText))
	lst := NewList(&listSrc{snap: &listSnap{items: []Item{it}}}, port.FontSpec{Family: "Go Mono", Size: 13})
	lst.Frame(&nopHost{}, port.FrameInfo{Size: port.Point{X: 800, Y: 400}, Scale: 1, Now: time.Unix(1, 0)}, &colorCanvas{}, newRecordingShaper(13, 8))
	if len(lst.eds) == 0 {
		t.Fatal("premise: List did not create item editor for notes.md")
	}
	for id, le := range lst.eds {
		if !le.ed.Markdown {
			t.Fatalf("premise: List item %v should have Markdown = true (R83)", id)
		}
		if le.ed.Prose || le.ed.proseOn() {
			t.Fatalf("view.List excerpt item %v enabled Prose Mode (Prose=%v proseOn=%v)", id, le.ed.Prose, le.ed.proseOn())
		}
	}
	_ = fmt.Sprintf("verified %d list item(s)", len(lst.eds))
}
