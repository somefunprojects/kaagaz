// Promise broken (review 1 of ui): a frame stays inside a 60 Hz budget (16 ms) while typing
// with hundreds of comments (DECISIONS doubt "Book.List runs several times a frame").
// Repro: 300 comments on geometry.go, type a letter, paint: each keystroke+frame is measured.
package ui

import (
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/loadbudget"
)

func zzAddComments(t testing.TB, l *Loop, n int) {
	tv := l.W.FileEditor().TextView()
	lines := tv.Text.LineCount()
	for i := 0; i < n; i++ {
		ln := i % (lines - 1)
		a, b := tv.Text.LineStart(ln), tv.Text.LineEnd(ln)
		sel := comments.Selection{Rev: uint64(tv.Rev), Start: a, End: b, Quote: tv.Text.Slice(a, b).String()}
		if _, err := l.Book.Add(Sample, sel, fmt.Sprintf("comment %d on this", i), comments.Human); err != nil {
			t.Fatal(err)
		}
	}
}

func TestZZReview1FrameTimeWithHundredsOfComments(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("wall-clock bound; runs in scripts/check full")
	}
	if raceEnabled {
		t.Skip("16 ms frame budget is wall-clock; the race detector slows every access several times over")
	}
	for _, n := range []int{0, 100, 300, 1000} {
		l, _ := newLoop(t)
		s := newSurface(t, l.W)
		s.settle()
		zzAddComments(t, l, n)
		s.settle()
		d := s.driver()
		d.GoTo("func Dist")
		var ds []time.Duration
		for i := 0; i < 60; i++ {
			t0 := time.Now()
			d.Type("x")
			s.frame()
			ds = append(ds, time.Since(t0))
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		med, p95 := ds[len(ds)/2], ds[len(ds)*95/100]
		t.Logf("comments=%4d  keystroke+frame median %v  p95 %v", n, med, p95)
		l.Close()
		if n <= 300 && p95 > loadbudget.Budget(16*time.Millisecond) {
			t.Errorf("with %d comments a keystroke+frame takes %v at p95 headless (no GPU, no shaping cost), over 16 ms", n, p95)
		}
	}
}

// Same, after a long unsaved session: every comment's range is resolved from
// its stamped revision through every edit since, every frame.
func TestZZReview1FrameTimeAfterManyUnsavedEdits(t *testing.T) {
	loadbudget.Watch(t)
	if testing.Short() {
		t.Skip("wall-clock bound; runs in scripts/check full")
	}
	if raceEnabled {
		t.Skip("16 ms frame budget is wall-clock; the race detector slows every access several times over")
	}
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	s.settle()
	zzAddComments(t, l, 300)
	s.settle()
	d := s.driver()
	d.GoTo("func Dist")
	for _, edits := range []int{0, 2000, 8000} {
		for i := 0; i < edits; i++ {
			d.Type("x")
		}
		var ds []time.Duration
		for i := 0; i < 40; i++ {
			t0 := time.Now()
			d.Type("y")
			s.frame()
			ds = append(ds, time.Since(t0))
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		p95 := ds[len(ds)*95/100]
		t.Logf("300 comments, %5d unsaved edits: keystroke+frame median %v p95 %v", edits, ds[len(ds)/2], p95)
		if p95 > loadbudget.Budget(16*time.Millisecond) {
			t.Errorf("after %d unsaved edits a keystroke+frame takes %v (p95), over 16 ms", edits, p95)
		}
	}
}
