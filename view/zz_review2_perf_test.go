package view

// Review 2: measurements. Nothing here fails by itself except where stated.
//
//	go test ./view -run xxx -bench ZZReview2 -benchtime 2000x
//	Z2_PERF=1 go test ./view -run ZZReview2Cost -v -timeout 20m

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// The first review's small-file keystroke: one typed character plus one
// frame on a 200-line file. Also compiled against the commit before the fix
// round (the file uses nothing newer).
func BenchmarkZZReview2SmallKeystroke(b *testing.B) {
	x := newHarness(b, numbered(200))
	x.setSel(0, selection.Caret(700))
	x.frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%8 < 4 {
			x.typ("a")
		} else {
			x.do("delete.charLeft")
		}
		x.frame()
	}
}

func BenchmarkZZReview2SmallKeystrokeNoFrame(b *testing.B) {
	x := newHarness(b, numbered(200))
	x.setSel(0, selection.Caret(700))
	x.frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%8 < 4 {
			x.typ("a")
		} else {
			x.do("delete.charLeft")
		}
	}
}

func BenchmarkZZReview2SmallIdleFrame(b *testing.B) {
	x := newHarness(b, numbered(200))
	x.setSel(0, selection.Caret(700))
	x.frame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x.frame()
	}
}

// Cost per keystroke and per frame on very long lines and on a file of a
// million 2 KB lines (fake shaper: the view's own work only).
//
//	Z2_PERF=1 go test ./view -run ZZReview2Cost -v -timeout 20m      (adds 500 MB)
func TestZZReview2Cost(t *testing.T) {
	if testing.Short() {
		t.Skip("measurement")
	}
	med := func(n int, f func()) time.Duration {
		ds := make([]time.Duration, n)
		for i := range ds {
			t0 := time.Now()
			f()
			ds[i] = time.Since(t0)
		}
		slices.Sort(ds)
		return ds[n/2]
	}
	type doc struct {
		name string
		mk   func() string
		big  bool
	}
	unit := "lorem ipsum dolor sit amet 0123456789 "
	docs := []doc{
		{"1 line of 5 MB, ASCII", func() string { return strings.Repeat(unit, (5<<20)/len(unit)) }, false},
		{"1 line of 5 MB, one é per 200 bytes", func() string { return strings.Repeat(strings.Repeat(unit, 5)+"é ", (5<<20)/(5*len(unit)+3)) }, false},
		{"1 line of 50 MB, ASCII", func() string { return strings.Repeat(unit, (50<<20)/len(unit)) }, false},
		{"1,000,000 lines of 2 KB", func() string { return strings.Repeat(strings.Repeat(unit, 2048/len(unit))+"\n", 1_000_000) }, false},
		{"1 line of 500 MB, ASCII", func() string { return strings.Repeat(unit, (500<<20)/len(unit)) }, true},
	}
	for _, d := range docs {
		if d.big && os.Getenv("Z2_PERF") == "" {
			continue
		}
		t0 := time.Now()
		text := d.mk()
		n := len(text)
		x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
		x.doc = NewDocument(text, buffer.Options{Now: func() time.Time { return x.now }})
		text = ""
		x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
		x.ed.Event(x.host, port.FocusEvent{Focused: true})
		open := time.Since(t0)
		t0 = time.Now()
		x.frame()
		first := time.Since(t0)
		x.setSel(0, selection.Caret(n/2))
		t0 = time.Now()
		x.frame()
		jump := time.Since(t0)
		idle := med(9, func() { x.frame() })
		key := med(9, func() { x.doArgs("edit.insert", Args{Text: "x"}); x.frame() })
		move := med(9, func() { x.do("cursor.charRight"); x.frame() })
		// two cursors in the same long line: "several edits in one long line
		// in one transaction lay it out again"
		x.setSel(0, selection.Caret(n/2), selection.Caret(n/2+40))
		two := med(5, func() { x.doArgs("edit.insert", Args{Text: "y"}); x.frame() })
		x.setSel(0, selection.Caret(n/2))
		// another writer commits twice between two frames (steps > 1 drops
		// every layout)
		foreign := med(5, func() {
			for range 2 {
				b := x.doc.Buf
				s := b.Snapshot()
				cs, _ := change.New(s.Text().Len(), change.Replace{Start: 0, End: 0, Text: "a"})
				b.Apply(buffer.Tx{Actor: Agent, Base: s.Rev(), Changes: cs})
			}
			x.frame()
		})
		undo := med(5, func() { x.do("edit.undo"); x.frame() })
		t.Logf("%-38s build+open %8v  first frame %10v  jump to middle %10v  idle %9v  keystroke %10v  caret move %9v  2 cursors same line %10v  2 agent edits then frame %10v  undo %10v",
			d.name, open.Round(time.Millisecond), first, jump, idle, key, move, two, foreign, undo)
		x.ed.Close()
		x.doc.Close()
		x, text = nil, ""
		runtime.GC()
	}
}
