package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// nopCanvas takes a frame's paint calls and keeps nothing.
type nopCanvas struct{}

func (nopCanvas) Fill(port.Rect, port.Color)                                {}
func (nopCanvas) FillPath([]port.Point, port.Color)                         {}
func (nopCanvas) Glyphs(*port.ShapedLine, int, int, port.Point, port.Color) {}
func (nopCanvas) PushClip(port.Rect)                                        {}
func (nopCanvas) PushTransform(port.Affine)                                 {}
func (nopCanvas) Pop()                                                      {}

func benchFrame(x *harness, w, h float32) {
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: w, Y: h}, Scale: 2}, nopCanvas{}, fakeShaper{W: testCW})
}

// BenchmarkKeystroke is one keystroke and the frame after it (event to
// finished paint list, with the fake shaper: the view's own cost), with soft
// wrap off and on, in a line of ordinary length, in a 10,000-character line
// and in a file of a million lines.
//
//	go test ./view -run xxx -bench 'Keystroke|WidthChange|WrapOff' -benchtime 2000x
func BenchmarkKeystroke(b *testing.B) {
	line := "\tif err := s.client.Event(ctx, 12345); err != nil { return fmt.Errorf(\"line %d\", 12345) } // a note that makes it wrap\n"
	docs := []struct {
		name string
		text func() string
		at   func(x *harness) int // where to type
	}{
		{"typical", func() string { return strings.Repeat(line, 2000) }, func(x *harness) int { return x.ed.text.LineStart(1000) + 40 }},
		{"line10k", func() string {
			return strings.Repeat(line, 50) + strings.Repeat("lorem ipsum dolor sit amet ", 370) + "\n" + strings.Repeat(line, 50)
		}, func(x *harness) int { return x.ed.text.LineStart(50) + 5000 }},
		{"lines1M", func() string { return strings.Repeat(line, 1_000_000) }, func(x *harness) int { return x.ed.text.LineStart(500_000) + 40 }},
	}
	for _, d := range docs {
		for _, wrap := range []bool{false, true} {
			b.Run(fmt.Sprintf("%s/wrap=%v", d.name, wrap), func(b *testing.B) {
				x := newHarness(b, d.text())
				x.ed.Wrap = wrap
				benchFrame(x, testW, testH)
				x.setSel(0, selection.Caret(d.at(x)))
				x.ed.touched(x.host, x.ed.keyMargin())
				benchFrame(x, testW, testH)
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if i%8 < 4 { // four characters in, four out: the line does not grow
						x.typ("a")
					} else {
						x.do("delete.charLeft")
					}
					benchFrame(x, testW, testH)
				}
				b.StopTimer()
				if x.ed.unsettled != 0 || x.ed.rebuilds != 0 {
					b.Fatalf("unsettled %d, rebuilds %d", x.ed.unsettled, x.ed.rebuilds)
				}
			})
		}
	}
}

// BenchmarkWidthChange1M is one frame at a new window width, in the middle
// of a million wrapped lines: what a resize drag pays per frame. "seen" is
// the same after every line has been laid out once (the tree then has a node
// per run of lines with the same row count, not one).
func BenchmarkWidthChange1M(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 1_000_000; i++ {
		sb.WriteString(strings.Repeat("word ", 12+i%17))
		sb.WriteByte('\n')
	}
	for _, seen := range []bool{false, true} {
		b.Run(fmt.Sprintf("seen=%v", seen), func(b *testing.B) {
			x := newHarness(b, sb.String())
			x.ed.Wrap = true
			benchFrame(x, testW, testH)
			if seen { // as if every line had been looked at: a row count for each
				e := x.ed
				for i := 0; i < e.text.LineCount(); i++ {
					e.tree = e.tree.SetWrap(i, 1+i%5)
				}
			}
			x.setSel(0, selection.Caret(x.ed.text.LineStart(500_000)))
			x.ed.touched(x.host, x.ed.keyMargin())
			benchFrame(x, testW, testH)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				benchFrame(x, float32(500+(i%40)*10), testH)
			}
		})
	}
}

// BenchmarkWrapOff1M is turning soft wrap off after every one of a million
// lines has a row count of its own: the one operation that walks the tree.
func BenchmarkWrapOff1M(b *testing.B) {
	x := newHarness(b, strings.Repeat("word word word\n", 1_000_000))
	x.ed.Wrap = true
	benchFrame(x, testW, testH)
	e := x.ed
	for i := 0; i < e.text.LineCount(); i++ {
		e.tree = e.tree.SetWrap(i, 1+i%5)
	}
	seen := e.tree
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.tree = seen
		e.Wrap = false
		benchFrame(x, testW, testH)
		b.StopTimer()
		e.Wrap = true
		benchFrame(x, testW, testH)
		b.StartTimer()
	}
}
