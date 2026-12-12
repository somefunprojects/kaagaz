package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type sigCountShaper struct {
	fakeShaper
	shapes int
}

func (s *sigCountShaper) ShapeLine(t string, runs []port.FontRun) *port.ShapedLine {
	s.shapes++
	return s.fakeShaper.ShapeLine(t, runs)
}

type sigGlyph struct {
	text   string
	origin port.Point
	col    port.Color
}

type sigCanvas struct {
	recCanvas
	runs []sigGlyph
}

func (c *sigCanvas) Glyphs(l *port.ShapedLine, from, to int, origin port.Point, col port.Color) {
	c.recCanvas.Glyphs(l, from, to, origin, col)
	if from < 0 {
		from = 0
	}
	if to > len(l.Text) {
		to = len(l.Text)
	}
	if from < to {
		c.runs = append(c.runs, sigGlyph{text: l.Text[from:to], origin: origin, col: col})
	}
}

// Signature headings paint in Go code colours (receiver type, func name, params
// and result), stay on one row cut with "…", and let counts and badges win the
// room at narrow widths (including split 1100 and 800 widths).
func TestCodeSignatureHeadingColorsAndRoom(t *testing.T) {
	const sig = "func (r *Box[K, V]) GetOrCompute(ctx context.Context, key K) (V, bool)"
	th := DefaultTheme(true).Resolve()
	item := Item{
		ID: 1, Kind: Header,
		Head: &HeadRow{
			Kind: HeadItem,
			Wrap: true,
			Cells: []HeadCell{
				{Role: CellMark, Mark: MarkOpen, Action: "mark"},
				{Role: CellPlace, Text: sig, Code: true},
				{Role: CellAdded, Text: "+12"},
				{Role: CellRemoved, Text: "−3"},
				{Role: CellSuspicion, Text: "public API changed"},
				{Role: CellFold, Action: "fold"},
			},
		},
	}

	// Wide (1100px): full signature painted in code colours on row 0 with counts and badge.
	l := NewList(&lazyPerfSource{items: []Item{item}}, th.Code)
	t.Cleanup(l.Close)
	l.SetTheme(th)
	c := &sigCanvas{}
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Unix(1_000_000, 0), Size: port.Point{X: 1100, Y: 400}, Scale: 1}, c, fakeShaper{W: 8})

	hl := l.layHead(item)
	if hl.rows != 1 || hl.cut {
		t.Fatalf("at 1100px: rows=%d cut=%v, want 1, false", hl.rows, hl.cut)
	}
	colOf := map[string]port.Color{}
	for _, g := range c.runs {
		colOf[g.text] = g.col
	}
	for tok, want := range map[string]port.Color{
		"func":         th.Syntax.Keyword,
		"Box":          th.Syntax.Type,
		"GetOrCompute": th.Syntax.Func,
		"bool":         th.Syntax.Type,
	} {
		if got, ok := colOf[tok]; !ok || got != want {
			t.Errorf("token %q color = (%v, ok=%v), want %v", tok, got, ok, want)
		}
	}

	// Narrow widths: full 800, split 1100 (~540), split 800 (~390).
	// Signature stays on 1 row, cut with "…", while +12, −3 and the badge stay on row 0.
	for _, w := range []float32{800, 540, 390} {
		c := &sigCanvas{}
		l.Frame(&nopHost{}, port.FrameInfo{Now: time.Unix(1_000_001, 0), Size: port.Point{X: w, Y: 400}, Scale: 1}, c, fakeShaper{W: 8})
		hl := l.layHead(item)
		if hl.rows != 1 {
			t.Errorf("at width %.0f: rows=%d, want 1 (counts and badge must stay on row 0)", w, hl.rows)
		}
		for cellIdx, name := range map[int]string{1: "place", 2: "+12", 3: "−3", 4: "badge"} {
			ps := pieceOf(hl, cellIdx)
			if len(ps) != 1 || ps[0].row != 0 {
				t.Errorf("at width %.0f: %s pieces = %+v, want 1 piece on row 0", w, name, ps)
			}
		}
		if w <= 540 {
			if !hl.cut {
				t.Errorf("at width %.0f: expected signature cut with ellipsis", w)
			}
			sawEll := false
			for _, g := range c.runs {
				if g.text == "…" {
					sawEll = true
				}
			}
			if !sawEll {
				t.Errorf("at width %.0f: expected trailing \"…\" glyph painted", w)
			}
		}
	}

	// Reviewed (ticked) heading stays done grey (R69), not syntax colours.
	revItem := item
	revHead := *item.Head
	revHead.Reviewed = true
	revItem.Head = &revHead
	lr := NewList(&lazyPerfSource{items: []Item{revItem}}, th.Code)
	t.Cleanup(lr.Close)
	lr.SetTheme(th)
	cr := &sigCanvas{}
	lr.Frame(&nopHost{}, port.FrameInfo{Now: time.Unix(1_000_000, 0), Size: port.Point{X: 1100, Y: 400}, Scale: 1}, cr, fakeShaper{W: 8})
	for _, g := range cr.runs {
		if strings.Contains(g.text, "func") && g.col != lr.Style.Reviewed {
			t.Errorf("reviewed signature painted in %v, want Reviewed grey %v", g.col, lr.Style.Reviewed)
		}
	}
}

// Order list stop labels (HeadItem with CellPlace, Code: false) keep plain
// colours and existing layout untouched.
func TestOrderListStopLabelUnchanged(t *testing.T) {
	th := DefaultTheme(true).Resolve()
	stop := Item{
		ID: 1, Kind: Header,
		Head: &HeadRow{
			Kind: HeadItem,
			Cells: []HeadCell{
				{Role: CellDim, Text: "1", Action: "order.stop:0"},
				{Role: CellPlace, Text: "ui/codeview.go:42", Action: "order.stop:0"},
				{Role: CellDim, Text: "context", Action: "order.stop:0"},
				{Role: CellText, Text: "entry point", Action: "order.stop:0"},
			},
		},
	}
	l := NewList(&lazyPerfSource{items: []Item{stop}}, th.Code)
	t.Cleanup(l.Close)
	l.SetTheme(th)
	c := &sigCanvas{}
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Unix(1_000_000, 0), Size: port.Point{X: 600, Y: 200}, Scale: 1}, c, fakeShaper{W: 8})
	found := false
	for _, g := range c.runs {
		if g.text == "ui/codeview.go:42" {
			found = true
			if g.col != l.Style.Text {
				t.Errorf("order stop place colour = %v, want plain Text %v", g.col, l.Style.Text)
			}
		}
	}
	if !found {
		t.Fatalf("order stop label not painted as one plain glyph run: %+v", c.runs)
	}
}

// Pinned card heading shows the signature in code colours, and clicks on tick,
// fold and double-click on CellPlace still fire their handlers.
func TestPinnedCodeHeadingAndInteractions(t *testing.T) {
	th := DefaultTheme(true).Resolve()
	var lines strings.Builder
	for i := range 60 {
		fmt.Fprintf(&lines, "line %d\n", i)
	}
	doc := NewDocument(lines.String(), buffer.Options{})
	t.Cleanup(doc.Close)

	items := []Item{
		{ID: 1, Kind: Header, Head: &HeadRow{Kind: HeadFile, Cells: []HeadCell{{Role: CellPath, Text: "box.go"}}}},
		{ID: 2, Card: 2, Kind: Header, Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{
			{Role: CellMark, Mark: MarkOpen, Action: "mark"},
			{Role: CellPlace, Text: "func (r *Box[K, V]) Get(k K) (V, bool)", Code: true},
			{Role: CellAdded, Text: "+4"},
			{Role: CellFold, Action: "fold"},
		}}},
		{ID: 3, Card: 2, Kind: TextWindow, Text: &TextItem{Doc: doc}},
	}
	src := &pinHeadTestSource{items: items}
	l := NewList(src, th.Code)
	t.Cleanup(l.Close)
	l.SetTheme(th)

	var acts []string
	var dbl []ItemID
	l.OnAction = func(_ port.Host, id ItemID, action string) { acts = append(acts, fmt.Sprintf("%d:%s", id, action)) }
	l.OnPlaceDouble = func(_ port.Host, id ItemID) bool { dbl = append(dbl, id); return true }

	sh := fakeShaper{W: 8}
	// Scroll down so file head (1) and card head (2) are pinned over body (3).
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Unix(1_000_000, 0), Size: port.Point{X: 540, Y: 300}, Scale: 1}, &recCanvas{}, sh)
	l.Event(&nopHost{}, port.ScrollEvent{Pos: port.Point{X: 100, Y: 150}, Delta: port.Point{Y: 200}})
	c := &sigCanvas{}
	l.Frame(&nopHost{}, port.FrameInfo{Now: time.Unix(1_000_001, 0), Size: port.Point{X: 540, Y: 300}, Scale: 1}, c, sh)

	cid, cr, ok := l.PinnedCard()
	if !ok || cid != 2 {
		t.Fatalf("PinnedCard = (%d, %v, %v), want card 2 pinned", cid, cr, ok)
	}
	sawKw, sawFn := false, false
	for _, g := range c.runs {
		if g.origin.Y >= cr.Min.Y && g.origin.Y <= cr.Max.Y {
			if g.text == "func" && g.col == th.Syntax.Keyword {
				sawKw = true
			}
			if g.text == "Get" && g.col == th.Syntax.Func {
				sawFn = true
			}
		}
	}
	if !sawKw || !sawFn {
		t.Errorf("pinned card heading missing syntax colours: kw=%v fn=%v (runs=%+v)", sawKw, sawFn, c.runs)
	}

	// Double-click on pinned CellPlace fires OnPlaceDouble.
	pr, ok := l.PlaceRect(2)
	if !ok {
		t.Fatal("PlaceRect(2) not found on pinned card")
	}
	mid := port.Point{X: (pr.Min.X + pr.Max.X) / 2, Y: (pr.Min.Y + pr.Max.Y) / 2}
	l.Event(&nopHost{}, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 2, Pos: mid})
	if len(dbl) != 1 || dbl[0] != 2 {
		t.Errorf("double-click on pinned CellPlace = %v, want [2]", dbl)
	}

	// Click on pinned tick and fold cells fire OnAction.
	for _, role := range []CellRole{CellMark, CellFold} {
		var hitR port.Rect
		found := false
		for _, h := range l.hits {
			if h.id == 2 && h.role == role && h.pinned {
				hitR, found = h.r, true
				break
			}
		}
		if !found {
			t.Fatalf("pinned hit for role %d not found", role)
		}
		p := port.Point{X: (hitR.Min.X + hitR.Max.X) / 2, Y: (hitR.Min.Y + hitR.Max.Y) / 2}
		l.Event(&nopHost{}, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: p})
	}
	if strings.Join(acts, ",") != "2:mark,2:fold" {
		t.Errorf("pinned tick/fold actions = %v, want [2:mark 2:fold]", acts)
	}
}

type pinHeadTestSource struct{ items []Item }

func (s *pinHeadTestSource) Snapshot() SourceSnapshot { return s }
func (s *pinHeadTestSource) Len() int                 { return len(s.items) }
func (s *pinHeadTestSource) Item(i int) Item          { return s.items[i] }
func (s *pinHeadTestSource) PinHead(i int) (int, bool) {
	return 0, true
}
func (s *pinHeadTestSource) PinCard(i int) (int, bool) {
	if i >= 1 {
		return 1, true
	}
	return 0, false
}

// Cost: shaping code headings on a steady frame must be 0 regardless of how
// many items are in the snapshot, and off-screen headings are never scanned.
func TestCodeHeadingPerFrameCostFlatInItems(t *testing.T) {
	th := DefaultTheme(true).Resolve()
	measure := func(n int) (steadyShapes, scannedOffscreen int) {
		items := make([]Item, n)
		for i := range n {
			items[i] = Item{
				ID: ItemID(i + 1), Kind: Header,
				Head: &HeadRow{
					Kind: HeadItem, Wrap: true,
					Cells: []HeadCell{
						{Role: CellMark},
						{Role: CellPlace, Text: fmt.Sprintf("func (s *Srv) Handle%d(ctx context.Context, req *Req%d) (Resp%d, error)", i, i, i), Code: true},
						{Role: CellAdded, Text: "+3"},
					},
				},
			}
		}
		l := NewList(&lazyPerfSource{items: items}, th.Code)
		t.Cleanup(l.Close)
		l.SetTheme(th)
		sh := &sigCountShaper{fakeShaper: fakeShaper{W: 8}}
		// Settle heights (slices of 512 items).
		for f := range 10 {
			l.Frame(&nopHost{}, port.FrameInfo{Now: time.Unix(1_000_000+int64(f), 0), Size: port.Point{X: 800, Y: 400}, Scale: 1}, &recCanvas{}, sh)
		}
		// Count how many off-screen items got codeSpans populated (must be 0).
		visMax := ItemID(0)
		for _, v := range l.vis {
			if v.id > visMax {
				visMax = v.id
			}
		}
		for id, hl := range l.heads {
			if id > visMax && len(hl.codeSpans) > 0 {
				scannedOffscreen++
			}
		}
		before := sh.shapes
		l.Frame(&nopHost{}, port.FrameInfo{Now: time.Unix(1_000_020, 0), Size: port.Point{X: 800, Y: 400}, Scale: 1}, &recCanvas{}, sh)
		return sh.shapes - before, scannedOffscreen
	}

	s50, off50 := measure(50)
	s2000, off2000 := measure(2000)
	if s50 != 0 || s2000 != 0 {
		t.Errorf("steady-frame shapes: 50 items=%d, 2000 items=%d; want 0 for both", s50, s2000)
	}
	if off50 != 0 || off2000 != 0 {
		t.Errorf("off-screen codeSpans scanned: 50 items=%d, 2000 items=%d; want 0", off50, off2000)
	}
}
