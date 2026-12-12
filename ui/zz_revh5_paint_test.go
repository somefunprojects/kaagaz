package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

// rev-h5: the display bound went from 16 KiB to 64 KiB. A box holding a
// comment at the limit, painted at 320 px (the narrowest, most rows): the
// first frame and every frame after (the text unchanged) must fit a frame
// budget. Loose bound (wall clock), so it is not -short.
func TestZZRevH5BoxAtLimitPaintCost(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("wall-clock bound; runs in scripts/check full")
	}
	l, _ := newLoop(t)
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.settle()
	cost := func(n int, width float32) (first, steady time.Duration) {
		v := comments.View{Comment: comments.Comment{State: comments.Open, Author: comments.Human}}
		v.ID = comments.ID("c_revh5_" + strings.Repeat("n", n%7+1))
		v.Path = "no-such-file"
		v.Body = strings.TrimSpace(strings.Repeat("some words of a comment ", n/24+1))[:n]
		paint := func() {
			w.box.frame++
			parts, _ := w.boxParts(paneRight, []*comments.View{&v}, width)
			p := parts[0]
			var c inkCanvas
			w.paintBox(paneRight, 0, parts, &c, testShaper{W: 8}, port.R(0, 0, width, p.h+200), port.R(0, 0, width, 400))
		}
		t0 := time.Now()
		paint()
		first = time.Since(t0)
		const k = 20
		t0 = time.Now()
		for i := 0; i < k; i++ {
			paint()
		}
		return first, time.Since(t0) / k
	}
	for _, n := range []int{16 << 10, comments.MaxText} {
		f, st := cost(n, 320)
		t.Logf("%d bytes at 320 px: first frame %v, then %v a frame", n, f, st)
		if st > loadbudget.Budget(8*time.Millisecond) {
			t.Errorf("%d bytes: %v a frame with nothing changed (budget 8 ms at 120 Hz)", n, st)
		}
		if f > loadbudget.Budget(50*time.Millisecond) {
			t.Errorf("%d bytes: first frame %v", n, f)
		}
	}
}

// rev-h5: typing in the comment box when it holds near 64 KiB (the box
// now lets the person get there): each keystroke and its frame within a
// frame budget, at 320 px wide.
func TestZZRevH5TypingInAFullBoxCost(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("wall-clock bound; runs in scripts/check full")
	}
	l, _ := newLoop(t)
	defer l.Close()
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 320, Y: 600}
	s.settle()
	d := s.driver()
	if err := d.GoTo("func Dist"); err != nil {
		t.Fatal(err)
	}
	s.frame() // the target line painted (R84)
	d.Chord('K', port.ModCmd)
	s.frame()
	words := strings.Repeat("some words of a comment ", comments.MaxText/24)
	d.Type(words[:comments.MaxText-200])
	s.frame()
	if txt, ok := w.ComposerText(); !ok || len(txt) < comments.MaxText-200 {
		t.Fatalf("box open %v holds %d bytes; message %q", ok, len(txt), w.Message())
	}
	const k = 40
	t0 := time.Now()
	for i := 0; i < k; i++ {
		d.Type("y")
		s.frame()
	}
	per := time.Since(t0) / k
	t.Logf("a keystroke and its frame in a %d-byte box: %v", comments.MaxText-200, per)
	if per > loadbudget.Budget(16*time.Millisecond) {
		t.Errorf("%v a keystroke in a full box (budget 16 ms)", per)
	}
}
