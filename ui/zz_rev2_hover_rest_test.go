package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Finding 1 (Attack 2, BIG, this fix's — view/decor.go PastLineEnd):
// Soft wrap keeps the break's trailing blank(s) (space or tab) at the end of
// the upper row (row 0), while the next word starts on row 1. PastLineEnd
// compares p.X against caretRX(pt.Col, up), which is the right edge AFTER those
// trailing blanks. When the pointer rests or clicks in the blank right half of
// a trailing space (every normal word-wrapped line) or trailing tab (up to
// 16+ px of blank space) on row 0, e.hit(p) returns (row1Start, up=true) with
// p.X <= caretRX, so PastLineEnd returns false. All four callers (hover-on-rest,
// cmd-hover, cmd-click, right-click menu) then resolve the identifier painted
// on row 1 from empty blank space on row 0.
func TestZZRev2HoverRestWrappedRowTrailingBlankResolvesNextRowToken(t *testing.T) {
	cases := []struct {
		name string
		src  string
		sep  string
	}{
		{
			name: "trailing_space",
			src:  "package a\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n}\n",
			sep:  " VeryLong",
		},
		{
			name: "trailing_tab",
			src:  "package a\n\nfunc A() {\n\t_ = 1 +\tVeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n}\n",
			sep:  "\tVeryLong",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup := func(t *testing.T) (*hovRig, port.Point, port.Point) {
				t.Helper()
				r := newHovRig(t, map[string]string{
					"a.go": tc.src,
					"b.go": "package a\n\nvar VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow = 1\n",
				})
				r.size = port.Point{X: 900, Y: 400}
				r.w.cur.ed.Wrap = true
				r.hframe()

				plusPos := r.on("+"+tc.sep, 0)
				identPos := r.on("VeryLongIdentifier", 0)
				if identPos.Y <= plusPos.Y+4 {
					t.Fatalf("premise: expected VeryLongIdentifier to wrap onto row 1 (plusY=%v identY=%v)", plusPos.Y, identPos.Y)
				}
				sepPos := r.on(tc.sep, 0) // left edge of the trailing space/tab (+1 px)
				var blankPt port.Point
				found := false
				for dx := float32(1); dx <= 40; dx++ {
					cand := port.Point{X: sepPos.X + dx, Y: plusPos.Y}
					loc := port.Point{X: cand.X - r.w.fileRect().Min.X, Y: cand.Y - r.w.fileRect().Min.Y}
					off, ok := r.w.cur.ed.OffsetAt(loc)
					if ok && off == strings.Index(tc.src, "VeryLongIdentifier") {
						blankPt = cand
						found = true
						break
					}
				}
				if !found {
					t.Fatal("premise: could not locate point in right half of trailing blank on row 0")
				}
				return r, blankPt, identPos
			}

			t.Run("hover_on_rest", func(t *testing.T) {
				r, blankPt, identPos := setup(t)
				r.instant = true
				r.move(blankPt)
				if r.ft.resets != 0 || r.w.hov.armed || r.w.hov.key != (hoverKey{}) {
					r.fire()
					r.w.loaders.Wait()
					var asked string
					select {
					case a := <-r.asks:
						asked = a.q.Name
					default:
					}
					t.Fatalf("P1 & wrong-name: resting in trailing blank on wrapped row 0 (y=%v) armed timer (resets=%d armed=%v) and asked %q (on row 1, y=%v)",
						blankPt.Y, r.ft.resets, r.w.hov.armed, asked, identPos.Y)
				}
			})

			t.Run("cmd_hover", func(t *testing.T) {
				r, blankPt, identPos := setup(t)
				r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) { return wire.LookupResult{}, nil })
				r.ev(port.PointerEvent{Kind: port.PointerMove, Pos: blankPt, Mods: port.ModCmd})
				if r.w.defHover.ed != nil {
					t.Fatalf("cmd-hover in trailing blank on wrapped row 0 (y=%v) resolved %q (on row 1, y=%v)",
						blankPt.Y, tc.src[r.w.defHover.from:r.w.defHover.to], identPos.Y)
				}
			})

			t.Run("cmd_click", func(t *testing.T) {
				r, blankPt, identPos := setup(t)
				var looked atomic.Int32
				r.w.SetDef(func(_ context.Context, req DefRequest) (wire.LookupResult, error) {
					looked.Add(1)
					return wire.LookupResult{}, nil
				})
				r.ev(port.PointerEvent{Kind: port.PointerPress, Pos: blankPt, Button: port.ButtonPrimary, Clicks: 1, Mods: port.ModCmd})
				r.ev(port.PointerEvent{Kind: port.PointerRelease, Pos: blankPt, Button: port.ButtonPrimary, Mods: port.ModCmd})
				r.w.loaders.Wait()
				r.hframe()
				if looked.Load() != 0 {
					t.Fatalf("cmd-click in trailing blank on wrapped row 0 (y=%v) ran definition lookup (%d times) for row 1's identifier (y=%v); msg=%q",
						blankPt.Y, looked.Load(), identPos.Y, r.w.Message())
				}
			})

			t.Run("right_click_menu", func(t *testing.T) {
				r, blankPt, identPos := setup(t)
				r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) { return wire.LookupResult{}, nil })
				r.rpress(blankPt)
				if !r.w.dropdown.isMenu() {
					t.Fatal("premise: expected right-click menu (at least Paste)")
				}
				for _, row := range r.w.dropdown.rows {
					if row.name == CmdDefinition || row.name == CmdReferences || row.name == CmdImplementations || row.name == CmdRename {
						t.Fatalf("right-click menu in trailing blank on wrapped row 0 (y=%v) offered symbol command %q for row 1's identifier (y=%v)",
							blankPt.Y, row.name, identPos.Y)
					}
				}
			})
		})
	}
}

// Finding 2 (Attack 2, BIG, older — soft-wrap continuation indent):
// With Wrap=true and default WrapIndent>=0, continuation rows of an indented
// line start indented under the line's leading whitespace (32..100+ px of blank
// space with no text character). Resting, cmd-hovering, cmd-clicking or
// right-clicking in that empty continuation indent to the left of row 1's first
// character gets OffsetAt == row1Start and PastLineEnd == false, so all four
// callers resolve row 1's identifier from blank indentation far to its left
// (breaks P1 and resolves a name the pointer is not on).
func TestZZRev2HoverRestWrappedContinuationIndentResolvesName(t *testing.T) {
	const src = "package a\n\nfunc A() {\n\tif true {\n\t\tif true {\n\t\t\t_ = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n\t\t}\n\t}\n}\n"
	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 900, Y: 400}
	r.w.cur.ed.Wrap = true
	r.hframe()

	plusPos := r.on("+ VeryLong", 0)
	identPos := r.on("VeryLongIdentifier", 0)
	if identPos.Y <= plusPos.Y+4 {
		t.Fatalf("premise: expected VeryLongIdentifier to wrap onto row 1 (plusY=%v identY=%v)", plusPos.Y, identPos.Y)
	}
	// Pick a point on row 1 inside the blank continuation indent, at least 48 px
	// to the LEFT of VeryLongIdentifier (right of gutter/contentLeft).
	indentBlank := port.Point{X: identPos.X - 64, Y: identPos.Y}
	loc := port.Point{X: indentBlank.X - r.w.fileRect().Min.X, Y: indentBlank.Y - r.w.fileRect().Min.Y}
	if _, inGutter := r.w.cur.ed.GutterAt(loc); inGutter {
		t.Fatalf("premise: indentBlank (%v) fell in gutter", indentBlank)
	}

	r.instant = true
	r.move(indentBlank)
	if r.ft.resets != 0 || r.w.hov.armed || r.w.hov.key != (hoverKey{}) {
		r.fire()
		r.w.loaders.Wait()
		var asked string
		select {
		case a := <-r.asks:
			asked = a.q.Name
		default:
		}
		t.Fatalf("P1 & wrong-name: resting 64 px left of row 1's text in blank continuation indent armed timer (resets=%d armed=%v) and asked %q",
			r.ft.resets, r.w.hov.armed, asked)
	}
}

// Finding 3 (Attack 2, SMALL, older — ui/menu.go menuRows):
// menuRows gates Go to definition / Find references / Find implementations on
// !past, but omits !past when checking renameWhy for CmdRename ("Rename symbol").
// Right-clicking 150+ px into the blank right of a wrapped upper row (where
// PastLineEnd is true!) still offers "Rename symbol" for the identifier on row 1.
func TestZZRev2HoverRestMenuPastLineEndOffersRename(t *testing.T) {
	const src = "package a\n\nfunc A() {\n\t_ = 1 + VeryLongIdentifierNameThatForcesSoftWrapOntoTheNextVisualRow\n}\n"
	r := newHovRig(t, map[string]string{"a.go": src})
	r.size = port.Point{X: 900, Y: 400}
	r.w.cur.ed.Wrap = true
	r.hframe()

	plusPos := r.on("+ VeryLong", 0)
	identPos := r.on("VeryLongIdentifier", 0)
	if identPos.Y <= plusPos.Y+4 {
		t.Fatalf("premise: expected wrap (plusY=%v identY=%v)", plusPos.Y, identPos.Y)
	}
	farBlank := port.Point{X: r.w.fileRect().Max.X - 24, Y: plusPos.Y}
	loc := port.Point{X: farBlank.X - r.w.fileRect().Min.X, Y: farBlank.Y - r.w.fileRect().Min.Y}
	if _, _, ok := r.w.cur.ed.CharAt(loc); ok {
		t.Fatal("premise: expected PastLineEnd(farBlank) == true")
	}

	r.w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) { return wire.LookupResult{}, nil })
	r.rpress(farBlank)
	if !r.w.dropdown.isMenu() {
		t.Fatal("premise: expected right-click menu")
	}
	for _, row := range r.w.dropdown.rows {
		if row.name == CmdRename {
			t.Fatalf("right-click menu 150+ px past wrapped row 0's end (PastLineEnd=true) still offered %q for row 1's identifier", row.name)
		}
	}
}
