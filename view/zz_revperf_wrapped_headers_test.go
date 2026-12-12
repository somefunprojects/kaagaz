package view

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// BIG: List.applyHold calls l.exact(it, W) + l.height(it) across [ai, idx)
// without laying out wrapped headers (layHead). When header width shrinks or
// SetTheme clears l.heads, l.height undercounts wrapped headers as 1 row, so
// applyHold fails to keep the held item at its screen y.
func TestZZRevPerfApplyHoldLaysOutWrappedHeaders(t *testing.T) {
	doc := NewDocument("alpha\nbeta\ngamma\ndelta\nepsilon\n", buffer.Options{})
	t.Cleanup(doc.Close)

	longTitle := "very long wrapping header title that fits on one row at 800px but wraps onto four or more rows at 160px width"
	h1 := Item{
		ID:   1,
		Kind: Header,
		Head: &HeadRow{
			Kind:  HeadItem,
			Wrap:  true,
			Cells: []HeadCell{{Role: CellDim, Text: longTitle}},
		},
	}
	t2 := Item{
		ID:       2,
		Kind:     TextWindow,
		EstLines: 5,
		Text:     &TextItem{Doc: doc},
	}
	src := &lazyPerfSource{items: []Item{h1, t2}}
	l := NewList(src, port.FontSpec{Size: 13})
	t.Cleanup(l.Close)
	host := &nopHost{}
	sh := fakeShaper{W: 8}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	// Frame 1 at wide width: h1 takes 1 row, t2 sits just below it.
	l.Frame(host, port.FrameInfo{Now: now, Size: port.Point{X: 800, Y: 400}, Scale: 1}, &recCanvas{}, sh)
	rBefore, ok := l.ItemRect(t2.ID)
	if !ok {
		t.Fatal("premise: t2 not visible at wide width")
	}

	// Scroll down into t2 so anchor is t2, or hold t2 at its painted top while
	// narrowing to 160px (with SetTheme clearing l.heads, as a font-size or
	// scale change does, or after a snapshot update on resize).
	// Anchor is h1 (idx=0) at dy=0, held row is t2 (idx=1) at rBefore.Min.Y.
	l.HoldItem(t2.ID)
	l.SetTheme(l.Theme) // clears l.heads; next frame at W=160 must lay out h1 before computing delta

	now = now.Add(16 * time.Millisecond)
	l.Frame(host, port.FrameInfo{Now: now, Size: port.Point{X: 160, Y: 400}, Scale: 1}, &recCanvas{}, sh)

	rAfter, ok := l.ItemRect(t2.ID)
	if !ok {
		t.Fatal("t2 not visible after hold at narrow width")
	}
	if diff := rAfter.Min.Y - rBefore.Min.Y; diff < -1 || diff > 1 {
		t.Fatalf("applyHold shifted held item t2 from y=%v to y=%v (diff=%v) across wrapped header h1",
			rBefore.Min.Y, rAfter.Min.Y, diff)
	}
}

// BIG: List.jumpSpan (used by RevealOffset) sums l.height without laying out
// headers at the current width. On Frame 1 at narrow width, wrapped headers
// above the target are counted as 1 row instead of their wrapped row count, so
// jumpSpan thinks the target is already in view and leaves it off-screen.
func TestZZRevPerfRevealOffsetAcrossWrappedHeadersFirstFrame(t *testing.T) {
	doc := NewDocument("line one\nline two\n", buffer.Options{})
	t.Cleanup(doc.Close)

	longTitle := "very long wrapping header title that takes at least four visual rows at narrow width 160px"
	items := []Item{
		{
			ID:   1,
			Kind: Header,
			Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{{Role: CellDim, Text: longTitle}}},
		},
		{
			ID:       2,
			Kind:     TextWindow,
			EstLines: 2,
			Text:     &TextItem{Doc: doc},
		},
		{
			ID:   3,
			Kind: Header,
			Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{{Role: CellDim, Text: longTitle}}},
		},
		{
			ID:       4,
			Kind:     TextWindow,
			EstLines: 2,
			Text:     &TextItem{Doc: doc},
		},
	}
	src := &lazyPerfSource{items: items}
	l := NewList(src, port.FontSpec{Size: 13})
	t.Cleanup(l.Close)
	host := &nopHost{}
	sh := fakeShaper{W: 8}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	// At height 160: if headers 1 and 3 were 1 row (~22px), items 1..4 would fit
	// in ~124px; because headers 1 and 3 wrap to ~5 rows (~90px each), item 4
	// starts past y=200 and is off-screen unless jumpSpan scrolls to it.
	l.RevealOffset(4, 0)
	l.Frame(host, port.FrameInfo{Now: now, Size: port.Point{X: 160, Y: 160}, Scale: 1}, &recCanvas{}, sh)

	r4, ok := l.ItemRect(4)
	if !ok || r4.Min.Y < 0 || r4.Max.Y > 160 {
		t.Fatalf("RevealOffset(4, 0) left item 4 off-screen on Frame 1: visible=%v rect=%+v", ok, r4)
	}
}

// SMALL: List.height reuses cached l.heads[it.ID] whenever hl.W == l.size.X
// without checking HeadSig(it.Head), so a header whose cells grew at the same
// width is undercounted in jumpSpan/revealSpan.
func TestZZRevPerfHeightRespectsHeadSigChange(t *testing.T) {
	doc := NewDocument("line one\nline two\n", buffer.Options{})
	t.Cleanup(doc.Close)

	items := []Item{
		{
			ID:   1,
			Kind: Header,
			Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{{Role: CellPlace, Text: "short"}}},
		},
		{
			ID:       2,
			Kind:     TextWindow,
			EstLines: 2,
			Text:     &TextItem{Doc: doc},
		},
		{
			ID:   3,
			Kind: Header,
			Head: &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{{Role: CellPlace, Text: "short"}}},
		},
		{
			ID:       4,
			Kind:     TextWindow,
			EstLines: 2,
			Text:     &TextItem{Doc: doc},
		},
	}
	src := &listSrc{snap: &listSnap{items: items}}
	l := NewList(src, port.FontSpec{Size: 13})
	t.Cleanup(l.Close)
	host := &nopHost{}
	sh := fakeShaper{W: 8}
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

	// Frame 1 at W=160, H=160: short headers fit on 1 row each, all 4 items fit.
	l.Frame(host, port.FrameInfo{Now: now, Size: port.Point{X: 160, Y: 160}, Scale: 1}, &recCanvas{}, sh)

	// New snapshot at the SAME width W=160: headers 1 and 3 now have long wrapping text.
	longTitle := "very long wrapping header title that takes at least four visual rows at narrow width 160px"
	next := append([]Item(nil), items...)
	next[0].Head = &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{{Role: CellDim, Text: longTitle}}}
	next[2].Head = &HeadRow{Kind: HeadItem, Wrap: true, Cells: []HeadCell{{Role: CellDim, Text: longTitle}}}
	src.snap = &listSnap{items: next}

	l.RevealOffset(4, 0)
	now = now.Add(16 * time.Millisecond)
	l.Frame(host, port.FrameInfo{Now: now, Size: port.Point{X: 160, Y: 160}, Scale: 1}, &recCanvas{}, sh)

	r4, ok := l.ItemRect(4)
	if !ok || r4.Min.Y < 0 || r4.Max.Y > 160 {
		t.Fatalf("RevealOffset(4, 0) after HeadSig change left item 4 off-screen: visible=%v rect=%+v", ok, r4)
	}
}
