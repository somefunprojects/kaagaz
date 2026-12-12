package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"

	"github.com/somefunprojects/kaagaz/port"
)

// Promise 1: on a 200,000-line file no drag frame of the thumb takes over
// ~16 ms. With find open on a word of every line, the file pane's lane asks
// Decor for the whole text every frame (scrollbar.go scrollTicks): every
// match is made a span, merged with the comments' (withFind) and sorted,
// once a frame, while he drags.
func TestZZRevscrDragCostWithFindOn200kLines(t *testing.T) {
	loadbudget.Watch(t)
	var b strings.Builder
	for i := range 200_000 {
		fmt.Fprintf(&b, "line %d beta\n", i)
	}
	w, s := newFind(t, map[string]string{"a.go": b.String()})
	s.chord('f', 0)
	s.typ("beta")
	s.settle()
	if w.inp == nil || w.FindCount() == "" {
		t.Fatal("premise: find is not open")
	}
	med, p90 := revscrDrag(s)
	t.Logf("find %s: drag frame median %v, p90 %v", w.FindCount(), med, p90)
	if p90 > loadbudget.Budget(16*time.Millisecond) {
		t.Errorf("drag frames of a 200,000-line file with find on take %v at the 90th percentile (median %v), over 16 ms; with find closed, ~0.6 ms (Control)", p90, med)
	}
}

// revscrDrag drags the file pane's thumb from its top down 30 frames and
// gives the median frame and the 90th percentile.
func revscrDrag(s *surface) (med, p90 time.Duration) {
	f := s.w.fileRect()
	p := port.Point{X: f.Max.X - 8, Y: f.Min.Y + 2}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1})
	s.frame()
	var took []time.Duration
	for i := range 30 {
		s.w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X, Y: p.Y + float32(i*7)}})
		t0 := time.Now()
		s.frame()
		took = append(took, time.Since(t0))
	}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p})
	s.frame()
	slices.Sort(took)
	return took[len(took)/2], took[len(took)*9/10] // the median and the 90th percentile
}

// The same drag with find closed: the frame's cost without the lane's
// find ticks (the control of the test above; it passes).
func TestZZRevscrDragCostControl(t *testing.T) {
	var b strings.Builder
	for i := range 200_000 {
		fmt.Fprintf(&b, "line %d beta\n", i)
	}
	_, s := newFind(t, map[string]string{"a.go": b.String()})
	med, most := revscrDrag(s)
	t.Logf("no find: drag frame median %v, p90 %v", med, most)
}
