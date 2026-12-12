package ui

import (
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
)

// sizedShaper is 8 px a column at size base, scaled with the face's size,
// as a real code face is (the test shaper is 8 px at every size).
type sizedShaper struct{ base float32 }

func (f sizedShaper) FontMetrics(s port.FontSpec) port.Metrics {
	k := f.k(s)
	return port.Metrics{Ascent: 10 * k, Descent: 3 * k}
}

func (f sizedShaper) k(s port.FontSpec) float32 {
	if s.Size <= 0 || f.base <= 0 {
		return 1
	}
	return s.Size / f.base
}

func (f sizedShaper) ShapeLine(s string, runs []port.FontRun) *port.ShapedLine {
	var spec port.FontSpec
	if len(runs) > 0 {
		spec = runs[0].Font
	}
	k := f.k(spec)
	l := &port.ShapedLine{Text: s, Metrics: f.FontMetrics(spec)}
	x := float32(0)
	for i, r := range s {
		w := 8 * k
		if r >= 0x1100 && r != '…' {
			w *= 2
		}
		l.Clusters = append(l.Clusters, port.Cluster{Byte: int32(i), Len: int32(utf8.RuneLen(r)), X: x, Adv: w})
		x += w
	}
	l.Width = x
	return l
}

func (r *defRig) sizedFrame(sh sizedShaper) {
	r.w.Frame(r.h, port.FrameInfo{Now: time.Now(), Size: r.size, Scale: 2}, r.c, sh)
}

func (r *defRig) sizedSettle(sh sizedShaper) {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; ; i++ {
		r.sizedFrame(sh)
		if !r.w.Busy() && i > 1 {
			r.sizedFrame(sh)
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatal("did not come to rest")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Large text: at a width where the default size keeps 80 columns a half,
// twice the size does not; with one side, several answers open below.
// And the reverse: a small size where the default would go below.
func TestTabsETextSizeTurnsTheSide(t *testing.T) {
	for _, c := range []struct {
		name   string
		width  float32
		k      float32
		bottom bool
	}{{"large", 1500, 2, true}, {"small", 1100, 0.5, false}} {
		t.Run(c.name, func(t *testing.T) {
			r := tabsERig(t, c.width)
			w := r.w
			sh := sizedShaper{base: w.th.Code.Size}
			r.key("cmd-alt-R")
			r.key("cmd-W") // one side
			if w.twoSides() {
				t.Fatal("two sides")
			}
			th := w.Theme()
			th.Code.Size *= c.k
			w.SetTheme(th)
			r.sizedSettle(sh)
			ed := w.cur.ed
			at := 0
			for i := range ed.Text() {
				if ed.Text()[i:min(i+6, len(ed.Text()))] == "Helper" {
					at = i + 1
					break
				}
			}
			ed.SelectRange(r.h, at, at)
			r.sizedFrame(sh)
			r.key("F12") // the definition key (standalone, R86)
			r.waitAsked("Helper").answer <- defAt("b.go", "c.go")
			r.sizedSettle(sh)
			if !w.twoSides() || w.bottom != c.bottom {
				t.Fatalf("size %v at width %v: bottom %v, want %v (room right %v)", th.Code.Size, c.width, w.bottom, c.bottom, w.roomRight())
			}
		})
	}
}
