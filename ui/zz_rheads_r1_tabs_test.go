package ui

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG (70aaab4ae): shrinking Space.ItemHead (32->23, so DensityCompact
// 27->20 at 13 px and 21->15 at 10 px) without updating paintStrip's label
// centering (ui/tabs.go:662,667 centers in full r.Dy() rather than
// r.Dy()-th.Space.Bar) causes tab names and close signs in default
// DensityCompact (no custom Space.ItemHead override) to collide with the
// active tab's bottom underline.
func TestZZRHeadsR1CompactTabStripCollidesWithUnderline(t *testing.T) {
	w := emptyWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "package a\n"}, nil)
	r := newSizeRig(t, w)
	if err := w.Open(r.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if err := w.Open(r.h, "b.go", nil); err != nil {
		t.Fatal(err)
	}
	r.settle()

	for _, tc := range []struct {
		name  string
		size  float32
		scale float32
	}{
		{"10pt-1x", view.MinSize, 1},
		{"12pt-1x", 12, 1},
		{"13pt-2x", 13, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			th := view.Theme{Density: view.DensityCompact, Code: port.FontSpec{Size: tc.size}}.Resolve()
			r.scale = tc.scale
			w.SetTheme(th)
			r.settle()

			rc := &tabhClipCanvas{state: sizeState{clip: port.R(0, 0, r.size.X, r.size.Y)}}
			w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: tc.scale}, rc, sizeShaper{})
			tr := w.lay.strips[paneLeft].tabs
			if tr.Dy() <= 0 {
				t.Fatal("premise: tab strip not laid out")
			}
			barTop := tr.Max.Y - w.th.Space.Bar
			var checked int
			for _, run := range rc.runs {
				mid := port.Point{X: (run.clip.Min.X + run.clip.Max.X) / 2, Y: (run.clip.Min.Y + run.clip.Max.Y) / 2}
				if !in(tr, mid) {
					continue
				}
				checked++
				if run.ink.Max.Y > barTop {
					t.Errorf("%s: %q ink bottom %.2f overlaps active tab underline [%.2f, %.2f) (strip height %v, bar %v)",
						tc.name, run.text, run.ink.Max.Y, barTop, tr.Max.Y, tr.Dy(), w.th.Space.Bar)
				}
			}
			if checked < 4 {
				t.Fatalf("premise: expected tab names and close signs in strip, got %d runs", checked)
			}
		})
	}
}
