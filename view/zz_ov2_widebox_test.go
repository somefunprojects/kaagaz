package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// The zz_hyd_tablebox lane/first-frame/toggle/resize promises, re-run on a
// WIDE table (one line wraps), which still gets the Box.

const ov2Wide = "| Area | Decision |\n|---|---|\n| Toolkit | Gio's low layers behind our own port; our own UI layer grows out of the editor and more words |\n| b | c |\n\nafter\n"

func TestZZOv2WideLaneBesideBox(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("| Col A | Col B |\n|---|---|\n")
	for i := range 60 {
		sb.WriteString(fmt.Sprintf("| row %d | val %d and a long run of words that wraps at this width for sure |\n", i, i))
	}
	r := newProse1bRig(t, sb.String(), 500, 400)
	r.settle()
	for range 400 { // scroll until the Box covers the view's middle
		if _, _, ok := r.ed.BoxAt(port.Point{X: 100, Y: 200}); ok {
			break
		}
		r.ed.Event(r.host, port.ScrollEvent{Delta: port.Point{Y: 40}, Precise: true})
		r.settle()
	}
	var p port.Point
	found := false
	for _, b := range r.ed.boxes {
		if strings.HasPrefix(b.Key, "mdgrid:") {
			for y := float32(5); y < 400; y += 5 {
				if k, _, ok := r.ed.BoxAt(port.Point{X: 250, Y: y}); ok && k == b.Key {
					p, found = port.Point{X: 500 - 3, Y: y}, true
					break
				}
			}
		}
	}
	if !found {
		t.Fatal("premise: the wide table's Box is on screen")
	}
	if !r.ed.InLane(p) {
		t.Fatalf("InLane(%v) false beside the boxed grid", p)
	}
}

func TestZZOv2WideFirstFrameToggleResize(t *testing.T) {
	t.Run("first-frame", func(t *testing.T) {
		r := newProse1bRig(t, ov2Wide, 600, 800)
		r.ed.focused = false
		r.host.invalidations = 0
		r.frame()
		if !hasGridBox(r.ed) && r.host.invalidations == 0 {
			t.Fatal("first frame: no Box and no invalidation")
		}
	})
	t.Run("toggle-raw-to-prose", func(t *testing.T) {
		r := newProse1bRig(t, ov2Wide, 600, 800)
		r.ed.focused = false
		r.settle()
		r.ed.Prose = false
		r.settle()
		if hasGridBox(r.ed) {
			t.Fatal("raw markdown kept the Box")
		}
		r.ed.Prose = true
		r.host.invalidations = 0
		r.frame()
		if !hasGridBox(r.ed) && r.host.invalidations == 0 {
			t.Fatal("Raw->Prose: no Box and no invalidation")
		}
	})
	t.Run("resize-wider-to-grid", func(t *testing.T) {
		r := newProse1bRig(t, ov2Wide, 600, 800)
		r.ed.focused = false
		r.ed.setSel(0, selection.Caret(r.ed.text.Len()))
		r.settle()
		if !hasGridBox(r.ed) {
			t.Fatal("premise: Box at 600")
		}
		r.size.X = 2000
		r.host.invalidations = 0
		r.frame()
		if hasGridBox(r.ed) && r.host.invalidations == 0 {
			t.Fatal("widened until nothing wraps: stale Box kept, no invalidation")
		}
		r.settle()
		if hasGridBox(r.ed) || r.ed.gridShown(2) == nil {
			t.Fatal("widened until nothing wraps: want the in-place grid, no Box")
		}
	})
	t.Run("resize-narrower-to-box", func(t *testing.T) {
		r := newProse1bRig(t, ov2Wide, 2000, 800)
		r.ed.focused = false
		r.settle()
		if hasGridBox(r.ed) {
			t.Fatal("premise: no Box at 2000")
		}
		r.size.X = 600
		r.host.invalidations = 0
		r.frame()
		if !hasGridBox(r.ed) && r.host.invalidations == 0 {
			t.Fatal("narrowed: no Box and no invalidation")
		}
	})
}
