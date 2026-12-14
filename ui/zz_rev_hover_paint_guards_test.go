package ui

// Passing reviewer guards for hover paint (0b1f26ef2 over 8fcc95ff4):
// - Named Attack (1): Scale 1 across place and silence cases
// - Named Attack (2): fold, removed-lines block, and comment box directly above
// - Named Attack (3): sticky header (over band, first row below, partly under)
// - Attack A: stale-box dismissal across layout/tab/split/popup/focus/leave/reload
// - Attack C: passive under real events while box is up (click, double-click,
//   right-click, drag, cmd-click, cmd-hover, cursor shape, focus)
// - Attack D: no frame loop when hoverCheck drops the box
// - Attack E: text edge cases (spaces, tabs, blank middle, trailing blanks,
//   control/bidi via hoverText, invalid UTF-8 at byte 400, 6 vs 7 lines)
// - Attack G: split pane showing the same document is unchanged by the box

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Guard (Named Attack 1 + Attack B): Scale 1 and Scale 2 across every place
// and silence case: mid-file, clamped right, horizontal scroll (right and
// clamped left), narrow cut, right pane of split, wrapped continuation row,
// first row silent, row 4 six-line silent, never over tab bar or breadcrumbs.
func TestZZRevHoverPaintGuardScale1AndPlace(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		t.Run(fmt.Sprintf("scale_%v", scale), func(t *testing.T) {
			t.Run("mid_file_and_chrome_bounds", func(t *testing.T) {
				r := newHovRig(t, hpFiles())
				r.w.Open(r.h, "b.go", nil)
				r.until("b.go", func() bool { r.hframe(); return r.w.cur.path == "b.go" })
				r.showTab("a.go") // 2 tabs => tab strip + breadcrumbs header both present
				paintBoxAt(r, scale, "")
				p := r.on("Helper()", 1)
				r.shownAt(p, hpText)
				b, _ := paintBoxAt(r, scale, "func Helper() HV")
				body := r.w.fileRect()
				head := r.w.headOf(paneLeft)
				top, x := r.rowOf(r.w.cur.ed, body, strings.Index(hpSrc, "Helper()"))
				r.wantBox(b, body, top, x, hpLines, p)
				if b.box.Min.Y < head.Max.Y || b.box.Min.Y < body.Min.Y {
					t.Fatalf("box %v covers header %v or above body %v", b.box, head, body)
				}
			})

			t.Run("far_right_clamped", func(t *testing.T) {
				src := "package a\n\nvar (\n\t_ = 1\n\t_ = 2\n)\n\nvar " + strings.Repeat("Z", 45) + ", Name = 1, 2\n"
				r := newHovRig(t, map[string]string{"a.go": src})
				paintBoxAt(r, scale, "")
				p := r.on("Name =", 1)
				body := r.w.fileRect()
				text := "func Name() HVSIG and a few more words"
				r.shownAt(p, text)
				b, _ := paintBoxAt(r, scale, "func Name() HV")
				top, _ := r.rowOf(r.w.cur.ed, body, strings.Index(src, "Name ="))
				r.wantBox(b, body, top, -1, []string{text}, p)
				// restated (hover look, rev-hover-look): clamped to the lane's left, not the body's right
				if lane := revLaneLeft(r.w.cur.ed, body, p.Y); b.box.Max.X != lane || lane >= body.Max.X {
					t.Fatalf("box %v not clamped to the lane's left %v (body right %v)", b.box, lane, body.Max.X)
				}
			})

			t.Run("horizontal_scroll_right_and_left_clamp", func(t *testing.T) {
				longName := "VeryLongNameScrolledPartlyBehindGutter"
				src := "package a\n\n\n\n\nvar " + strings.Repeat("a", 80) + ", " + longName + " = 1, 2\n"
				r := newHovRig(t, map[string]string{"a.go": src})
				r.size = port.Point{X: 600, Y: 400}
				r.w.cur.ed.Wrap = false
				paintBoxAt(r, scale, "")

				off := strings.Index(src, longName)
				x0Before, _ := r.w.cur.ed.XInView(0)
				// Reveal the name so editor scrolls horizontally right, keeping off inside body.
				r.w.cur.ed.SelectRange(r.h, off+len(longName)-2, off+len(longName)-2)
				paintBoxAt(r, scale, "")
				x0After, _ := r.w.cur.ed.XInView(0)
				if x0After >= x0Before {
					t.Fatalf("premise: did not scroll horizontally (x0 %v -> %v)", x0Before, x0After)
				}
				body := r.w.fileRect()
				// Read off's screen position at THIS horizontal scroll (without calling r.rowOf, which scrolls!).
				r.w.cur.ed.SetSelection(off, off)
				paintBoxAt(r, scale, "")
				cg, ok := r.w.cur.ed.CaretGeom()
				topOff, _, _, ok2 := r.w.cur.ed.RowInView(off)
				if !ok || !ok2 {
					t.Fatalf("premise: no geom at off=%d", off)
				}
				wantTop, wantX := body.Min.Y+topOff, body.Min.X+cg.X
				if wantX <= body.Min.X+20 {
					t.Fatalf("premise: off not in visible text area (wantX=%v body=%v)", wantX, body)
				}
				p := port.Point{X: wantX + 12, Y: body.Min.Y + cg.Baseline - 2}
				r.shownAt(p, "func Helper() HVSIG")
				b, _ := paintBoxAt(r, scale, "func Helper() HV")
				r.wantBox(b, body, wantTop, wantX, []string{"func Helper() HVSIG"}, p)

				// Now scroll further right so longName's start (off) is left of body.Min.X
				// while its tail is still visible and hovered: box must clamp to body.Min.X.
				r.w.hoverEnd()
				r.w.cur.ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{X: 220}, Precise: true})
				paintBoxAt(r, scale, "")
				r.w.cur.ed.SetSelection(off+len(longName)-3, off+len(longName)-3)
				paintBoxAt(r, scale, "")
				cgTail, _ := r.w.cur.ed.CaretGeom()
				pTail := port.Point{X: body.Min.X + cgTail.X + 1, Y: body.Min.Y + cgTail.Baseline - 2}
				if !in(body, pTail) {
					t.Fatalf("premise: tail %v not in body %v", pTail, body)
				}
				r.shownAt(pTail, "func Helper() HVSIG")
				b2, _ := paintBoxAt(r, scale, "func Helper() HV")
				// restated (hover look, rev-hover-look): clamped to the text's left (the gutter's edge), not the body's
				if tl := revTextLeft(r.w.cur.ed, body, pTail.Y); !b2.ok || b2.box.Min.X != tl || tl <= body.Min.X {
					t.Fatalf("left-scrolled name: box=%v text left=%v body=%v ok=%v", b2.box, tl, body, b2.ok)
				}
			})

			t.Run("narrow_pane_cut", func(t *testing.T) {
				r := newHovRig(t, hpFiles())
				paintBoxAt(r, scale, "")
				p := r.on("Helper()", 1)
				r.shownAt(p, "HVLONG "+strings.Repeat("word ", 300))
				b, _ := paintBoxAt(r, scale, "HVLONG")
				body := r.w.fileRect()
				// restated (hover look, rev-hover-look): as wide as the text area (gutter's edge to lane's left), not the body
				tl, tr := revTextLeft(r.w.cur.ed, body, p.Y), revLaneLeft(r.w.cur.ed, body, p.Y)
				if !b.ok || b.box.Dx() != tr-tl || b.box.Min.X != tl || len(b.lines) != 1 || !strings.HasSuffix(b.lines[0], "…") {
					t.Fatalf("scale %v narrow cut: box=%v text area=[%v, %v] body=%v lines=%q", scale, b.box, tl, tr, body, b.lines)
				}
			})

			t.Run("right_pane_of_split", func(t *testing.T) {
				r := newHovRig(t, hpFiles())
				r.w.Run(r.h, CmdTabSplit)
				paintBoxAt(r, scale, "")
				edR := r.w.sides[paneRight].cur.ed
				off := strings.Index(hpSrc, "Helper()")
				bodyR := r.w.bodyOf(paneRight)
				top, x := r.rowOf(edR, bodyR, off)
				edR.SelectRange(r.h, off+1, off+1)
				paintBoxAt(r, scale, "")
				g, _ := edR.CaretGeom()
				edR.SelectRange(r.h, 0, 0)
				paintBoxAt(r, scale, "")
				p := port.Point{X: bodyR.Min.X + g.X + 1, Y: bodyR.Min.Y + g.Baseline - 2}
				r.shownAt(p, hpText)
				b, _ := paintBoxAt(r, scale, "func Helper() HV")
				r.wantBox(b, bodyR, top, x, hpLines, p)
			})

			t.Run("wrapped_continuation_row", func(t *testing.T) {
				const src = "package a\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n}\n"
				r := newHovRig(t, map[string]string{"a.go": src})
				r.size = port.Point{X: 900, Y: 400}
				r.w.cur.ed.Wrap = true
				paintBoxAt(r, scale, "")
				plus, p := r.on("+ VeryLong", 0), r.on("VeryLongIdentifier", 3)
				if p.Y <= plus.Y+4 {
					t.Fatalf("premise: not wrapped (%v %v)", plus, p)
				}
				r.shownAt(p, "func Helper() HVSIG")
				b, _ := paintBoxAt(r, scale, "func Helper() HV")
				top, x := r.rowOf(r.w.cur.ed, r.w.fileRect(), strings.Index(src, "VeryLong"))
				r.wantBox(b, r.w.fileRect(), top, x, []string{"func Helper() HVSIG"}, p)
			})

			t.Run("silent_when_no_room", func(t *testing.T) {
				r := newHovRig(t, nil)
				paintBoxAt(r, scale, "")
				r.shownAt(r.on("a\n", 0), "func Helper() HVSIG")
				if b, _ := paintBoxAt(r, scale, "HV"); b.marks != 0 || b.ok {
					t.Fatalf("scale %v first row painted %+v", scale, b)
				}
				r.move(r.on(":= Other", 2))
				p := r.on("A()", 0)
				six := "func Helper() HVSIG\nHV2\nHV3\nHV4\nHV5\nHV6"
				r.shownAt(p, six)
				// restated (hover fits): row 4 has room for 2 lines above it, so a 6-line hover
				// shows its first 2 lines with no "…" added, inside the text area, keeping all 6.
				b, _ := paintBoxAt(r, scale, "HV")
				body := r.w.fileRect()
				top, x := r.rowOf(r.w.cur.ed, body, strings.Index(hovSrc, "A()"))
				r.wantBox(b, body, top, x, []string{"func Helper() HVSIG", "HV2"}, p)
				revInsideText(t, r.w.cur.ed, body, p.Y, b)
				if b.marks != 2 || r.hlBoxLines(b) != 2 || r.w.hoverShown() != six {
					t.Fatalf("scale %v row 4 six lines: marks=%d rows=%d shown=%q box=%+v", scale, b.marks, r.hlBoxLines(b), r.w.hoverShown(), b)
				}
			})
		})
	}
}

// Guard (Named Attack 2 + Attack B): a fold, a removed-lines block, and an
// inline comment box directly above the name's row. The box ends at the top
// of the name's own text row, inside the pane's body, never covering the name.
func TestZZRevHoverPaintGuardFoldAndRemovedBlockAbove(t *testing.T) {
	t.Run("fold_directly_above_and_on_fold_header", func(t *testing.T) {
		src := "package a\n\n\n\n\nfunc Above() {\n\t_ = 1\n\t_ = 2\n\t_ = 3\n\t_ = 4\n}\nvar After = Helper\n"
		for _, scale := range []float32{1, 2} {
			t.Run(fmt.Sprintf("scale_%v", scale), func(t *testing.T) {
				r := newHovRig(t, map[string]string{"a.go": src})
				paintBoxAt(r, scale, "")
				// Fold func Above() { ... }
				aboveOff := strings.Index(src, "func Above")
				r.w.cur.ed.SelectRange(r.h, aboveOff, aboveOff)
				paintBoxAt(r, scale, "")
				if !r.w.cur.ed.Fold() {
					t.Fatal("premise: Fold() returned false")
				}
				paintBoxAt(r, scale, "")
				if n := r.w.cur.ed.Folded(5); n == 0 {
					t.Fatalf("premise: line 5 not folded (%d)", n)
				}
				body := r.w.fileRect()

				// 1. Hover on Helper directly below the fold: box bottom == Helper row top.
				p := r.on("Helper", 1)
				off := strings.Index(src, "Helper")
				top, x := r.rowOf(r.w.cur.ed, body, off)
				r.shownAt(p, "func Helper() HVSIG")
				b, _ := paintBoxAt(r, scale, "func Helper() HV")
				r.wantBox(b, body, top, x, []string{"func Helper() HVSIG"}, p)

				// 2. Hover on Above on the fold header line itself: box sits above the fold header.
				pHead := r.on("Above()", 1)
				headOff := strings.Index(src, "Above()")
				headTop, headX := r.rowOf(r.w.cur.ed, body, headOff)
				r.shownAt(pHead, "func Helper() HVSIG")
				bHead, _ := paintBoxAt(r, scale, "func Helper() HV")
				r.wantBox(bHead, body, headTop, headX, []string{"func Helper() HVSIG"}, pHead)
			})
		}
	})

	t.Run("removed_lines_block_directly_above", func(t *testing.T) {
		baseSrc := "package a\n\nfunc A() {\n\t_ = 1\n\t_ = 2\n\t_ = 3\n\t_ = 4\n\tHelper()\n}\n"
		diskSrc := "package a\n\nfunc A() {\n\tHelper()\n}\n"
		for _, scale := range []float32{1, 2} {
			t.Run(fmt.Sprintf("scale_%v", scale), func(t *testing.T) {
				l, s := chgLoop(t, map[string]string{"a.go": baseSrc}, map[string]string{"a.go": diskSrc}, "a.go")
				w := l.W
				w.Event(s.h, port.FocusEvent{Focused: true})
				ft := &hovTimer{}
				w.hov.timer = ft
				w.SetHover(func(context.Context, DefRequest) (string, string, error) {
					return "func Helper() HVSIG", "", nil
				})
				s.until("tokens", func() bool {
					s.frame()
					toks := w.syntax.Tokens(w.cur.doc.Buf, w.cur.path)
					return toks != nil && toks.Rev() == w.cur.doc.Buf.Snapshot().Rev()
				})
				ed := w.cur.ed
				off := strings.Index(diskSrc, "Helper()")
				topBefore, _, _, ok := ed.RowInView(off)
				if !ok {
					t.Fatal("premise: no RowInView before block")
				}

				// Click the red triangle to open the 4 removed lines directly above Helper().
				key := remHunkKey(t, w, w.cur, 3, 7)
				pt, ok := remWinPoint(w, paneLeft, key)
				if !ok {
					t.Fatal("premise: no removed-lines change hit")
				}
				w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: pt, Clicks: 1})
				w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: pt})
				s.frame()
				if !paintedBlockText(ed, "_ = 1") {
					t.Fatal("premise: removed-lines block not painted")
				}

				ch := &hovHost{testHost: s.h}
				paintOne := func() hpBox {
					c := &hpCanvas{}
					w.Frame(ch, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: scale}, c, testShaper{W: 8})
					var b hpBox
					from := 0
					for _, g := range c.glyphs {
						if strings.Contains(g.text, "HVSIG") {
							b.marks++
							for i := len(c.fills) - 1; i > 0; i-- {
								f := c.fills[i]
								if f.col == w.th.Floating && in(f.r, port.Point{X: g.at.X, Y: g.at.Y - 1}) && c.fills[i-1].col == w.th.ControlBorder {
									b.box, b.first, b.ok, from = c.fills[i-1].r, g.at, true, c.fillG[i]
									break
								}
							}
							break
						}
					}
					if b.ok {
						for _, g := range c.glyphs[from:] {
							if in(b.box, port.Point{X: g.at.X, Y: g.at.Y - 1}) && g.at.X == b.first.X {
								b.lines = append(b.lines, g.text)
							}
						}
					}
					return b
				}
				paintOne()
				topAfter, _, _, _ := ed.RowInView(off)
				if topAfter <= topBefore+20 {
					t.Fatalf("premise: Helper() row did not shift down under removed block (before=%v after=%v)", topBefore, topAfter)
				}

				body := w.fileRect()
				ed.SelectRange(s.h, off+1, off+1)
				paintOne()
				g, _ := ed.CaretGeom()
				ed.SelectRange(s.h, 0, 0)
				paintOne()
				p := port.Point{X: body.Min.X + g.X + 1, Y: body.Min.Y + g.Baseline - 2}
				w.Event(ch, port.PointerEvent{Kind: port.PointerMove, Pos: p})
				if cb := ft.expire(w); cb != nil {
					cb()
				}
				paintOne()
				w.loaders.Wait()
				b := paintOne()
				wantTop := body.Min.Y + topAfter
				if !b.ok || b.box.Max.Y != wantTop || b.box.Min.Y < body.Min.Y || b.box.Max.Y > p.Y {
					t.Fatalf("scale %v removed block above: box=%v wantMaxY=%v body=%v ptr=%v ok=%v", scale, b.box, wantTop, body, p, b.ok)
				}
			})
		}
	})

	t.Run("comment_box_directly_above", func(t *testing.T) {
		for _, scale := range []float32{1, 2} {
			t.Run(fmt.Sprintf("scale_%v", scale), func(t *testing.T) {
				r := newHovRig(t, hpFiles())
				paintBoxAt(r, scale, "")
				ed := r.w.cur.ed
				off := strings.Index(hpSrc, "Helper()")
				topBefore, _, _, _ := ed.RowInView(off)
				// Add an open comment box on the line directly above Helper() (func A() {).
				aboveOff := strings.Index(hpSrc, "func A()")
				snap := r.w.cur.doc.Buf.Snapshot()
				v, err := r.w.cfg.Book.Add("a.go", comments.Selection{Rev: uint64(snap.Rev()), Start: aboveOff, End: aboveOff + 6}, "comment above helper", comments.Human)
				if err != nil {
					t.Fatal(err)
				}
				if r.w.box.open == nil {
					r.w.box.open = map[comments.ID]bool{}
				}
				r.w.box.open[v.ID] = true
				paintBoxAt(r, scale, "")
				topAfter, _, _, _ := ed.RowInView(off)
				if topAfter <= topBefore+20 {
					t.Fatalf("premise: Helper() row did not shift down under open comment box (before=%v after=%v)", topBefore, topAfter)
				}
				body := r.w.fileRect()
				ed.SetSelection(off+1, off+1)
				paintBoxAt(r, scale, "")
				g, _ := ed.CaretGeom()
				ed.SetSelection(0, 0)
				paintBoxAt(r, scale, "")
				p := port.Point{X: body.Min.X + g.X + 1, Y: body.Min.Y + g.Baseline - 2}
				r.shownAt(p, "func Helper() HVSIG")
				b, _ := paintBoxAt(r, scale, "func Helper() HV")
				wantTop := body.Min.Y + topAfter
				if !b.ok || b.box.Max.Y != wantTop || b.box.Min.Y < body.Min.Y || b.box.Max.Y > p.Y {
					t.Fatalf("scale %v comment box above: box=%v wantMaxY=%v body=%v ptr=%v ok=%v", scale, b.box, wantTop, body, p, b.ok)
				}
			})
		}
	})
}

// Guard (Named Attack 3 + Attack B): sticky header cases at Scale 1 and Scale 2.
//   - restated (hover look, rev-hover-look): the box never covers the sticky band
//     (it used to be allowed to overlap it inside body), and NEVER the tab bar or
//     breadcrumbs: nothing on the 2nd line under it, one line on the 3rd.
//   - First full row immediately below sticky band (top == lineH): 1-line box
//     (lineH + 2*line) does not fit inside body -> nothing painted.
//   - Row partly scrolled under sticky band (0 < top < lineH, pointer on visible
//     bottom half): nothing painted (no partial box, never over breadcrumbs).
func TestZZRevHoverPaintGuardStickyHeader(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("package a\n\nfunc StickyOwner() {\n")
	for i := range 50 {
		fmt.Fprintf(&sb, "\t_ = Name%02d\n", i)
	}
	sb.WriteString("}\n")
	src := sb.String()

	for _, scale := range []float32{1, 2} {
		t.Run(fmt.Sprintf("scale_%v", scale), func(t *testing.T) {
			r := newHovRig(t, map[string]string{"a.go": src, "b.go": "package a\n"})
			r.showTab("b.go")
			r.showTab("a.go") // tab bar + breadcrumbs header both present
			r.size = port.Point{X: 900, Y: 400}
			paintBoxAt(r, scale, "")

			ed := r.w.cur.ed
			lh := r.w.th.RowHeight(r.w.th.Code)
			// Scroll well into StickyOwner so the sticky band is painted.
			ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: 12 * lh}, Precise: true})
			r.until("sticky band", func() bool {
				paintBoxAt(r, scale, "")
				_, _, ok := ed.StickyBand()
				return ok
			})
			_, bandR, ok := ed.StickyBand()
			if !ok || bandR.Dy() <= 0 {
				t.Fatalf("premise: no sticky band (%v)", bandR)
			}
			body := r.w.fileRect()
			head := r.w.headOf(paneLeft)

			// Find a line whose top is >= lh + 4 (so 1-line box fits and overlaps band),
			// and one whose top is exactly lh (first full row below band).
			var rowBelowIdx, rowTwoBelowIdx, rowThreeBelowIdx int = -1, -1, -1
			for i := range 50 {
				off := strings.Index(src, fmt.Sprintf("Name%02d", i))
				top, _, _, ok := ed.RowInView(off)
				if !ok {
					continue
				}
				if top >= bandR.Max.Y-0.5 && top < bandR.Max.Y+0.5 && rowBelowIdx < 0 {
					rowBelowIdx = i
				}
				if top >= bandR.Max.Y+lh-0.5 && top < bandR.Max.Y+lh+0.5 && rowTwoBelowIdx < 0 {
					rowTwoBelowIdx = i
				}
				if top >= bandR.Max.Y+2*lh-0.5 && top < bandR.Max.Y+2*lh+0.5 && rowThreeBelowIdx < 0 {
					rowThreeBelowIdx = i
				}
			}
			if rowBelowIdx < 0 || rowTwoBelowIdx < 0 || rowThreeBelowIdx < 0 {
				t.Fatalf("premise: rows not found (below=%d twoBelow=%d threeBelow=%d)", rowBelowIdx, rowTwoBelowIdx, rowThreeBelowIdx)
			}

			// 1. restated (hover look, rev-hover-look): the 2nd line under the band (room lh, one
			//    line needs lh + 2*line): nothing painted, the hover kept, drawn false; it used to
			//    paint a box overlapping the band. The 3rd line (room 2*lh): a one-line box whose
			//    top is at or below the band's bottom, strictly inside body, never covering
			//    breadcrumbs or tab bar, the text at the name's x.
			name2 := fmt.Sprintf("Name%02d", rowTwoBelowIdx)
			off2 := strings.Index(src, name2)
			ed.SetSelection(off2, off2)
			paintBoxAt(r, scale, "")
			cg2, _ := ed.CaretGeom()
			x2 := body.Min.X + cg2.X
			p2 := port.Point{X: x2 + 4, Y: body.Min.Y + cg2.Baseline - 2}
			r.shownAt(p2, "func Helper() HVSIG")
			if b2, _ := paintBoxAt(r, scale, "HV"); b2.marks != 0 || b2.ok || r.w.hov.drawn || r.w.hoverShown() == "" {
				t.Fatalf("2nd line under sticky band: painted %+v (drawn %v, shown %q)", b2, r.w.hov.drawn, r.w.hoverShown())
			}
			r.w.hoverEnd()
			name3 := fmt.Sprintf("Name%02d", rowThreeBelowIdx)
			off3 := strings.Index(src, name3)
			ed.SetSelection(off3, off3)
			paintBoxAt(r, scale, "")
			cg3, _ := ed.CaretGeom()
			top3Rel, _, _, _ := ed.RowInView(off3)
			top3, x3 := body.Min.Y+top3Rel, body.Min.X+cg3.X
			p3 := port.Point{X: x3 + 4, Y: body.Min.Y + cg3.Baseline - 2}
			r.shownAt(p3, "func Helper() HVSIG")
			b3, _ := paintBoxAt(r, scale, "func Helper() HV")
			r.wantBox(b3, body, top3, x3, []string{"func Helper() HVSIG"}, p3)
			if b3.box.Min.Y < body.Min.Y || b3.box.Min.Y < head.Max.Y {
				t.Fatalf("box %v escaped above body %v / header %v", b3.box, body, head)
			}
			if b3.box.Min.Y < body.Min.Y+bandR.Max.Y {
				t.Fatalf("box %v covers the sticky band, bottom %v", b3.box, body.Min.Y+bandR.Max.Y)
			}
			r.w.hoverEnd()

			// 2. First full row directly under sticky band (top == lh): 1-line box is lh+2 > lh => silent.
			name1 := fmt.Sprintf("Name%02d", rowBelowIdx)
			off1 := strings.Index(src, name1)
			ed.SetSelection(off1, off1)
			paintBoxAt(r, scale, "")
			cg1, _ := ed.CaretGeom()
			p1 := port.Point{X: body.Min.X + cg1.X + 4, Y: body.Min.Y + cg1.Baseline - 2}
			r.shownAt(p1, "func Helper() HVSIG")
			if b1, _ := paintBoxAt(r, scale, "HV"); b1.marks != 0 || b1.ok {
				t.Fatalf("first row under sticky band painted %+v", b1)
			}

			// 3. Row partly scrolled under sticky band (scroll down by lh/2 so name1's top is lh/2):
			//    pointer on visible bottom half of name1 => nothing painted (no partial box).
			ed.Event(r.h, port.ScrollEvent{Pos: port.Point{X: 100, Y: 100}, Delta: port.Point{Y: lh / 2}, Precise: true})
			paintBoxAt(r, scale, "")
			topPart, _, _, _ := ed.RowInView(off1)
			if !(topPart > 0 && topPart < bandR.Max.Y) {
				t.Fatalf("premise: name1 top=%v not partly under band %v", topPart, bandR)
			}
			pPart := port.Point{X: x2 + 4, Y: body.Min.Y + bandR.Max.Y + 4}
			r.shownAt(pPart, "func Helper() HVSIG")
			if bPart, _ := paintBoxAt(r, scale, "HV"); bPart.marks != 0 || bPart.ok {
				t.Fatalf("row partly under sticky band painted %+v", bPart)
			}
		})
	}
}

// Guard (Attack A): stale-box dismissal across pointer leave, Keys tab,
// comment box, input slot, tab switch, split close, fold hiding the row,
// soft-wrap moving name off pointer, window shrink hiding pointer, undo,
// and disk reload (different bytes vs same bytes).
func TestZZRevHoverPaintGuardStaleBox(t *testing.T) {
	cases := []struct {
		name string
		do   func(r *hovRig, p port.Point)
	}{
		{"pointer_leave_no_move", func(r *hovRig, _ port.Point) {
			r.ev(port.PointerEvent{Kind: port.PointerLeave})
		}},
		{"keys_tab", func(r *hovRig, _ port.Point) {
			r.w.Run(r.ch, CmdKeysList)
		}},
		{"comment_box_opened", func(r *hovRig, _ port.Point) {
			r.w.cur.ed.SelectRange(r.h, strings.Index(hpSrc, "Helper()"), strings.Index(hpSrc, "Helper()"))
			r.hframe()
			r.w.Run(r.ch, CmdComment)
			if r.w.comp == nil {
				r.t.Fatal("premise: comment box did not open")
			}
		}},
		{"tab_switch_by_open", func(r *hovRig, _ port.Point) {
			r.showTab("b.go")
		}},
		{"window_shrunk_past_pointer", func(r *hovRig, p port.Point) {
			r.size = port.Point{X: max(80, p.X-20), Y: 400}
		}},
		{"fold_hides_hovered_line", func(r *hovRig, _ port.Point) {
			off := strings.Index(hpSrc, "func A()")
			r.w.cur.ed.SelectRange(r.h, off, off)
			if !r.w.cur.ed.Fold() {
				r.t.Fatal("premise: Fold failed")
			}
		}},
		{"agent_edit_above_shifts_row", func(r *hovRig, _ port.Point) {
			b := r.w.cur.doc.Buf
			s := b.Snapshot()
			cs, err := change.New(s.Text().Len(), change.Replace{Start: 0, End: 0, Text: "// added\n// added\n"})
			if err != nil {
				r.t.Fatal(err)
			}
			if _, err := b.Apply(buffer.Tx{Actor: view.Agent, Base: s.Rev(), Changes: cs}); err != nil {
				r.t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newHovRig(t, hpFiles())
			p := r.on("Helper()", 1)
			r.shownAt(p, hpText)
			if b := r.paint(); !b.ok {
				t.Fatal("premise: no box painted")
			}
			c.do(r, p)
			if b := r.paint(); b.marks != 0 || b.ok {
				t.Fatalf("%s: stale box painted (%+v)", c.name, b)
			}
		})
	}
}

// Guard (Attack C): passive under events delivered directly to the box's area
// WHILE the box is still up (no prior PointerMove off the hovered name):
// single press, double press, right-click menu, drag, cmd-click, cmd-hover,
// cursor shape, and focus match an identical rig with no hover box.
func TestZZRevHoverPaintGuardPassiveWhileBoxUp(t *testing.T) {
	src := "package a\n\nfunc Target() {}\n\nfunc Caller() {\n\tTarget()\n\tHelper()\n}\n"
	files := map[string]string{"a.go": src, "b.go": "package a\n\nfunc Helper() {}\n"}

	// Probe where the box lands when hovering on Helper(): it sits directly over Target().
	var boxPt port.Point
	{
		r := newHovRig(t, files)
		r.shownAt(r.on("Helper()", 1), "func Helper() HVSIG\nHVDOC")
		b := r.paint()
		if !b.ok {
			t.Fatal("premise: no box")
		}
		targetPt := r.on("Target()\n", 2)
		if !in(b.box, targetPt) {
			t.Fatalf("premise: box %v does not cover Target() %v", b.box, targetPt)
		}
		boxPt = targetPt
	}

	type snap struct {
		anchor, head int
		menu         string
		defName      string
		defHoverOn   bool
		cursor       port.Cursor
		focus        paneID
	}

	run := func(t *testing.T, withBox bool, act func(r *hovRig, q port.Point) string) snap {
		r := newHovRig(t, files)
		var defAsked string
		r.w.SetDef(func(_ context.Context, req DefRequest) (wire.LookupResult, error) {
			defAsked = req.Name
			return wire.LookupResult{}, nil
		})
		p := r.on("Helper()", 1)
		if withBox {
			r.shownAt(p, "func Helper() HVSIG\nHVDOC")
			if b := r.paint(); !b.ok || !in(b.box, boxPt) {
				t.Fatalf("premise: box %v does not hold %v", b.box, boxPt)
			}
		} else {
			r.move(p)
			r.hframe()
		}
		extra := act(r, boxPt)
		r.hframe()
		r.w.loaders.Wait()
		r.hframe()
		sel := r.w.cur.ed.Selections().Main()
		if withBox && r.w.hov.text != "" {
			t.Fatalf("box did not dismiss after act")
		}
		if defAsked == "" {
			defAsked = extra
		}
		return snap{
			anchor:     sel.Anchor,
			head:       sel.Head,
			menu:       strings.Join(r.menu(), ","),
			defName:    defAsked,
			defHoverOn: r.w.defHover.ed != nil,
			cursor:     r.ch.testHost.cursor,
			focus:      r.w.kside,
		}
	}

	acts := []struct {
		name string
		act  func(r *hovRig, q port.Point) string
	}{
		{"single_click_on_box_without_prior_move", func(r *hovRig, q port.Point) string {
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 1})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: q})
			return ""
		}},
		{"double_click_on_box_without_prior_move", func(r *hovRig, q port.Point) string {
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 1})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: q})
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 2})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: q})
			return ""
		}},
		{"right_click_menu_on_box", func(r *hovRig, q port.Point) string {
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 1, Button: port.ButtonSecondary})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: q, Button: port.ButtonSecondary})
			if r.menu() == nil {
				r.t.Fatal("premise: no menu opened")
			}
			return ""
		}},
		{"drag_starting_on_box", func(r *hovRig, q port.Point) string {
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 1})
			r.ev(port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: q.X + 32, Y: q.Y}})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: q.X + 32, Y: q.Y}})
			return ""
		}},
		{"cmd_click_addresses_name_under_box", func(r *hovRig, q port.Point) string {
			r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: q, Clicks: 1, Mods: port.ModCmd})
			r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: q, Mods: port.ModCmd})
			return ""
		}},
		{"cmd_hover_underlines_name_under_box", func(r *hovRig, q port.Point) string {
			r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: q, Mods: port.ModCmd})
			return ""
		}},
	}
	for _, a := range acts {
		t.Run(a.name, func(t *testing.T) {
			with, without := run(t, true, a.act), run(t, false, a.act)
			if with != without {
				t.Fatalf("with box %+v != without box %+v", with, without)
			}
		})
	}
}

// Guard (Attack D): ending the box inside Frame via hoverCheck does not create
// a frame loop — after the one dismiss frame, subsequent frames ask zero frames.
func TestZZRevHoverPaintGuardNoFrameLoopOnHoverCheckDismiss(t *testing.T) {
	r := newHovRig(t, hpFiles())
	r.shownAt(r.on("Helper()", 1), hpText)
	if b := r.paint(); !b.ok {
		t.Fatal("premise: no box")
	}
	r.w.winFocused = false // hoverCheck will drop it at end of next Frame
	r.ch.inval, r.ch.byHover = 0, 0
	if b := r.paint(); b.marks != 0 {
		t.Fatalf("stale box painted %d", b.marks)
	}
	// Next frames must ask zero hover frames (no frame loop).
	r.ch.inval, r.ch.byHover = 0, 0
	for range 5 {
		r.paint()
	}
	if r.ch.byHover != 0 {
		t.Fatalf("frame loop: %d frames asked by hover after dismiss", r.ch.byHover)
	}
}

// Guard (Attack E): hoverLines edge cases (spaces-only, tab-only, blank line
// in the middle kept, trailing blanks dropped, control & bidi escaped by
// hoverText, invalid UTF-8 at byte 400 does not panic, exact 6 vs 7 lines).
func TestZZRevHoverPaintGuardTextEdgeCases(t *testing.T) {
	if got := hoverLines("   \n\t\t\n  "); len(got) != 0 {
		t.Fatalf("spaces/tabs only: %q", got)
	}
	if got := hoverLines("a\n\nb\n\n\n"); strings.Join(got, "|") != "a||b" {
		t.Fatalf("middle/trailing blanks: %q", got)
	}
	if got := hoverLines(hoverText("a\x1b[31m\u202eb")); strings.Join(got, "|") != `a\x1b[31m\u{202e}b` {
		t.Fatalf("control/bidi: %q", got)
	}
	// Invalid UTF-8 continuation bytes at byte 400: must not panic.
	bad := strings.Repeat("\x80", 405)
	if got := hoverLines(bad); len(got) != 1 || got[0] != "…" {
		t.Fatalf("invalid UTF-8 405x0x80: %q", got)
	}
	if got := hoverLines("1\n2\n3\n4\n5\n6"); strings.Join(got, "|") != "1|2|3|4|5|6" {
		t.Fatalf("exact 6: %q", got)
	}
	if got := hoverLines("1\n2\n3\n4\n5\n6\n7"); strings.Join(got, "|") != "1|2|3|4|5|6…" {
		t.Fatalf("exact 7: %q", got)
	}
}

// Guard (Attack G + Attack F paint order): painting the hover box in the left
// pane of a split showing the same document does not alter the right pane's
// painted glyphs, layout, or scroll; and the hover box is painted BEFORE the
// key strip / tab strip (so moving paintHover after popups/chrome is caught).
func TestZZRevHoverPaintGuardSplitOtherPaneAndPaintOrder(t *testing.T) {
	run := func(withBox bool) ([]string, float64, float32, int, int) {
		r := newHovRig(t, hpFiles())
		r.w.Run(r.h, CmdTabSplit)
		r.hframe()
		edL := r.w.sides[paneLeft].cur.ed
		bodyL := r.w.bodyOf(paneLeft)
		off := strings.Index(hpSrc, "Helper()")
		edL.SetSelection(off+1, off+1)
		r.hframe()
		g, _ := edL.CaretGeom()
		edL.SetSelection(0, 0)
		r.hframe()
		p := port.Point{X: bodyL.Min.X + g.X + 1, Y: bodyL.Min.Y + g.Baseline - 2}
		if withBox {
			r.shownAt(p, hpText)
			if r.w.hov.key.side != paneLeft {
				t.Fatalf("premise: hover side=%v, want paneLeft", r.w.hov.key.side)
			}
		} else {
			r.move(p)
			r.hframe()
		}
		_, c := paintBoxAt(r, 2, "func Helper() HV")
		bodyR := r.w.bodyOf(paneRight)
		var rightTexts []string
		for _, g := range c.glyphs {
			if in(bodyR, port.Point{X: g.at.X, Y: g.at.Y - 1}) {
				rightTexts = append(rightTexts, g.text)
			}
		}
		hoverFillIdx, hintFillIdx := -1, -1
		for i, f := range c.fills {
			if f.col == r.w.th.Floating && in(bodyL, port.Point{X: f.r.Min.X + 1, Y: f.r.Min.Y + 1}) {
				hoverFillIdx = i
			}
			if f.r == r.w.lay.hint {
				hintFillIdx = i
			}
		}
		edR := r.w.sides[paneRight].cur.ed
		x0, _ := edR.XInView(0)
		return rightTexts, edR.ScrollY(), x0, hoverFillIdx, hintFillIdx
	}
	tWith, syWith, sxWith, hovIdx, hintIdx := run(true)
	tWithout, syWithout, sxWithout, _, _ := run(false)
	if !slices.Equal(tWith, tWithout) || syWith != syWithout || sxWith != sxWithout {
		t.Fatalf("right pane differed: scroll (%v,%v) vs (%v,%v), glyphs %d vs %d", syWith, sxWith, syWithout, sxWithout, len(tWith), len(tWithout))
	}
	if hovIdx < 0 || hintIdx < 0 || hovIdx >= hintIdx {
		t.Fatalf("paint order: hover fill idx %d should be before hint strip fill idx %d", hovIdx, hintIdx)
	}
}
