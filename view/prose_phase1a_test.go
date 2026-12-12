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
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
	"github.com/somefunprojects/kaagaz/view/mdstyle"
)

// scaledShaper scales glyph advance and font metrics with FontSpec.Size so
// Prose Mode tests exercise genuine per-line variable heights, ascents,
// descents, and wrapping across H1-H3 and body text.
type scaledShaper struct{ baseSize, baseW float32 }

func (s scaledShaper) scaleOf(f port.FontSpec) float32 {
	if f.Size <= 0 || s.baseSize <= 0 {
		return 1
	}
	return f.Size / s.baseSize
}

func (s scaledShaper) FontMetrics(f port.FontSpec) port.Metrics {
	k := s.scaleOf(f)
	return port.Metrics{Ascent: 11 * k, Descent: 3 * k}
}

func (s scaledShaper) ShapeLine(str string, runs []port.FontRun) *port.ShapedLine {
	l := &port.ShapedLine{Text: str}
	var x float32
	base := 0
	for _, r := range runs {
		k := s.scaleOf(r.Font)
		m := s.FontMetrics(r.Font)
		l.Metrics.Ascent = max(l.Metrics.Ascent, m.Ascent)
		l.Metrics.Descent = max(l.Metrics.Descent, m.Descent)
		sub := str[base : base+r.Len]
		for i, ch := range sub {
			w := s.baseW * k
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

type proseHarness struct {
	t      testing.TB
	doc    *Document
	ed     *Editor
	host   *nopHost
	shaper scaledShaper
	size   port.Point
}

func newProseHarness(t testing.TB, text string, w, h float32) *proseHarness {
	t.Helper()
	d := NewDocument(text, buffer.Options{})
	d.Path = "doc.md"
	ed := NewEditor(d, port.FontSpec{Family: "Go Mono", Size: 14})
	ed.Markdown = true
	ed.Prose = true
	ed.Wrap = true
	ed.focused = true
	p := &proseHarness{
		t:      t,
		doc:    d,
		ed:     ed,
		host:   &nopHost{},
		shaper: scaledShaper{baseSize: 14, baseW: 8},
		size:   port.Point{X: w, Y: h},
	}
	p.frame()
	return p
}

func (p *proseHarness) frame() *recCanvas {
	c := &recCanvas{}
	p.ed.Frame(p.host, port.FrameInfo{Now: time.Now(), Size: p.size, Scale: 2}, c, p.shaper)
	return c
}

func (p *proseHarness) agentEdit(start, end int, text string) {
	p.t.Helper()
	snap := p.doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: start, End: end, Text: text})
	if err != nil {
		p.t.Fatalf("change.New: %v", err)
	}
	if _, err := p.doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		p.t.Fatalf("Apply: %v", err)
	}
}

func TestProseVariableHeightsAndWrappedHeadings(t *testing.T) {
	src := strings.Join([]string{
		"# H1 " + strings.Repeat("heading ", 10),
		"## H2 Title",
		"### H3 Subtitle",
		"#### H4 Same As Body",
		"Body paragraph text.",
		"```go",
		"code()",
		"```",
	}, "\n") + "\n"
	p := newProseHarness(t, src, 420, 500)
	if p.ed.unsettled != 0 {
		t.Fatalf("unsettled=%d, want 0", p.ed.unsettled)
	}

	hs := p.ed.heights()
	hBody := hs.RowHeight(4)
	h1 := hs.RowHeight(0)
	h2 := hs.RowHeight(1)
	h3 := hs.RowHeight(2)
	h4 := hs.RowHeight(3)
	hCode := hs.RowHeight(6)
	if !(h1 > h2 && h2 > h3 && h3 > hBody) {
		t.Fatalf("expected H1 > H2 > H3 > body heights, got H1=%v H2=%v H3=%v body=%v", h1, h2, h3, hBody)
	}
	if h4 != hBody || hCode != hBody {
		t.Fatalf("expected H4 (%v) and code (%v) == body (%v)", h4, hCode, hBody)
	}
	if rows := hs.Rows(0); rows < 2 {
		t.Fatalf("expected H1 to wrap onto >= 2 rows at 420 px, got %d", rows)
	}

	// Verify PaintedLine records per-line RowH, TextTop, TextBot.
	_, lines := p.ed.PaintedRows()
	if len(lines) < 5 {
		t.Fatalf("expected >=5 painted lines, got %d", len(lines))
	}
	if lines[0].RowH != p.ed.lineMetrics(0).rowH || lines[0].RowH <= lines[4].RowH {
		t.Fatalf("PaintedLine[0].RowH=%v, PaintedLine[4].RowH=%v", lines[0].RowH, lines[4].RowH)
	}
	if lines[0].TextBot <= lines[0].TextTop || lines[0].TextBot > lines[0].RowH {
		t.Fatalf("invalid PaintedLine[0] TextTop/TextBot: %v..%v in RowH=%v", lines[0].TextTop, lines[0].TextBot, lines[0].RowH)
	}

	// Verify LineLayout.Metrics records max Ascent/Descent across shaped chunks.
	llH1 := p.ed.layout(0)
	llBody := p.ed.layout(4)
	if llH1.Metrics.Ascent <= llBody.Metrics.Ascent || llH1.Metrics.Descent <= llBody.Metrics.Descent {
		t.Fatalf("LineLayout.Metrics did not scale for H1: H1=%+v body=%+v", llH1.Metrics, llBody.Metrics)
	}

	// Toggling Prose off restores uniform heights cleanly.
	p.ed.Prose = false
	p.frame()
	if p.ed.unsettled != 0 {
		t.Fatalf("after disabling Prose, unsettled=%d", p.ed.unsettled)
	}
	hs = p.ed.heights()
	if hs.RowHeight(0) != hs.RowHeight(4) {
		t.Fatalf("after disabling Prose, H1 height=%v != body height=%v", hs.RowHeight(0), hs.RowHeight(4))
	}
}

func TestProseR84AimWholeSeenSelectionFitsOnTallHeadings(t *testing.T) {
	// Wrapped H1 followed by body lines.
	h1Line := "# " + strings.Repeat("alpha ", 16)
	src := "top\n" + h1Line + "\nbody line\n"
	p := newProseHarness(t, src, 400, 300)
	if p.ed.unsettled != 0 {
		t.Fatalf("unsettled=%d", p.ed.unsettled)
	}

	_, painted := p.ed.PaintedRows()
	var plH1 PaintedLine
	for _, pl := range painted {
		if pl.Line == 1 {
			plH1 = pl
		}
	}
	if plH1.Rows < 2 || plH1.RowH <= p.ed.lineH {
		t.Fatalf("expected wrapped tall H1, got %+v (body lineH=%v)", plH1, p.ed.lineH)
	}

	// Click in the lower half of H1 row 0 (past body lineH from plH1.Y, still inside row 0 of H1!).
	// Old scalar aimH would have mis-aimed this into row 1.
	clickY := plH1.Y + p.ed.lineH + 2
	if clickY >= plH1.Y+plH1.RowH {
		t.Fatalf("test setup: clickY=%v >= row0 bot=%v", clickY, plH1.Y+plH1.RowH)
	}
	clickPt := port.Point{X: p.ed.textLeft() + 30, Y: clickY}
	beforeOff, _ := p.ed.OffsetAt(clickPt)
	_, beforeRow, _ := p.ed.caretPos(beforeOff)
	if beforeRow != 0 {
		t.Fatalf("expected initial hit on H1 row 0, got row %d", beforeRow)
	}

	// Concurrent agent edit ABOVE the heading shifts it down before Aim() resolves clickPt.
	p.agentEdit(0, 0, "inserted 1\ninserted 2\n")
	aimed, ok := p.ed.Aim(clickPt)
	if !ok {
		t.Fatalf("Aim() refused valid click on unchanged H1 after edit above")
	}
	afterOff, ok := p.ed.OffsetAt(aimed)
	if !ok {
		t.Fatal("OffsetAt(aimed) failed")
	}
	afterLine, afterRow, _ := p.ed.caretPos(afterOff)
	if afterLine != 3 || afterRow != 0 {
		t.Fatalf("Aim() landed on line %d row %d, want line 3 row 0", afterLine, afterRow)
	}

	// SeenAsIs on the unchanged H1 line holds even after the agent edit above.
	p.ed.sync()
	h1s, h1e := p.ed.text.LineStart(3), p.ed.text.LineEnd(3)
	if !p.ed.SeenAsIs(h1s, h1e, false) {
		t.Fatal("SeenAsIs refused unchanged H1 after edit above")
	}

	// whole() + SelectionFits() on a viewport too short to fit a tall H1 heading:
	// body lineH fits in viewH, but H1 RowH does NOT!
	p.frame()
	bodyH := p.ed.lineH
	h1H := p.ed.lineMetrics(3).rowH
	shortH := bodyH + (h1H-bodyH)/2 // taller than body, shorter than H1!
	p.size = port.Point{X: 400, Y: shortH + p.ed.statusHeight()}
	p.ed.Jump(p.host, p.ed.text.LineStart(3), p.ed.text.LineEnd(3))
	p.frame()
	if p.ed.SelectionFits(p.ed.text.LineStart(3), p.ed.text.LineEnd(3)) {
		t.Fatalf("SelectionFits returned true for H1 (rowH=%v) inside viewH=%v", h1H, shortH)
	}
	// Verify painted H1 has no whole row (R0 > R1) in this short viewport.
	_, painted2 := p.ed.PaintedRows()
	for _, pl := range painted2 {
		if pl.Line == 3 && pl.R0 <= pl.R1 {
			t.Fatalf("clipped tall H1 (rowH=%v in viewH=%v) falsely marked whole: R0=%d R1=%d", pl.RowH, shortH, pl.R0, pl.R1)
		}
	}
}

func TestProseR91CaretGeomOnHeadings(t *testing.T) {
	src := "# H1\n## H2\n### H3\nbody\n"
	p := newProseHarness(t, src, 500, 400)
	geoms := make([]port.CaretGeom, 4)
	for i := range 4 {
		off := p.ed.text.LineStart(i)
		p.ed.setSel(0, selection.Caret(off))
		g, vis := p.ed.CaretGeom()
		if !vis {
			t.Fatalf("line %d CaretGeom not visible", i)
		}
		lm := p.ed.lineMetrics(i)
		wantBase := p.ed.rowTop(i, 0) + lm.baseOff
		if math.Abs(float64(g.Baseline-wantBase)) > 0.01 || g.Ascent != lm.ascent || g.Descent != lm.descent {
			t.Fatalf("line %d CaretGeom=%+v, want baseline=%v asc=%v desc=%v", i, g, wantBase, lm.ascent, lm.descent)
		}
		geoms[i] = g
	}
	if !(geoms[0].Ascent > geoms[1].Ascent && geoms[1].Ascent > geoms[2].Ascent && geoms[2].Ascent > geoms[3].Ascent) {
		t.Fatalf("CaretGeom ascents not strictly ordered H1>H2>H3>body: %+v", geoms)
	}
}

func TestProseR78ZoomClearsStaleHeights(t *testing.T) {
	src := "# Heading 1\n## Heading 2\n### Heading 3\nBody line\n"
	p := newProseHarness(t, src, 600, 500)
	h1Before := p.ed.heights().RowHeight(0)
	bodyBefore := p.ed.heights().RowHeight(3)

	// Zoom up from 14 to 24.
	th := p.ed.Theme
	th.Code.Size = 24
	p.ed.SetTheme(th)
	p.frame()
	if p.ed.unsettled != 0 {
		t.Fatalf("after zoom up, unsettled=%d", p.ed.unsettled)
	}
	h1Up := p.ed.heights().RowHeight(0)
	bodyUp := p.ed.heights().RowHeight(3)
	if h1Up <= h1Before || bodyUp <= bodyBefore || h1Up <= bodyUp {
		t.Fatalf("zoom up failed: before=(%v,%v) up=(%v,%v)", h1Before, bodyBefore, h1Up, bodyUp)
	}

	// Zoom down to 10: stale taller custom heights from size 24 must be cleared.
	th.Code.Size = 10
	p.ed.SetTheme(th)
	p.frame()
	if p.ed.unsettled != 0 {
		t.Fatalf("after zoom down, unsettled=%d", p.ed.unsettled)
	}
	h1Down := p.ed.heights().RowHeight(0)
	bodyDown := p.ed.heights().RowHeight(3)
	if h1Down >= h1Before || bodyDown >= bodyBefore || h1Down <= bodyDown {
		t.Fatalf("zoom down left stale heights: before=(%v,%v) down=(%v,%v)", h1Before, bodyBefore, h1Down, bodyDown)
	}
}

func TestProseMeasureDownUpMixedHeightsAndScrollbarReaim(t *testing.T) {
	var sb strings.Builder
	for i := range 200 {
		switch i % 5 {
		case 0:
			fmt.Fprintf(&sb, "# Heading One %d with some extra words to wrap nicely\n", i)
		case 1:
			fmt.Fprintf(&sb, "## Heading Two %d\n", i)
		case 2:
			fmt.Fprintf(&sb, "### Heading Three %d\n", i)
		default:
			fmt.Fprintf(&sb, "Plain body paragraph line %d with words.\n", i)
		}
	}
	p := newProseHarness(t, sb.String(), 420, 320)
	if p.ed.unsettled != 0 {
		t.Fatalf("initial frame unsettled=%d", p.ed.unsettled)
	}

	// Scroll down and back up in mixed-height increments.
	for range 15 {
		p.ed.Event(p.host, port.ScrollEvent{Delta: port.Point{Y: 95}})
		p.frame()
	}
	for range 15 {
		p.ed.Event(p.host, port.ScrollEvent{Delta: port.Point{Y: -95}})
		p.frame()
	}
	if p.ed.unsettled != 0 {
		t.Fatalf("scrolling mixed heights triggered unsettled=%d", p.ed.unsettled)
	}

	// Drag scrollbar thumb into unmeasured variable-height region: reaim must settle in <= 2 frames.
	laneX := p.size.X - 4
	p.ed.Event(p.host, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 10}})
	p.frame()
	p.ed.Event(p.host, port.PointerEvent{Kind: port.PointerDrag, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 180}})
	p.frame()
	reaimFrames := 0
	for p.ed.grip.reaim && reaimFrames < 10 {
		reaimFrames++
		p.frame()
	}
	if reaimFrames > 2 || p.ed.grip.reaim {
		t.Fatalf("scrollGrip.reaim did not settle in <= 2 frames: reaimFrames=%d still=%v", reaimFrames, p.ed.grip.reaim)
	}
	p.ed.Event(p.host, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: port.Point{X: laneX, Y: 180}})
	p.frame()
	if p.ed.unsettled != 0 {
		t.Fatalf("after scrollbar drag, unsettled=%d", p.ed.unsettled)
	}
}

func TestProseCaretPinOnAgentFenceToggle(t *testing.T) {
	var sb strings.Builder
	for i := range 10 {
		fmt.Fprintf(&sb, "prelude line %d\n", i)
	}
	for i := range 10 {
		fmt.Fprintf(&sb, "# Big Heading %d\nbody under %d\n", i, i)
	}
	for i := range 30 {
		fmt.Fprintf(&sb, "active editing line %d\n", i)
	}
	p := newProseHarness(t, sb.String(), 600, 420)

	// Scroll down so headings 16..23 are visible above the caret at line 24,
	// and put the caret visibly mid-screen.
	caretLine := 24
	p.ed.setScrollU(p.ed.heights().Top(16))
	p.ed.setSel(0, selection.Caret(p.ed.text.LineStart(caretLine)+4))
	p.frame()

	cl0, cr0, _ := p.ed.caretPos(p.ed.sel.Main().Head)
	yBefore := p.ed.rowTop(cl0, cr0)
	if yBefore <= 50 || yBefore >= p.ed.viewH()-50 {
		t.Fatalf("setup: caret screen Y=%v not mid-screen (viewH=%v)", yBefore, p.ed.viewH())
	}

	// 1. Agent opens an unclosed code fence at line 0: all H1 headings above collapse to FenceBody height!
	p.agentEdit(0, 0, "```\n")
	p.frame()
	cl1, cr1, _ := p.ed.caretPos(p.ed.sel.Main().Head)
	yAfterOpen := p.ed.rowTop(cl1, cr1)
	if math.Abs(float64(yAfterOpen-yBefore)) > 0.01 {
		t.Fatalf("agent opening fence above shifted focused caret Y from %v to %v (delta %v)", yBefore, yAfterOpen, yAfterOpen-yBefore)
	}

	// 2. Agent removes the fence at line 0: all H1 headings above expand back to H1 height!
	p.agentEdit(0, 4, "")
	p.frame()
	cl2, cr2, _ := p.ed.caretPos(p.ed.sel.Main().Head)
	yAfterClose := p.ed.rowTop(cl2, cr2)
	if math.Abs(float64(yAfterClose-yBefore)) > 0.01 {
		t.Fatalf("agent closing fence above shifted focused caret Y from %v to %v (delta %v)", yBefore, yAfterClose, yAfterClose-yBefore)
	}

	// 3. Agent promotes a body line above the caret to H1.
	bodyAbove := p.ed.text.LineStart(21)
	p.agentEdit(bodyAbove, bodyAbove, "# ")
	p.frame()
	cl3, cr3, _ := p.ed.caretPos(p.ed.sel.Main().Head)
	yAfterHeading := p.ed.rowTop(cl3, cr3)
	if math.Abs(float64(yAfterHeading-yBefore)) > 0.01 {
		t.Fatalf("agent adding heading above shifted focused caret Y from %v to %v", yBefore, yAfterHeading)
	}

	// 4. Unfocused editor does NOT pin to caret (normal viewport anchoring applies).
	p.ed.focused = false
	p.frame()
	clU, crU, _ := p.ed.caretPos(p.ed.sel.Main().Head)
	yUnfocusedBefore := p.ed.rowTop(clU, crU)
	p.agentEdit(0, 0, "```\n")
	p.frame()
	clU2, crU2, _ := p.ed.caretPos(p.ed.sel.Main().Head)
	yUnfocusedAfter := p.ed.rowTop(clU2, crU2)
	if math.Abs(float64(yUnfocusedAfter-yUnfocusedBefore)) < 1 {
		t.Fatalf("unfocused editor unexpectedly pinned caret: before=%v after=%v", yUnfocusedBefore, yUnfocusedAfter)
	}
}

func TestProseColdOpen50kLazyRowtree(t *testing.T) {
	var sb strings.Builder
	for i := range 10000 {
		fmt.Fprintf(&sb, "# Heading %d\nbody a\nbody b\nbody c\n\n", i)
	}
	t0 := time.Now()
	p := newProseHarness(t, sb.String(), 600, 400)
	el := time.Since(t0)
	t.Logf("50k-line Prose cold open + first frame: %v", el)
	if p.ed.unsettled != 0 {
		t.Fatalf("unsettled=%d", p.ed.unsettled)
	}
	// Visible heading at line 0 has H1 height.
	if p.ed.tree.Line(0).RowHeight != float64(p.ed.lineMetrics(0).rowH) {
		t.Fatalf("line 0 heading height=%v, want %v", p.ed.tree.Line(0).RowHeight, p.ed.lineMetrics(0).rowH)
	}
	// Off-screen heading at line 25,000 MUST still have default height (lazy rowtree!).
	if got := p.ed.tree.Line(25000).RowHeight; got != float64(p.ed.lineH) {
		t.Fatalf("off-screen heading line 25000 was eagerly populated with height %v (default %v)", got, p.ed.lineH)
	}
	// Verify tree stays compact: ResetRowHeights runs in O(visited) even on 50k lines.
	if p.ed.Doc.md.Line(25000).Kind != mdstyle.Heading {
		t.Fatal("line 25000 should be Heading in mdstyle")
	}
}

func TestProseSplitTabsNoReparsePingPong(t *testing.T) {
	var sb strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&sb, "# Heading %d\nBody line %d with **bold**.\n\n", i, i)
	}
	d := NewDocument(sb.String(), buffer.Options{})
	d.Path = "split.md"
	edA := NewEditor(d, port.FontSpec{Family: "Go Mono", Size: 14})
	edB := NewEditor(d, port.FontSpec{Family: "Go Mono", Size: 14})
	edA.Prose, edA.Markdown = true, true
	edB.Prose, edB.Markdown = false, true
	sh := scaledShaper{baseSize: 14, baseW: 8}
	h := &nopHost{}
	fi := port.FrameInfo{Now: time.Now(), Size: port.Point{X: 500, Y: 400}, Scale: 2}
	edA.Frame(h, fi, &recCanvas{}, sh)
	edB.Frame(h, fi, &recCanvas{}, sh)

	// Capture two snapshots at different revisions (as split views or excerpts can hold).
	snapOld := d.Buf.Snapshot()
	cs, _ := change.New(snapOld.Text().Len(), change.Replace{Start: 0, End: 0, Text: "## Added\n"})
	if _, err := d.Buf.Apply(buffer.Tx{Actor: Agent, Base: snapOld.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	snapNew := d.Buf.Snapshot()

	d.md.Update(snapNew)
	d.md.Update(snapOld) // primes secondary slot once
	for range 10 {
		d.md.Update(snapNew)
		if d.md.LastRescanned() != 0 {
			t.Fatalf("ping-pong on snapNew: rescanned %d", d.md.LastRescanned())
		}
		d.md.Update(snapOld)
		if d.md.LastRescanned() != 0 {
			t.Fatalf("ping-pong on snapOld: rescanned %d", d.md.LastRescanned())
		}
	}

	// Both editors syncing to head work cleanly side-by-side (Prose vs Raw).
	edA.Frame(h, fi, &recCanvas{}, sh)
	edB.Frame(h, fi, &recCanvas{}, sh)
	if edA.heights().RowHeight(0) <= edA.heights().RowHeight(2) {
		t.Fatal("edA (Prose=true) should render H2 taller than body")
	}
	if edB.heights().RowHeight(0) != edB.heights().RowHeight(2) {
		t.Fatal("edB (Prose=false) should render uniform monospace heights")
	}
}

func TestProseListExcerptKeepsProseFalse(t *testing.T) {
	text := "# Big Heading\n## Subheading\nBody **bold**\n"
	d := NewDocument(text, buffer.Options{})
	d.Path = "review.md"
	it, _ := excerptOf(t, 11, d, 0, len(text))
	x := newListHarness(t)
	x.l.Wrap = true
	x.src.snap = &listSnap{items: []Item{it}}
	x.frame()
	ed := x.l.eds[11].ed
	if ed.Prose {
		t.Fatal("view.List excerpt enabled Prose=true; must stay false")
	}
	if ed.heights().RowHeight(0) != ed.heights().RowHeight(2) {
		t.Fatalf("view.List excerpt has non-uniform row heights: H1=%v body=%v", ed.heights().RowHeight(0), ed.heights().RowHeight(2))
	}
}
