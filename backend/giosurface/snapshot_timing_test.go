package giosurface

// The cost of Snapshot's lock on the view's own frames: typed-key frames
// (the input method's insertText, then the frame that draws it) on the
// input-method rig (ime_gio_test.go: this package's build on Gio's
// router), each timed with the lock handleLocked takes around it. Logs
// only; not under -short.
//
//	go test -run TestSnapshotLockFrameCost -v ./backend/giosurface

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"image"

	"gioui.org/app"
	"gioui.org/layout"
	"gioui.org/unit"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

func TestSnapshotLockFrameCost(t *testing.T) {
	if testing.Short() {
		t.Skip("a measurement")
	}
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, "func f%d(a, b int) int { return a*b + %d } // a line of code\n", i, i)
	}
	g := newIMERig(t, sb.String(), 10, 1, true)
	g.s.w = new(app.Window) // never opened: a caret blink's timed wake does nothing (the rig has none)
	var times, with, without []time.Duration
	for i := range 600 {
		g.w.insertText(string(rune('a'+i%26)), noRange)
		g.now = g.now.Add(16 * time.Millisecond)
		g.ops.Reset()
		gtx := layout.Context{
			Ops: &g.ops, Now: g.now, Source: g.w.queue.Source(),
			Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Exact(rigSize),
		}
		locked := i%2 == 1 // paired: every other frame without the lock
		t0 := time.Now()
		if locked {
			frameLock(g.s)
		}
		g.s.build(gtx, g.now, rigSize)
		if locked {
			frameUnlock(g.s)
		}
		d := time.Since(t0)
		g.w.queue.Frame(&g.ops)
		g.w.updateState()
		if i >= 100 { // warm
			if locked {
				times = append(times, d)
				with = append(with, d)
			} else {
				without = append(without, d)
			}
		}
	}
	med := func(x []time.Duration) time.Duration { slices.Sort(x); return x[len(x)/2] }
	slices.Sort(times)
	t.Logf("typed-key frame: median %v p90 %v (n=%d)", times[len(times)/2], times[len(times)*9/10], len(times))
	t.Logf("paired: with the lock %v, without %v (n=%d each)", med(with), med(without), len(with))
}

func frameLock(s *surface)   { s.clientMu.Lock() }
func frameUnlock(s *surface) { s.clientMu.Unlock() }

// How long a capture of a large pane (1400x900 points at 2x, the real
// editor with 2000 lines) holds the view's frames: a frame of the view's
// asked just after the capture starts waits this long at most. Logs only.
func TestSnapshotHoldLargePane(t *testing.T) {
	if testing.Short() {
		t.Skip("a measurement")
	}
	skipNoGPU(t)
	r := newSnapRig(t, red)
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, "func f%d(a, b int) int { return a*b + %d } // a line of code\n", i, i)
	}
	r.c.Editor = view.NewEditor(view.NewDocument(sb.String(), buffer.Options{}), testFont)
	r.c.col = 0x00000000 // transparent: the editor shows
	r.v.SetFrame(0, 0, 1400, 900)
	r.paint(image.Pt(2800, 1800), 2)
	var total, waited []time.Duration
	for range 7 {
		start := make(chan struct{})
		var w time.Duration
		done := make(chan struct{})
		go func() {
			<-start
			time.Sleep(time.Millisecond) // the capture has the lock by now
			t0 := time.Now()
			r.paint(image.Pt(2800, 1800), 2)
			w = time.Since(t0)
			close(done)
		}()
		t0 := time.Now()
		close(start)
		if _, err := snap(t, r.v, 5*time.Second, nil); err != nil {
			t.Fatal(err)
		}
		total = append(total, time.Since(t0))
		<-done
		waited = append(waited, w)
	}
	slices.Sort(total)
	slices.Sort(waited)
	t.Logf("capture 2800x1800 px: median %v (range %v-%v); a view frame asked 1 ms in: median %v (range %v-%v), its own work included",
		total[3], total[0], total[6], waited[3], waited[0], waited[6])
}
