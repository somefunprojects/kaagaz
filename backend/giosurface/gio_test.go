package giosurface

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/op"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Gio's shaper runs headless, so the cluster recovery can be checked
// against real HarfBuzz output without opening a window.
func TestShapeLineClusters(t *testing.T) {
	s := newRenderer(false)
	s.setScale(2)
	f := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}
	for _, str := range []string{
		"", "func main() {", "x -> y != z", "héllo é", "日本語", "👍🏽 ok", "abc שלום def", "    indented",
	} {
		l := s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: f}})
		// clusters tile the text in logical order
		next := int32(0)
		for _, c := range l.Clusters {
			if c.Byte != next || c.Len <= 0 {
				t.Fatalf("%q: cluster %+v, expected start %d", str, c, next)
			}
			next = c.Byte + c.Len
		}
		if int(next) != len(str) {
			t.Fatalf("%q: clusters end at %d of %d", str, next, len(str))
		}
		// grapheme rule: e + combining acute is one stop
		if str == "héllo é" && l.Clusters[len(l.Clusters)-1].Len != 3 {
			t.Errorf("combining mark split from its base: %+v", l.Clusters[len(l.Clusters)-1])
		}
		// hit-test(caret) == caret for every stop
		for _, c := range l.Clusters {
			b := int(c.Byte)
			x := view.CaretX(l.Clusters, l.Width, b)
			if c.RTL {
				x -= 0.01 // just inside the leading (right) edge
			} else {
				x += 0.01
			}
			if got := view.HitTest(l.Clusters, x, len(str)); got != b {
				t.Errorf("%q: HitTest(CaretX(%d)) = %d", str, b, got)
			}
		}
		if str != "" && l.Width <= 0 {
			t.Errorf("%q: zero width", str)
		}
		if l.Metrics.Ascent <= 0 {
			t.Errorf("%q: no ascent", str)
		}
	}
	// monospace sanity: Go Mono advances are uniform
	l := s.ShapeLine("iiiii", []port.FontRun{{Len: 5, Font: f}})
	m := s.ShapeLine("MMMMM", []port.FontRun{{Len: 5, Font: f}})
	if l.Width != m.Width {
		t.Errorf("not monospace: %v vs %v", l.Width, m.Width)
	}
}

func BenchmarkShapeLine100(b *testing.B) {
	s := newRenderer(false)
	s.setScale(2)
	f := port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14}
	line := "\tif err := s.client.TextInput().ReplaceText(ev.Range.Start, ev.Range.End, ev.Text); err != nil {"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// unique text so Gio's own layout LRU does not hide shaping cost
		str := line + strconv.Itoa(i)
		s.ShapeLine(str, []port.FontRun{{Len: len(str), Font: f}})
	}
}

// headlessSurface records real Gio ops without a window, so whole frames
// (view logic + shaping + op recording) can be timed. GPU work is excluded.
func headlessSurface() *renderer {
	s := newRenderer(false)
	s.setScale(2)
	s.ops = new(op.Ops)
	return s
}

type nopHost struct{}

func (nopHost) Invalidate()            {}
func (nopHost) InvalidateAt(time.Time) {}
func (nopHost) WriteClipboard(string)  {}
func (nopHost) RequestPaste()          {}
func (nopHost) SetCursor(port.Cursor)  {}
func (nopHost) RequestFocus()          {}

func benchEditor(n int) *view.Editor {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "\tif err := s.client.Event(ctx, %d); err != nil { return fmt.Errorf(\"line %%d\", %d) } // note\n", i, i)
	}
	return view.NewEditor(view.NewDocument(sb.String(), buffer.Options{}), port.FontSpec{Family: "Go Mono", Weight: 400, Size: 14})
}

func runFrame(s *renderer, ed *view.Editor) {
	s.ops.Reset()
	s.begin(s.ops)
	ed.Frame(nopHost{}, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 1100, Y: 800}, Scale: 2}, s, s)
}

// Scrolling ~1.5 lines per frame through a 100k-line file: steady state.
func BenchmarkFrameScroll(b *testing.B) {
	s, ed := headlessSurface(), benchEditor(100_000)
	runFrame(s, ed)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ed.Event(nopHost{}, port.ScrollEvent{Delta: port.Point{Y: 31}})
		runFrame(s, ed)
	}
}

// Jumping to an unseen region: every visible line is shaped cold.
func BenchmarkFrameJumpCold(b *testing.B) {
	s, ed := headlessSurface(), benchEditor(100_000)
	runFrame(s, ed)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// a new region each time; positions repeat only after ~3,800 distinct
		// lines, beyond Gio's 1,000-paragraph layout LRU, so shaping is cold
		ed.Event(nopHost{}, port.ScrollEvent{Delta: port.Point{Y: -1e9}})
		ed.Event(nopHost{}, port.ScrollEvent{Delta: port.Point{Y: float32((i*997)%99_000) * 21}})
		runFrame(s, ed)
	}
}

// Typing one character then deleting it (so the line does not grow): the
// edited line reshapes, every other line hits the cache.
func BenchmarkFrameType(b *testing.B) {
	s, ed := headlessSurface(), benchEditor(100_000)
	runFrame(s, ed)
	ti := ed.TextInput()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		a, _ := ti.Selection()
		if i%2 == 0 {
			ti.ReplaceText(a, a, "x")
		} else {
			ti.ReplaceText(a-1, a, "")
		}
		runFrame(s, ed)
	}
}

// TestSelfWakeWithoutWakeable: the surface's own wake (gaining the
// keyboard, handle) reaches Gio for a client that is not port.Wakeable:
// every surface has the goroutine that invalidates (startWaker), so the
// wake no longer depends on the client taking a wake function. That it
// never runs on the caller's thread is TestWakeNeverCallsGioOnCaller.
func TestSelfWakeWithoutWakeable(t *testing.T) {
	s := &surface{client: &focusClient{}}
	if _, ok := s.client.(port.Wakeable); ok {
		t.Fatal("focusClient is Wakeable; the test needs one that is not")
	}
	called := make(chan struct{}, 1)
	defer s.startWaker(func() { called <- struct{}{} })()
	s.wakeUp()
	select {
	case <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("wakeUp on a surface whose client is not Wakeable never invalidated the window")
	}
}
