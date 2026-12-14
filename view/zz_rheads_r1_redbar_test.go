package view

import (
	"fmt"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view/decor"
)

type redbarPath struct {
	pts []port.Point
	col port.Color
}

type redbarCanvas struct {
	recCanvas
	paths []redbarPath
}

func (c *redbarCanvas) FillPath(pts []port.Point, col port.Color) {
	cp := append([]port.Point(nil), pts...)
	c.paths = append(c.paths, redbarPath{pts: cp, col: col})
}

func pathBounds(pts []port.Point) port.Rect {
	r := port.Rect{Min: pts[0], Max: pts[0]}
	for _, p := range pts[1:] {
		r.Min.X, r.Min.Y = min(r.Min.X, p.X), min(r.Min.Y, p.Y)
		r.Max.X, r.Max.Y = max(r.Max.X, p.X), max(r.Max.Y, p.Y)
	}
	return r
}

// Restated 2026-12-14 (front's ruling, removed-row-bar r1): from the parked
// review-heads-r1 test to the promise "unchanged in prose". In Prose Mode
// (default for Markdown .md file tabs, where proseGutterOn() hides line
// numbers so numRight() == commentW()), a removed row's gutter is unchanged
// from a61fb1011~1: the minus stays clear of the comment cell, does not
// overlap a comment mark, sits centred in the marker column where a61fb1011~1
// paints it, and no removed-colour bar is painted in the prose gutter.
func TestZZRHeadsR1ProseGutterMinusInCommentCell(t *testing.T) {
	for _, size := range []float32{MinSize, 13, MaxSize} {
		t.Run(fmt.Sprintf("%vpt", size), func(t *testing.T) {
			doc := NewDocument("# Heading\n\nkept line\n", buffer.Options{})
			t.Cleanup(doc.Close)
			doc.Path = "notes.md"
			ed := NewEditor(doc, port.FontSpec{Family: "Go Mono", Weight: 400, Size: size})
			t.Cleanup(ed.Close)
			ed.SetTheme(Theme{Code: port.FontSpec{Family: "Go Mono", Weight: 400, Size: size}})
			ed.Markdown = true
			ed.Prose = true
			ed.Wrap = true
			ed.Blocks = ed.Theme.ListStyle().Blocks
			const key uint64 = 99
			ed.RowBlocks = func(*buffer.Snapshot) []RowBlock {
				return []RowBlock{{Key: key, Line: 2, Lines: []string{"removed markdown line"}, BaseLine: 2, Toggle: true}}
			}
			ed.Marks = func(*buffer.Snapshot, int, int) []decor.Mark {
				return []decor.Mark{{ID: "c1", Block: key, Row: 0, Shape: decor.MarkDot, Color: ed.Theme.You}}
			}
			h := &nopHost{}
			sh := sizeShaper{}
			var c *redbarCanvas
			for range 3 {
				c = &redbarCanvas{}
				ed.Frame(h, port.FrameInfo{Now: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC), Size: port.Point{X: 600, Y: 400}, Scale: 1}, c, sh)
			}
			if !ed.proseGutterOn() {
				t.Fatal("premise: ProseGutter not active on .md tab")
			}
			bp, ok := ed.BlockRowPoint(func(k uint64, _ int, _ string) bool { return k == key })
			if !ok {
				t.Fatal("premise: removed row not painted")
			}
			gw := ed.gutterW()
			cw := ed.commentW()
			for _, f := range c.fills {
				if f.c == ed.Blocks.Sign && f.r.Dx() == ed.Theme.Space.Bar && f.r.Max.X <= gw && f.r.Min.Y <= bp.Y && f.r.Max.Y > bp.Y {
					t.Errorf("Prose Mode painted removed-colour bar %v in prose gutter [0, %v)", f.r, gw)
				}
			}
			var minus *glyphCall
			minusCount := 0
			for i := range c.glyphs {
				g := &c.glyphs[i]
				if g.text == "−" && g.origin.Y > bp.Y-ed.lineH && g.origin.Y <= bp.Y+ed.lineH {
					minus = g
					minusCount++
				}
			}
			if minusCount != 1 {
				t.Fatalf("premise: got %d minus glyphs on removed row, want 1", minusCount)
			}
			if minus.origin.X < cw {
				t.Errorf("Prose Mode minus painted at X=%v inside comment cell [0, %v)", minus.origin.X, cw)
			}
			signW := sh.ShapeLine("−", []port.FontRun{{Font: ed.Font}}).Width
			wantX := ed.snapPx(ed.numRight() + (ed.markerRight(gw)-ed.numRight()-signW)/2)
			if minus.origin.X != wantX {
				t.Errorf("Prose Mode minus painted at X=%v, want %v (centred in marker column, as a61fb1011~1)", minus.origin.X, wantX)
			}
			mRect := port.R(minus.origin.X, bp.Y-ed.lineH/2, minus.origin.X+signW, bp.Y+ed.lineH/2)
			for _, p := range c.paths {
				if p.col != ed.Theme.You || len(p.pts) == 0 {
					continue
				}
				pr := pathBounds(p.pts)
				if pr.Min.X < mRect.Max.X && mRect.Min.X < pr.Max.X && pr.Min.Y < mRect.Max.Y && mRect.Min.Y < pr.Max.Y {
					t.Errorf("Prose Mode minus %v overlaps comment mark %v in comment cell [0, %v)", mRect, pr, cw)
				}
			}
		})
	}
}
