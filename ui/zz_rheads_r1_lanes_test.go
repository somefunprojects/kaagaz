package ui

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// SMALL (70aaab4ae): ui/lanes.go:129 passes h = lh = m.Ascent+m.Descent (zero
// vertical slack) to w.labelIn, which snaps the baseline to 1/w.scale inside
// PushClip(top, top+h) (ui/frame.go:1580-1585). At 1x scale, pixel-snapping the
// baseline clips the top or bottom of lane strip labels at 10 pt and 32 pt.
func TestZZRHeadsR1LaneStripLabelClippedAt1x(t *testing.T) {
	_, r := playedLoop(t, 13)
	r.w.setFocus(r.h, paneRight)
	r.scale = 1
	r.size = port.Point{X: 1280, Y: 900}
	r.settle()

	for _, size := range []float32{view.MinSize, view.MaxSize} {
		r.zoomTo(size)
		rc := &tabhClipCanvas{state: sizeState{clip: port.R(0, 0, r.size.X, r.size.Y)}}
		r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 1}, rc, sizeShaper{})
		lr := r.w.lay.lanes
		if lr.Dy() <= 0 {
			t.Fatalf("size %v: premise: lane strip not laid out", size)
		}
		var checked int
		for _, run := range rc.runs {
			mid := port.Point{X: (run.clip.Min.X + run.clip.Max.X) / 2, Y: (run.clip.Min.Y + run.clip.Max.Y) / 2}
			if !in(lr, mid) {
				continue
			}
			checked++
			if run.ink.Min.Y < run.clip.Min.Y || run.ink.Max.Y > run.clip.Max.Y {
				t.Errorf("size %v: lane label %q ink [%.3f, %.3f) clipped by [%.3f, %.3f)",
					size, run.text, run.ink.Min.Y, run.ink.Max.Y, run.clip.Min.Y, run.clip.Max.Y)
			}
		}
		if checked == 0 {
			t.Fatalf("size %v: premise: no lane labels painted in %v", size, lr)
		}
	}
}
