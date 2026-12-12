package view

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

type pinListSrc struct {
	snap *pinListSnap
}

type pinListSnap struct {
	items []Item
	heads map[int]int // item index -> HeadFile index
	cards map[int]int // item index -> HeadItem index
}

func (s *pinListSrc) Snapshot() SourceSnapshot { return s.snap }
func (s *pinListSnap) Len() int                { return len(s.items) }
func (s *pinListSnap) Item(i int) Item         { return s.items[i] }
func (s *pinListSnap) PinHead(i int) (int, bool) {
	h, ok := s.heads[i]
	return h, ok
}
func (s *pinListSnap) PinCard(i int) (int, bool) {
	c, ok := s.cards[i]
	return c, ok
}

type wideFakeShaper struct {
	asciiW float32
	wideW  float32
}

func (f wideFakeShaper) FontMetrics(spec port.FontSpec) port.Metrics {
	s := spec.Size
	if s <= 0 {
		s = 12
	}
	return port.Metrics{Ascent: s * 0.8, Descent: s * 0.25}
}

func (f wideFakeShaper) ShapeLine(text string, runs []port.FontRun) *port.ShapedLine {
	var spec port.FontSpec
	if len(runs) > 0 {
		spec = runs[0].Font
	}
	scale := spec.Size / 12
	if scale <= 0 {
		scale = 1
	}
	aw, ww := f.asciiW*scale, f.wideW*scale
	sl := &port.ShapedLine{Text: text, Metrics: f.FontMetrics(spec)}
	var x float32
	for i, r := range text {
		adv := aw
		if r >= 0x1100 {
			adv = ww
		}
		sl.Clusters = append(sl.Clusters, port.Cluster{Byte: int32(i), Len: int32(utf8.RuneLen(r)), X: x, Adv: adv})
		x += adv
	}
	sl.Width = x
	return sl
}

func pressAt(l *List, h port.Host, p port.Point, btn port.PointerButton, mods port.Mods, clicks int) {
	l.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: btn, Mods: mods, Clicks: clicks, Pos: p})
	l.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: btn, Mods: mods, Pos: p})
}

func TestPathClickHitEdgesAndText(t *testing.T) {
	it := headItem(1, HeadFile,
		HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
		HeadCell{Role: CellDir, Text: "pkg/sub/", Action: "openFile"},
		HeadCell{Role: CellPath, Text: "a", Action: "openFile"},
		HeadCell{Role: CellDim, Text: "modified"},
		HeadCell{Role: CellAdded, Text: "+4"},
		HeadCell{Role: CellRemoved, Text: "−1"},
		HeadCell{Role: CellFold, Action: "foldFile"},
	)
	x := newListHarness(t, it)
	x.W = 500
	var paths []ItemID
	var acts []string
	x.l.OnPathClick = func(_ port.Host, id ItemID, pinned bool) {
		if pinned {
			t.Errorf("real row reported pinned=true")
		}
		paths = append(paths, id)
	}
	x.l.OnAction = func(_ port.Host, _ ItemID, act string) {
		acts = append(acts, act)
	}
	x.frame()

	rects := x.l.PathRects(1)
	if len(rects) != 2 {
		t.Fatalf("want 2 path rects (CellDir + CellPath), got %d: %v", len(rects), rects)
	}
	dirR, baseR := rects[0], rects[1]
	// Short 1-char path "a" must NOT be widened to hh (CellGap belongs to nothing).
	if baseR.Dx() >= float32(x.l.Style.FileH) {
		t.Errorf("short path widened to %v (FileH=%v)", baseR.Dx(), x.l.Style.FileH)
	}
	// CellDir and CellPath meet seamlessly (cellGapAfter == 0).
	if dirR.Max.X != baseR.Min.X {
		t.Errorf("gap between CellDir %v and CellPath %v", dirR, baseR)
	}

	// Exact 1px edge checks on CellDir + CellPath union.
	probes := []struct {
		name     string
		p        port.Point
		wantPath bool
		wantAct  string
		wantKind UnderKind
	}{
		{"left of dir", port.Point{X: dirR.Min.X - 1, Y: dirR.Min.Y + 4}, false, "markFile", UnderAction},
		{"dir left edge", port.Point{X: dirR.Min.X, Y: dirR.Min.Y + 4}, true, "", UnderAction},
		{"dir right-1", port.Point{X: dirR.Max.X - 0.5, Y: dirR.Min.Y + 4}, true, "", UnderAction},
		{"base left edge", port.Point{X: baseR.Min.X, Y: baseR.Min.Y + 4}, true, "", UnderAction},
		{"base right-1", port.Point{X: baseR.Max.X - 0.5, Y: baseR.Min.Y + 4}, true, "", UnderAction},
		{"right of base (CellGap)", port.Point{X: baseR.Max.X, Y: baseR.Min.Y + 4}, false, "", UnderHead},
		{"above path (FileGap)", port.Point{X: dirR.Min.X + 4, Y: dirR.Min.Y - 1}, false, "", UnderHead},
		{"top edge of path", port.Point{X: dirR.Min.X + 4, Y: dirR.Min.Y}, true, "", UnderAction},
		{"bottom-1 of path", port.Point{X: dirR.Min.X + 4, Y: dirR.Max.Y - 0.5}, true, "", UnderAction},
		{"below path", port.Point{X: dirR.Min.X + 4, Y: dirR.Max.Y}, false, "", UnderNothing},
		{"empty right of row", port.Point{X: 450, Y: dirR.Min.Y + 4}, false, "", UnderHead},
	}
	for _, tc := range probes {
		paths, acts = nil, nil
		u := x.l.UnderAt(tc.p)
		if u.Kind != tc.wantKind {
			t.Errorf("%s (%v): UnderAt.Kind = %v, want %v", tc.name, tc.p, u.Kind, tc.wantKind)
		}
		pressAt(x.l, x.h, tc.p, port.ButtonPrimary, 0, 1)
		if gotPath := len(paths) == 1; gotPath != tc.wantPath {
			t.Errorf("%s (%v): pathClick=%v, want %v (acts=%v)", tc.name, tc.p, gotPath, tc.wantPath, acts)
		}
		if tc.wantAct != "" {
			if len(acts) != 1 || acts[0] != tc.wantAct {
				t.Errorf("%s (%v): acts=%v, want [%q]", tc.name, tc.p, acts, tc.wantAct)
			}
		} else if len(acts) != 0 {
			t.Errorf("%s (%v): unexpected action %v", tc.name, tc.p, acts)
		}
	}
}

func TestPathClickSearchResultsNoFoldOverlap(t *testing.T) {
	// Search results HeadFile has CellFold and NO CellMark. At every zoom and
	// density, the left edge of the path must fire OnPathClick (never stolen
	// by CellFold), and CellFold's target must fire fold.
	for _, tc := range []struct {
		name    string
		size    float32
		density Density
	}{
		{"normal_9", 9, DensityNormal},
		{"compact_10", 10, DensityCompact},
		{"normal_13", 13, DensityNormal},
		{"normal_22", 22, DensityNormal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it := headItem(1, HeadFile,
				HeadCell{Role: CellDir, Text: "dir/", Action: "openPath"},
				HeadCell{Role: CellPath, Text: "a.go", Action: "openPath"},
				HeadCell{Role: CellPlace, Text: "lines 3-3"},
				HeadCell{Role: CellFold, Action: "fold"},
			)
			x := newListHarness(t, it)
			th := DefaultTheme(false)
			th.Code.Size = tc.size
			th.Density = tc.density
			x.l.SetTheme(th)
			x.W = 420
			var gotPath bool
			var gotAct string
			x.l.OnPathClick = func(_ port.Host, _ ItemID, _ bool) { gotPath = true }
			x.l.OnAction = func(_ port.Host, _ ItemID, act string) { gotAct = act }
			x.frame()

			rects := x.l.PathRects(1)
			if len(rects) != 2 {
				t.Fatalf("want 2 path rects, got %d", len(rects))
			}
			// Leftmost pixel of CellDir must open path, not fold.
			pt := port.Point{X: rects[0].Min.X, Y: (rects[0].Min.Y + rects[0].Max.Y) / 2}
			pressAt(x.l, x.h, pt, port.ButtonPrimary, 0, 1)
			if !gotPath || gotAct != "" {
				t.Errorf("left edge of path %v: gotPath=%v gotAct=%q", pt, gotPath, gotAct)
			}
			// Fold chevron right before path must still fold.
			gotPath, gotAct = false, ""
			fp, ok := x.l.ActionPoint(1, "fold")
			if !ok {
				t.Fatal("no fold action point")
			}
			pressAt(x.l, x.h, fp, port.ButtonPrimary, 0, 1)
			if gotPath || gotAct != "fold" {
				t.Errorf("fold point %v: gotPath=%v gotAct=%q", fp, gotPath, gotAct)
			}
		})
	}
}

func TestPathClickEllipsisWideZoomWrap(t *testing.T) {
	sh := wideFakeShaper{asciiW: 8, wideW: 16}
	frameWith := func(l *List, h *nopHost, W, H float32) {
		for range 4 {
			h.invalidations = 0
			c := &recCanvas{}
			l.Frame(h, port.FrameInfo{Size: port.Point{X: W, Y: H}, Scale: 1}, c, sh)
			if h.invalidations == 0 {
				break
			}
		}
	}

	// 1. Ellipsized long path with wide CJK characters (!Wrap, narrow pane).
	t.Run("ellipsized_wide", func(t *testing.T) {
		it := headItem(1, HeadFile,
			HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
			HeadCell{Role: CellDir, Text: "日本語ディレクトリ/", Action: "openFile"},
			HeadCell{Role: CellPath, Text: "とても長いファイル名前テスト.go", Action: "openFile"},
			HeadCell{Role: CellFold, Action: "foldFile"},
		)
		src := &listSrc{snap: &listSnap{items: []Item{it}}}
		l := NewList(src, port.FontSpec{Family: "mono", Size: 13})
		t.Cleanup(l.Close)
		h := &nopHost{}
		var clicks int
		l.OnPathClick = func(_ port.Host, _ ItemID, _ bool) { clicks++ }
		frameWith(l, h, 170, 200)

		rects := l.PathRects(1)
		if len(rects) == 0 {
			t.Fatal("no path rects painted for ellipsized wide path")
		}
		last := rects[len(rects)-1]
		// Inside the painted ellipsis hits; immediately past Max.X (in slack/padding) does NOT.
		pressAt(l, h, port.Point{X: last.Max.X - 0.5, Y: (last.Min.Y + last.Max.Y) / 2}, port.ButtonPrimary, 0, 1)
		if clicks != 1 {
			t.Fatalf("inside ellipsized path: clicks=%d, want 1", clicks)
		}
		pressAt(l, h, port.Point{X: last.Max.X + 0.5, Y: (last.Min.Y + last.Max.Y) / 2}, port.ButtonPrimary, 0, 1)
		if clicks != 1 {
			t.Fatalf("past ellipsized path Max.X (%v): clicks=%d, want 1", last.Max.X, clicks)
		}
		if u := l.UnderAt(port.Point{X: last.Max.X + 0.5, Y: (last.Min.Y + last.Max.Y) / 2}); u.Kind == UnderAction {
			t.Errorf("past ellipsized path is still UnderAction: %+v", u)
		}
	})

	// 2. Wrapped wide path across multiple rows (Wrap: true).
	t.Run("wrapped_wide", func(t *testing.T) {
		it := headItem(1, HeadFile,
			HeadCell{Role: CellDir, Text: "日本語ディレクトリ/", Action: "openFile"},
			HeadCell{Role: CellPath, Text: "長いファイル名テスト.go", Action: "openFile"},
			HeadCell{Role: CellFold, Action: "foldFile"},
		)
		it.Head.Wrap = true
		src := &listSrc{snap: &listSnap{items: []Item{it}}}
		l := NewList(src, port.FontSpec{Family: "mono", Size: 13})
		t.Cleanup(l.Close)
		h := &nopHost{}
		var clicks int
		l.OnPathClick = func(_ port.Host, _ ItemID, _ bool) { clicks++ }
		frameWith(l, h, 140, 240)

		rects := l.PathRects(1)
		if len(rects) < 2 {
			t.Fatalf("expected wrapped path pieces, got %d: %v", len(rects), rects)
		}
		for i, r := range rects {
			before := clicks
			pressAt(l, h, port.Point{X: r.Min.X + 1, Y: (r.Min.Y + r.Max.Y) / 2}, port.ButtonPrimary, 0, 1)
			if clicks != before+1 {
				t.Errorf("piece %d left edge %v did not fire", i, r)
			}
			pressAt(l, h, port.Point{X: r.Max.X - 0.5, Y: (r.Min.Y + r.Max.Y) / 2}, port.ButtonPrimary, 0, 1)
			if clicks != before+2 {
				t.Errorf("piece %d right edge %v did not fire", i, r)
			}
			// Right of last piece on its row must not fire.
			if r.Max.X+2 < 140 && (i+1 == len(rects) || rects[i+1].Min.Y != r.Min.Y) {
				pressAt(l, h, port.Point{X: r.Max.X + 1, Y: (r.Min.Y + r.Max.Y) / 2}, port.ButtonPrimary, 0, 1)
				if clicks != before+2 {
					t.Errorf("piece %d past right edge %v unexpectedly fired", i, r)
				}
			}
		}
	})

	// 3. Zoom: PathRects tracks font size changes accurately.
	t.Run("zoom", func(t *testing.T) {
		it := headItem(1, HeadFile,
			HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
			HeadCell{Role: CellPath, Text: "zoom.go", Action: "openFile"},
			HeadCell{Role: CellFold, Action: "foldFile"},
		)
		src := &listSrc{snap: &listSnap{items: []Item{it}}}
		l := NewList(src, port.FontSpec{Family: "mono", Size: 13})
		t.Cleanup(l.Close)
		h := &nopHost{}
		var clicks int
		l.OnPathClick = func(_ port.Host, _ ItemID, _ bool) { clicks++ }

		var widths []float32
		for _, sz := range []float32{9, 13, 22} {
			th := DefaultTheme(false)
			th.Code.Size = sz
			l.SetTheme(th)
			frameWith(l, h, 500, 200)
			rects := l.PathRects(1)
			if len(rects) != 1 {
				t.Fatalf("size %v: want 1 path rect, got %d", sz, len(rects))
			}
			r := rects[0]
			widths = append(widths, r.Dx())
			before := clicks
			pressAt(l, h, port.Point{X: r.Max.X - 0.5, Y: (r.Min.Y + r.Max.Y) / 2}, port.ButtonPrimary, 0, 1)
			if clicks != before+1 {
				t.Errorf("size %v: inside right edge %v missed", sz, r)
			}
			pressAt(l, h, port.Point{X: r.Max.X + 0.5, Y: (r.Min.Y + r.Max.Y) / 2}, port.ButtonPrimary, 0, 1)
			if clicks != before+1 {
				t.Errorf("size %v: outside right edge %v fired", sz, r)
			}
		}
		if !(widths[0] < widths[1] && widths[1] < widths[2]) {
			t.Errorf("path rect width did not scale with zoom: %v", widths)
		}
	})
}

func makePinList(t *testing.T) (*List, *nopHost, *pinListSnap, func()) {
	t.Helper()
	var buf strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&buf, "line %d alpha beta gamma\n", i)
	}
	mkText := func(id ItemID, card ItemID) Item {
		doc := NewDocument(buf.String(), buffer.Options{})
		return Item{ID: id, Card: card, Kind: TextWindow, EstLines: 12, Text: &TextItem{Doc: doc}}
	}
	items := []Item{
		// File A (index 0): 2 items (cards at 1 and 3)
		headItem(100, HeadFile,
			HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
			HeadCell{Role: CellDir, Text: "pkg/", Action: "openFile"},
			HeadCell{Role: CellPath, Text: "a.go", Action: "openFile"},
			HeadCell{Role: CellDim, Text: "modified"},
			HeadCell{Role: CellFold, Action: "foldFile"},
		),
		headItem(101, HeadItem,
			HeadCell{Role: CellMark, Mark: MarkOpen, Action: "mark"},
			HeadCell{Role: CellPlace, Text: "func First"},
			HeadCell{Role: CellFold, Action: "fold"},
		),
		mkText(102, 101),
		headItem(103, HeadItem,
			HeadCell{Role: CellMark, Mark: MarkOpen, Action: "mark"},
			HeadCell{Role: CellPlace, Text: "func Second"},
			HeadCell{Role: CellFold, Action: "fold"},
		),
		mkText(104, 103),
		// File B (index 5)
		headItem(200, HeadFile,
			HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
			HeadCell{Role: CellDir, Text: "pkg/", Action: "openFile"},
			HeadCell{Role: CellPath, Text: "b.go", Action: "openFile"},
			HeadCell{Role: CellFold, Action: "foldFile"},
		),
		headItem(201, HeadItem,
			HeadCell{Role: CellPlace, Text: "func Third"},
			HeadCell{Role: CellFold, Action: "fold"},
		),
		mkText(202, 201),
	}
	snap := &pinListSnap{
		items: items,
		heads: map[int]int{0: 0, 1: 0, 2: 0, 3: 0, 4: 0, 5: 5, 6: 5, 7: 5},
		cards: map[int]int{1: 1, 2: 1, 3: 3, 4: 3, 6: 6, 7: 6},
	}
	src := &pinListSrc{snap: snap}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	t.Cleanup(l.Close)
	h := &nopHost{}
	l.Event(h, port.FocusEvent{Focused: true})
	frame := func() {
		for range 5 {
			h.invalidations = 0
			c := &recCanvas{}
			l.Frame(h, port.FrameInfo{Size: port.Point{X: 500, Y: 280}, Scale: 1}, c, fakeShaper{W: 8})
			if h.invalidations == 0 {
				break
			}
		}
	}
	frame()
	return l, h, snap, frame
}

func TestPathClickPinnedAndPushUp(t *testing.T) {
	l, h, _, frame := makePinList(t)

	type clickRec struct {
		id     ItemID
		pinned bool
		near   ItemID
	}
	var got []clickRec
	var acts []string
	l.OnPathClick = func(_ port.Host, id ItemID, pinned bool) {
		var near ItemID
		if pinned {
			near, _ = l.NearPin(nil)
		}
		got = append(got, clickRec{id: id, pinned: pinned, near: near})
	}
	l.OnAction = func(_ port.Host, _ ItemID, act string) {
		acts = append(acts, act)
	}

	// Scroll to item 2 (103/104) so File A (100) is pinned and card 103 is pinned or below it.
	l.ScrollToItem(103)
	frame()
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: 40}})
	frame()

	pid, pr, ok := l.PinnedHead()
	if !ok || pid != 100 {
		t.Fatalf("premise: File A not pinned: id=%v ok=%v", pid, ok)
	}
	// Clicking empty right of pinned header MUST do nothing (replaces piece 8 scroll-to-top!).
	rBefore, _ := l.ItemRect(104)
	offPath := port.Point{X: pr.Max.X - 30, Y: (pr.Min.Y + pr.Max.Y) / 2}
	if u := l.UnderAt(offPath); u.Kind != UnderHead || u.Item != 100 {
		t.Errorf("off-path on pin UnderAt = %+v, want UnderHead 100", u)
	}
	pressAt(l, h, offPath, port.ButtonPrimary, 0, 1)
	frame()
	if len(got) != 0 || len(acts) != 0 {
		t.Fatalf("off-path click on pin fired got=%+v acts=%v", got, acts)
	}
	if _, _, stillPinned := l.PinnedHead(); !stillPinned {
		t.Fatal("off-path click on pin scrolled header to top (piece 8 behavior not replaced)")
	}
	rAfter, _ := l.ItemRect(104)
	if rAfter.Min.Y != rBefore.Min.Y {
		t.Errorf("off-path click on pin scrolled: before=%v after=%v", rBefore, rAfter)
	}

	// Clicking path on pinned header fires OnPathClick(100, pinned=true) with NearPin == 103, and does not scroll.
	pRects := l.PathRects(100)
	if len(pRects) != 2 {
		t.Fatalf("pinned File A path rects = %v, want 2", pRects)
	}
	pathPt := port.Point{X: pRects[1].Min.X + 2, Y: (pRects[1].Min.Y + pRects[1].Max.Y) / 2}
	if u := l.UnderAt(pathPt); u.Kind != UnderAction || u.Item != 100 {
		t.Errorf("path on pin UnderAt = %+v, want UnderAction 100", u)
	}
	// Queue a pending ScrollEvent before clicking (click while scrolling): still resolves against painted pin.
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: 6}})
	pressAt(l, h, pathPt, port.ButtonPrimary, 0, 1)
	if len(got) != 1 || got[0].id != 100 || !got[0].pinned || got[0].near != 103 {
		t.Fatalf("pinned path click = %+v, want {id:100 pinned:true near:103}", got)
	}

	// Fold caret and tick box on pin still work.
	frame()
	fp, ok := l.ActionPoint(100, "foldFile")
	if !ok {
		t.Fatal("no foldFile action on pin")
	}
	pressAt(l, h, fp, port.ButtonPrimary, 0, 1)
	if len(acts) != 1 || acts[0] != "foldFile" {
		t.Errorf("pin fold caret fired %v", acts)
	}
	mp, ok := l.ActionPoint(100, "markFile")
	if !ok {
		t.Fatal("no markFile action on pin")
	}
	pressAt(l, h, mp, port.ButtonPrimary, 0, 1)
	if len(acts) != 2 || acts[1] != "markFile" {
		t.Errorf("pin tick box fired %v", acts)
	}

	// Push-up: scroll File B (200) to y = 14 so File A's pin is clipped to [0, 14).
	l.ScrollToItem(200)
	frame()
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: -18}})
	frame()
	pid, pr, ok = l.PinnedHead()
	br, okB := l.ItemRect(200)
	if !ok || pid != 100 || !okB || pr.Max.Y <= 0 || pr.Max.Y != br.Min.Y {
		t.Fatalf("premise: push-up pin=%v %v %v, B=%v %v", pid, pr, ok, br, okB)
	}
	got = nil
	aRects := l.PathRects(100)
	if len(aRects) == 0 {
		t.Fatal("pushed-up pin has no visible path rect")
	}
	// Click inside visible sliver of pushed-up pin A -> hits A (pinned=true).
	pressAt(l, h, port.Point{X: aRects[0].Min.X + 2, Y: pr.Max.Y - 1}, port.ButtonPrimary, 0, 1)
	if len(got) != 1 || got[0].id != 100 || !got[0].pinned {
		t.Fatalf("pushed-up pin sliver click = %+v, want id=100 pinned=true", got)
	}
	// Click on File B's real path below pr.Max.Y -> hits B (pinned=false).
	bRects := l.PathRects(200)
	if len(bRects) == 0 {
		t.Fatal("incoming File B has no path rect")
	}
	pressAt(l, h, port.Point{X: bRects[0].Min.X + 2, Y: (bRects[0].Min.Y + bRects[0].Max.Y) / 2}, port.ButtonPrimary, 0, 1)
	if len(got) != 2 || got[1].id != 200 || got[1].pinned {
		t.Fatalf("incoming File B path click = %+v, want id=200 pinned=false", got)
	}
}

func TestPathClickDoubleClickAndModifiers(t *testing.T) {
	l, h, _, frame := makePinList(t)
	var pathCalls int
	var actCalls int
	var placeCalls int
	var lineCalls int
	l.OnPathClick = func(_ port.Host, _ ItemID, _ bool) { pathCalls++ }
	l.OnAction = func(_ port.Host, _ ItemID, _ string) { actCalls++ }
	l.OnPlaceDouble = func(_ port.Host, _ ItemID) bool { placeCalls++; return true }
	l.OnLineNumDouble = func(_ port.Host, _ ItemID, _ *Editor, _ int) bool { lineCalls++; return true }

	pRects := l.PathRects(100)
	if len(pRects) == 0 {
		t.Fatal("no path rects")
	}
	pt := port.Point{X: pRects[0].Min.X + 2, Y: (pRects[0].Min.Y + pRects[0].Max.Y) / 2}

	// Double-click and triple-click on path: must fire ONCE, never twice.
	pressAt(l, h, pt, port.ButtonPrimary, 0, 1)
	pressAt(l, h, pt, port.ButtonPrimary, 0, 2)
	pressAt(l, h, pt, port.ButtonPrimary, 0, 3)
	if pathCalls != 1 {
		t.Fatalf("double/triple click on real path fired %d times, want 1", pathCalls)
	}

	// Modifiers and non-primary buttons on path, fold, mark, place, line num: all do nothing.
	placeR, ok := l.PlaceRect(101)
	if !ok {
		t.Fatal("no place rect for item 101")
	}
	placePt := port.Point{X: placeR.Min.X + 2, Y: (placeR.Min.Y + placeR.Max.Y) / 2}
	foldPt, _ := l.ActionPoint(100, "foldFile")
	markPt, _ := l.ActionPoint(100, "markFile")
	ed := l.EditorOf(102)
	top, _ := l.TextOrigin(102)
	minX, maxX := ed.LineNumX()
	linePt := port.Point{X: (minX + maxX) / 2, Y: top + 6}

	pathCalls, actCalls, placeCalls, lineCalls = 0, 0, 0, 0
	for _, mods := range []port.Mods{port.ModShift, port.ModCmd, port.ModAlt, port.ModCtrl} {
		pressAt(l, h, pt, port.ButtonPrimary, mods, 1)
		pressAt(l, h, foldPt, port.ButtonPrimary, mods, 1)
		pressAt(l, h, markPt, port.ButtonPrimary, mods, 1)
		pressAt(l, h, placePt, port.ButtonPrimary, mods, 2)
		pressAt(l, h, linePt, port.ButtonPrimary, mods, 2)
	}
	for _, btn := range []port.PointerButton{port.ButtonSecondary, port.ButtonTertiary} {
		pressAt(l, h, pt, btn, 0, 1)
		pressAt(l, h, foldPt, btn, 0, 1)
		pressAt(l, h, markPt, btn, 0, 1)
		pressAt(l, h, placePt, btn, 0, 2)
		pressAt(l, h, linePt, btn, 0, 2)
	}
	if pathCalls != 0 || actCalls != 0 || placeCalls != 0 || lineCalls != 0 {
		t.Fatalf("modifier/non-primary clicks acted: path=%d act=%d place=%d line=%d", pathCalls, actCalls, placeCalls, lineCalls)
	}

	// Same double-click check on pinned header copy.
	l.ScrollToItem(103)
	frame()
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: 40}})
	frame()
	pinRects := l.PathRects(100)
	pinPt := port.Point{X: pinRects[0].Min.X + 2, Y: (pinRects[0].Min.Y + pinRects[0].Max.Y) / 2}
	pressAt(l, h, pinPt, port.ButtonPrimary, 0, 1)
	pressAt(l, h, pinPt, port.ButtonPrimary, 0, 2)
	if pathCalls != 1 {
		t.Fatalf("double click on pinned path fired %d times, want 1", pathCalls)
	}
}

func TestPlaceAndLineNumDoubleClick(t *testing.T) {
	l, h, _, frame := makePinList(t)

	var placed []ItemID
	var lined []struct {
		id   ItemID
		line int
	}
	l.OnPlaceDouble = func(_ port.Host, id ItemID) bool {
		placed = append(placed, id)
		return true
	}
	l.OnLineNumDouble = func(_ port.Host, id ItemID, _ *Editor, line int) bool {
		lined = append(lined, struct {
			id   ItemID
			line int
		}{id, line})
		return true
	}

	// 1. Real HeadItem CellPlace: single click does nothing, double-click fires OnPlaceDouble; UnderAt is UnderHead (not hand).
	pr, ok := l.PlaceRect(101)
	if !ok {
		t.Fatal("no PlaceRect for 101")
	}
	pPt := port.Point{X: pr.Min.X + 4, Y: (pr.Min.Y + pr.Max.Y) / 2}
	if u := l.UnderAt(pPt); u.Kind != UnderHead || u.Item != 101 {
		t.Errorf("CellPlace UnderAt = %+v, want UnderHead 101", u)
	}
	pressAt(l, h, pPt, port.ButtonPrimary, 0, 1)
	if len(placed) != 0 {
		t.Fatalf("single click on CellPlace fired OnPlaceDouble: %v", placed)
	}
	pressAt(l, h, pPt, port.ButtonPrimary, 0, 2)
	if len(placed) != 1 || placed[0] != 101 {
		t.Fatalf("double click on CellPlace = %v, want [101]", placed)
	}
	// Double-click off CellPlace (empty right of HeadItem) does NOT fire OnPlaceDouble.
	pressAt(l, h, port.Point{X: 460, Y: pPt.Y}, port.ButtonPrimary, 0, 1)
	pressAt(l, h, port.Point{X: 460, Y: pPt.Y}, port.ButtonPrimary, 0, 2)
	if len(placed) != 1 {
		t.Fatalf("double click off CellPlace fired OnPlaceDouble: %v", placed)
	}

	// 2. Pinned card HeadItem CellPlace: double-click fires OnPlaceDouble too.
	l.ScrollToItem(103)
	frame()
	l.Event(h, port.ScrollEvent{Delta: port.Point{Y: 40}})
	frame()
	cid, _, ok := l.PinnedCard()
	if !ok || cid != 103 {
		t.Fatalf("premise: card 103 not pinned: %v %v", cid, ok)
	}
	cpr, ok := l.PlaceRect(103)
	if !ok {
		t.Fatal("no PlaceRect for pinned card 103")
	}
	cpPt := port.Point{X: cpr.Min.X + 4, Y: (cpr.Min.Y + cpr.Max.Y) / 2}
	pressAt(l, h, cpPt, port.ButtonPrimary, 0, 1)
	pressAt(l, h, cpPt, port.ButtonPrimary, 0, 2)
	if len(placed) != 2 || placed[1] != 103 {
		t.Fatalf("double click on pinned CellPlace = %v, want [101 103]", placed)
	}

	// 3. Double-click on line number fires OnLineNumDouble; double-click in code selects the word.
	l.ScrollToItem(100)
	frame()
	ed := l.EditorOf(102)
	top, ok := l.TextOrigin(102)
	if !ok || ed == nil {
		t.Fatal("no editor/origin for 102")
	}
	minX, maxX := ed.LineNumX()
	if maxX <= minX {
		t.Fatalf("empty LineNumX: %v..%v", minX, maxX)
	}
	_, rows := ed.PaintedRows()
	if len(rows) < 3 {
		t.Fatalf("too few painted rows: %d", len(rows))
	}
	lnPt := port.Point{X: (minX + maxX) / 2, Y: top + rows[2].Y + 4}
	// Single click on line number does NOT fire OnLineNumDouble.
	pressAt(l, h, lnPt, port.ButtonPrimary, 0, 1)
	if len(lined) != 0 {
		t.Fatalf("single click on line number fired: %+v", lined)
	}
	pressAt(l, h, lnPt, port.ButtonPrimary, 0, 2)
	if len(lined) != 1 || lined[0].id != 102 || lined[0].line != rows[2].Line {
		t.Fatalf("double click on line number = %+v, want id=102 line=%d", lined, rows[2].Line)
	}

	// Double-click in code still selects the word and does NOT fire OnLineNumDouble.
	codePt := port.Point{X: maxX + 40, Y: top + rows[0].Y + 4}
	pressAt(l, h, codePt, port.ButtonPrimary, 0, 1)
	pressAt(l, h, codePt, port.ButtonPrimary, 0, 2)
	if len(lined) != 1 {
		t.Fatalf("double click in code fired OnLineNumDouble: %+v", lined)
	}
	sel := ed.Selections().Main()
	if sel.Empty() {
		t.Fatal("double click in code did not select a word")
	}
}

func TestPathClickLoadingItemHeaderWorksTextNoHover(t *testing.T) {
	doc := NewDocument("package a\n\nfunc Foo() int {\n\treturn 42\n}\n", buffer.Options{})
	fh := headItem(1, HeadFile,
		HeadCell{Role: CellMark, Mark: MarkOpen, Action: "markFile"},
		HeadCell{Role: CellDir, Text: "pkg/", Action: "openFile"},
		HeadCell{Role: CellPath, Text: "load.go", Action: "openFile"},
		HeadCell{Role: CellFold, Action: "foldFile"},
	)
	tx := Item{
		ID:       2,
		Kind:     TextWindow,
		EstLines: 5,
		Text: &TextItem{
			Doc:     doc,
			Path:    "pkg/load.go",
			Loading: func(*buffer.Snapshot, int, int) bool { return true },
		},
	}
	x := newListHarness(t, fh, tx)
	var opened []ItemID
	var lined int
	x.l.OnPathClick = func(_ port.Host, id ItemID, _ bool) { opened = append(opened, id) }
	x.l.OnLineNumDouble = func(_ port.Host, _ ItemID, _ *Editor, _ int) bool { lined++; return true }
	x.frame()

	// Header path still works when its text item is loading.
	prs := x.l.PathRects(1)
	if len(prs) != 2 {
		t.Fatalf("want 2 path rects on loading file header, got %d", len(prs))
	}
	hp := port.Point{X: (prs[1].Min.X + prs[1].Max.X) / 2, Y: (prs[1].Min.Y + prs[1].Max.Y) / 2}
	if u := x.l.UnderAt(hp); u.Kind != UnderAction || u.Action != "openFile" {
		t.Errorf("UnderAt(header path) = %+v, want UnderAction openFile", u)
	}
	if _, _, _, ok := x.l.TextAt(hp); ok {
		t.Error("TextAt(header path) = true, want false")
	}
	pressAt(x.l, x.h, hp, port.ButtonPrimary, 0, 1)
	if len(opened) != 1 || opened[0] != 1 {
		t.Fatalf("path click on loading item's header opened %v, want [1]", opened)
	}

	// Loading item's text takes no hover (UnderAt == Under{}, TextAt == false) and no press.
	tr, ok := x.l.ItemRect(2)
	if !ok {
		t.Fatal("premise: loading item 2 not in ItemRect")
	}
	tp := port.Point{X: tr.Min.X + 80, Y: (tr.Min.Y + tr.Max.Y) / 2}
	if hit, headID, pn := x.l.headHitAt(tp); hit != nil || headID != 0 || pn != nil {
		t.Errorf("headHitAt(loading text) = (%v, %v, %v), want zero", hit, headID, pn)
	}
	if u := x.l.UnderAt(tp); u.Kind != UnderNothing {
		t.Errorf("UnderAt(loading text) = %+v, want UnderNothing", u)
	}
	if _, _, _, ok := x.l.TextAt(tp); ok {
		t.Error("TextAt(loading text) = true, want false (no cmd-hover)")
	}
	pressAt(x.l, x.h, tp, port.ButtonPrimary, 0, 2)
	if lined != 0 {
		t.Errorf("double-click on loading text fired OnLineNumDouble %d times", lined)
	}
}

func TestPathClickHeadFileRestOnlyBlockedWithOnPathClick(t *testing.T) {
	// Git's file list uses HeadFile rows with OnHeadPress and no OnPathClick:
	// pressing anywhere on the row must still reach OnHeadPress.
	gitRow := headItem(1, HeadFile,
		HeadCell{Role: CellDir, Text: "docs/"},
		HeadCell{Role: CellPath, Text: "guide.md"},
		HeadCell{Role: CellDim, Text: "modified"},
	)
	xg := newListHarness(t, gitRow)
	var gitPressed []ItemID
	xg.l.OnHeadPress = func(_ port.Host, id ItemID) bool { gitPressed = append(gitPressed, id); return true }
	xg.frame()
	gr, ok := xg.l.ItemRect(1)
	if !ok {
		t.Fatal("premise: git row not painted")
	}
	pressAt(xg.l, xg.h, port.Point{X: gr.Min.X + 20, Y: (gr.Min.Y + gr.Max.Y) / 2}, port.ButtonPrimary, 0, 1)
	if len(gitPressed) != 1 || gitPressed[0] != 1 {
		t.Fatalf("HeadFile without OnPathClick: OnHeadPress got %v, want [1]", gitPressed)
	}

	// Review/results/tours set OnPathClick: rest of HeadFile must not reach
	// OnHeadPress or OnHeadDouble.
	revRow := headItem(2, HeadFile,
		HeadCell{Role: CellDir, Text: "docs/", Action: "openFile"},
		HeadCell{Role: CellPath, Text: "guide.md", Action: "openFile"},
		HeadCell{Role: CellDim, Text: "modified"},
	)
	xr := newListHarness(t, revRow)
	var revPath, revPress, revDouble int
	xr.l.OnPathClick = func(_ port.Host, _ ItemID, _ bool) { revPath++ }
	xr.l.OnHeadPress = func(_ port.Host, _ ItemID) bool { revPress++; return true }
	xr.l.OnHeadDouble = func(_ port.Host, _ ItemID) bool { revDouble++; return true }
	xr.frame()
	rr, ok := xr.l.ItemRect(2)
	if !ok {
		t.Fatal("premise: review row not painted")
	}
	restPt := port.Point{X: rr.Max.X - 24, Y: (rr.Min.Y + rr.Max.Y) / 2}
	pressAt(xr.l, xr.h, restPt, port.ButtonPrimary, 0, 1)
	pressAt(xr.l, xr.h, restPt, port.ButtonPrimary, 0, 2)
	if revPath != 0 || revPress != 0 || revDouble != 0 {
		t.Fatalf("HeadFile rest with OnPathClick fired path=%d press=%d double=%d, want all 0", revPath, revPress, revDouble)
	}
}
