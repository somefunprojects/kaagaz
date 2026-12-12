package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Review r3 (mdtable-grid, 2026-12-10), small. When a narrow pane leaves a
// table with t.b.why == gridWhyWide and the user then widens the pane and
// turns Wrap off, gridTabAt clears t.done without clearing t.b and returns nil
// at e.wrapW == 0, so gridBoxes reads stale t.note() == "table too wide for a
// grid" instead of "table without wrap: source only".
func TestZZMdgridR3NoteStaleAfterWrapOff(t *testing.T) {
	cols := strings.Repeat("| wide ", 15) + "|"
	del := strings.Repeat("|---", 15) + "|"
	src := cols + "\n" + del + "\n" + cols + "\n\nafter\n"
	r := newProse1bRig(t, src, 200, 400)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	if note, ok := noteBox(r); !ok || note != gridWhyWide {
		t.Fatalf("premise: narrow pane note %q (%v), want %q", note, ok, gridWhyWide)
	}
	r.size.X = 900
	r.ed.Wrap = false
	r.settle()
	if note, ok := noteBox(r); !ok || note != gridWhyWrap {
		t.Fatalf("after widening and turning Wrap off, dim line is %q (%v), want %q", note, ok, gridWhyWrap)
	}
}

type clipTrackCanvas struct {
	clips []port.Rect
	hits  []struct {
		text  string
		x, w  float32
		clipX float32
	}
}

func (c *clipTrackCanvas) Fill(port.Rect, port.Color)        {}
func (c *clipTrackCanvas) FillPath([]port.Point, port.Color) {}
func (c *clipTrackCanvas) PushTransform(port.Affine)         {}
func (c *clipTrackCanvas) PushClip(r port.Rect)              { c.clips = append(c.clips, r) }
func (c *clipTrackCanvas) Pop() {
	if len(c.clips) > 0 {
		c.clips = c.clips[:len(c.clips)-1]
	}
}
func (c *clipTrackCanvas) Glyphs(l *port.ShapedLine, from, to int, o port.Point, _ port.Color) {
	clipX := float32(1e9)
	for _, r := range c.clips {
		clipX = min(clipX, r.Max.X)
	}
	c.hits = append(c.hits, struct {
		text  string
		x, w  float32
		clipX float32
	}{l.Text[from:to], o.X, l.Width, clipX})
}

// Review r3 (mdtable-grid, 2026-12-10), small. Promise: the dim line leaves
// the scrollbar lane. On a narrow (200 px) pane, paintGridNote draws the dim
// line with no clip before the scrollbar lane, so its glyphs extend across
// [W-laneZone, W] under the scrollbar thumb and ticks.
func TestZZMdgridR3NoteClipsBeforeLane(t *testing.T) {
	src := "> | A | B |\n> |---|---|\n> | 1 | 2 |\n\n" + strings.Repeat("filler\n", 40)
	r := newProse1bRig(t, src, 200, 400)
	r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
	r.settle()
	if !r.ed.hasLane() {
		t.Fatal("premise: scrollbar lane active")
	}
	c := &clipTrackCanvas{}
	r.ed.Frame(r.host, port.FrameInfo{Size: r.size, Scale: 1, Now: time.Unix(2, 0)}, c, r.shaper)
	laneLeft := r.size.X - laneZone(&r.ed.Theme)
	found := false
	for _, h := range c.hits {
		if h.text == gridWhyQuote {
			found = true
			if right := min(h.x+h.w, h.clipX); right > laneLeft {
				t.Fatalf("dim line %q reaches x=%g (text right=%g, clip=%g), past scrollbar lane left=%g",
					h.text, right, h.x+h.w, h.clipX, laneLeft)
			}
		}
	}
	if !found {
		t.Fatalf("premise: dim line %q painted", gridWhyQuote)
	}
}
