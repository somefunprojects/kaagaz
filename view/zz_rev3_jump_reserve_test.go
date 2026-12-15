package view

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/godecl"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// Round 3 of wip/host/result-open-jump: the one line
//
//	y = e.scrollYU() + res
//
// in Editor.jumpTo, which reads the scroll again after jumpSpan and keeps
// the first usableView's reserve. These tests attack the reserve going stale
// while a declarations parse (Go files over godecl.SyncBytes) is pending at
// the jump's start and lands inside jumpSpan, on the TOP row the reserve
// covers, and the short-view / short-file / past-the-end edges.
//
// Helpers from round 2 (zz_rev2_jump_wrapped_test.go) are reused:
// rev2FrameWith, rev2WrappedGo, rev2HookShaper, rev2WantStill,
// rev2WantCentred, editorJumpToRef.

// rev3PendingSetup builds a wrapped Go file with the sticky band on, puts
// line top at the view's top, lets the parse land, then makes a new revision
// (an edit at the end of line editLine, in view) whose parse is pending. It
// returns the harness, the frame size, the wake channel and a hook shaper
// that, the first time a line containing trigger is shaped while the parse
// is pending, waits for that parse to land (so it lands inside jumpSpan's
// measureUp). sawPending reports that the hook fired while the parse was
// still pending.
func rev3PendingSetup(t *testing.T, top, editLine int, trigger string) (x *harness, w, ht float32, hook rev2HookShaper, fired, sawPending *atomic.Bool) {
	t.Helper()
	origSync := godecl.SyncBytes
	t.Cleanup(func() { godecl.SyncBytes = origSync })
	godecl.SyncBytes = 64

	src, _, _, _ := rev2WrappedGo()
	x = newHarness(t, src)
	x.doc.Path = "p.go"
	x.ed.Sticky = true
	x.ed.Wrap = true
	wake := make(chan struct{}, 8)
	x.ed.SetWake(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	w = float32(340) + laneZone(&x.ed.Theme)
	ht = float32(testH)
	base := fakeShaper{W: testCW}
	waitReady := func(what string) {
		for deadline := time.Now().Add(3 * time.Second); !x.doc.decls.Ready(uint64(x.ed.rev)); {
			if time.Now().After(deadline) {
				t.Fatalf("setup: %s: godecl parse did not land", what)
			}
			select {
			case <-wake:
			case <-time.After(2 * time.Millisecond):
			}
		}
	}
	rev2FrameWith(t, x.ed, x.host, w, ht, base)
	x.ed.PutBack(x.ed.text.LineStart(top), top)
	rev2FrameWith(t, x.ed, x.host, w, ht, base)
	waitReady("initial")
	rev2FrameWith(t, x.ed, x.host, w, ht, base)
	if x.ed.TopLine() != top {
		t.Fatalf("setup: top line %d, want %d", x.ed.TopLine(), top)
	}

	le := x.ed.text.LineEnd(editLine)
	if _, err := x.ed.AgentReplace(le, le, " // note"); err != nil {
		t.Fatal(err)
	}
	for len(wake) > 0 {
		<-wake
	}
	x.ed.sync()
	if x.doc.decls.Ready(uint64(x.ed.rev)) {
		t.Fatal("setup: parse already ready before the jump")
	}
	fired, sawPending = &atomic.Bool{}, &atomic.Bool{}
	hook = rev2HookShaper{fakeShaper: base, onShape: func(s string) {
		if fired.Load() || !strings.Contains(s, trigger) {
			return
		}
		fired.Store(true)
		sawPending.Store(!x.doc.decls.Ready(uint64(x.ed.rev)))
		waitReady("mid-jump")
	}}
	return x, w, ht, hook, fired, sawPending
}

// The same case through editor's jumpTo: the reference for Q3(a). It logs
// what editor did; it fails only if editor kept the text still (then the
// branch's movement in the test above would be a BIG, not a SMALL).
func TestZZRev3JRPendingTopRowUncoveredEditorRef(t *testing.T) {
	_, _, lnT, _ := rev2WrappedGo()
	x, _, _, hook, fired, sawPending := rev3PendingSetup(t, lnT, lnT+8, "Tdoc")
	off := x.ed.text.LineStart(lnT) + 2
	aOff, aDy := x.ed.anchorOff, x.ed.anchor.dy
	x.ed.shaper = hook
	x.ed.setSel(0, selection.Caret(off))
	editorJumpToRef(x.ed, off, off)
	if !fired.Load() || !sawPending.Load() {
		t.Fatalf("setup: parse did not land inside the jump (fired %v, pending then %v)", fired.Load(), sawPending.Load())
	}
	moved := x.ed.anchorOff != aOff || x.ed.anchor.dy != aDy
	t.Logf("editor's jumpTo on the uncovered top row: moved=%v (anchor %d/%.2f -> %d/%.2f)", moved, aOff, aDy, x.ed.anchorOff, x.ed.anchor.dy)
	if !moved {
		t.Fatal("editor kept the uncovered top row still: the branch's move is a regression")
	}
}

// Q3(b): pending parse, target on the TOP row inside type T, the parse lands
// inside jumpSpan and a band (type T's first line) covers that row (it is
// painted at the scroll as it was). The
// target must not be left under the band: shown below it, in the middle; a
// second identical jump is still.
func TestZZRev3JRPendingTopRowCoveredShown(t *testing.T) {
	_, _, lnT, _ := rev2WrappedGo()
	x, w, ht, hook, fired, sawPending := rev3PendingSetup(t, lnT+10, lnT+14, "Tdoc")
	off := x.ed.text.LineStart(lnT+10) + 2
	x.ed.Jump(x.host, off, off)
	rev2FrameWith(t, x.ed, x.host, w, ht, hook)
	if !fired.Load() || !sawPending.Load() {
		t.Fatalf("setup: parse did not land inside the jump (fired %v, pending then %v)", fired.Load(), sawPending.Load())
	}
	rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
	rev2WantCentred(t, "covered top row after the parse landed", x.ed, off)
	aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
	rt, rb, _, _ := x.ed.RowInView(off)
	x.ed.Jump(x.host, off, off)
	rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
	rev2WantStill(t, "repeat jump to the once-covered row", x.ed, off, aOff, aDy, tl, rt, rb)
}

// Q3(c): the top row is inside type T (a band once the parse lands; the
// row reserved while it is pending), the parse lands mid-jump: the bottom
// row and the first row under the top row are wholly in view in both views
// and stay still.
func TestZZRev3JRPendingBandAtTopInViewRowsStill(t *testing.T) {
	_, _, lnT, _ := rev2WrappedGo()
	for _, which := range []string{"bottom", "under_band"} {
		t.Run(which, func(t *testing.T) {
			// the parse lands in jumpSpan's layout outside the view: for
			// the bottom row in its measureDown below the view (Field40 is
			// not laid out yet), for the row under the band in its
			// measureUp above it (Field5)
			trigger := "Field40 "
			if which == "under_band" {
				trigger = "Field5 "
			}
			x, w, ht, hook, fired, sawPending := rev3PendingSetup(t, lnT+10, lnT+12, trigger)
			var off int
			if which == "under_band" {
				off = x.ed.text.LineStart(lnT+11) + 2
			} else {
				for ln := lnT + 11; ln < x.ed.text.LineCount(); ln++ {
					o := x.ed.text.LineStart(ln) + 2
					_, bot, vh, _ := x.ed.RowInView(o)
					if bot > vh {
						break
					}
					off = o
				}
			}
			aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
			rt, rb, vh, _ := x.ed.RowInView(off)
			if rt < x.ed.lineH-0.5 || rb > vh {
				t.Fatalf("setup: target %.2f..%.2f not wholly below the top row of %.2f", rt, rb, vh)
			}
			x.ed.Jump(x.host, off, off)
			rev2FrameWith(t, x.ed, x.host, w, ht, hook)
			if !fired.Load() || !sawPending.Load() {
				t.Fatalf("setup: parse did not land inside the jump (fired %v, pending then %v)", fired.Load(), sawPending.Load())
			}
			rev2WantStill(t, "band at top, parse lands mid-jump: "+which, x.ed, off, aOff, aDy, tl, rt, rb)
		})
	}
}

// Q4: a pane shorter than minRows (no band, no reserve), a Go file with the
// band on and pending parse: a row in view is still; one out of view is
// shown; a second identical jump is still.
func TestZZRev3JRShortPaneJump(t *testing.T) {
	_, _, lnT, _ := rev2WrappedGo()
	x, w, _, hook, _, _ := rev3PendingSetup(t, lnT+10, lnT+11, "Tdoc")
	ht := float32(statusH + 2*21) // two rows: under minRows
	rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
	if !x.ed.short() {
		t.Fatalf("setup: pane of %.1f px is not short", x.ed.viewH())
	}
	off := x.ed.text.LineStart(x.ed.TopLine()+1) + 2
	aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
	rt, rb, vh, _ := x.ed.RowInView(off)
	if rt < 0 || rb > vh+0.5 {
		t.Fatalf("setup: second row %.2f..%.2f not in view %.2f", rt, rb, vh)
	}
	x.ed.Jump(x.host, off, off)
	rev2FrameWith(t, x.ed, x.host, w, ht, hook)
	rev2WantStill(t, "short pane: second row", x.ed, off, aOff, aDy, tl, rt, rb)

	out := x.ed.text.LineStart(lnT+40) + 2
	x.ed.Jump(x.host, out, out)
	rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
	top, bot, vh2, _ := x.ed.RowInView(out)
	if top < -0.5 || bot > vh2+0.5 {
		t.Fatalf("short pane: target %.2f..%.2f not shown in %.2f", top, bot, vh2)
	}
	aOff, aDy, tl = x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
	x.ed.Jump(x.host, out, out)
	rev2FrameWith(t, x.ed, x.host, w, ht, fakeShaper{W: testCW})
	rev2WantStill(t, "short pane: repeat", x.ed, out, aOff, aDy, tl, top, bot)
}

// Q4: a Go file shorter than the view, wrapped, band on: every line is in
// view and a jump to any of them is still. And the view scrolled past the
// end (the last row at the top, under a band of func M): a jump to the last
// line is shown under the band, and a repeat is still.
func TestZZRev3JRShortFileAndPastEnd(t *testing.T) {
	th := DefaultTheme(true)
	w := float32(340) + laneZone(&th)
	ht := float32(testH)
	sh := fakeShaper{W: testCW}

	t.Run("file_shorter_than_view", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("package p\n\n// " + strings.Repeat("wrapped comment words ", 6) + "\nfunc F() {\n")
		for i := range 6 {
			fmt.Fprintf(&b, "\t_ = %d\n", i)
		}
		b.WriteString("}\n")
		x := newHarness(t, b.String())
		x.doc.Path = "p.go"
		x.ed.Wrap, x.ed.Sticky = true, true
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		for ln := 0; ln < x.ed.text.LineCount(); ln++ {
			off := x.ed.text.LineStart(ln)
			aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
			rt, rb, _, _ := x.ed.RowInView(off)
			x.ed.Jump(x.host, off, off)
			rev2FrameWith(t, x.ed, x.host, w, ht, sh)
			rev2WantStill(t, fmt.Sprintf("short file line %d", ln), x.ed, off, aOff, aDy, tl, rt, rb)
		}
	})

	t.Run("past_end_last_row_at_top", func(t *testing.T) {
		src, _, _, lnM := rev2WrappedGo()
		x := newHarness(t, src)
		x.doc.Path = "p.go"
		x.ed.Wrap, x.ed.Sticky = true, true
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		last := x.ed.text.LineCount() - 2 // the "}" of M; the last line is empty
		x.ed.PutBack(x.ed.text.LineStart(last-1), last-1)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		if !x.ed.band.ok || x.ed.band.line != lnM {
			t.Fatalf("setup: expected band on lnM=%d, got ok=%v line=%d", lnM, x.ed.band.ok, x.ed.band.line)
		}
		// the row under the band, wholly in view: still
		off := x.ed.text.LineStart(last)
		aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ := x.ed.RowInView(off)
		x.ed.Jump(x.host, off, off)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "past end: row under band", x.ed, off, aOff, aDy, tl, rt, rb)
		// the covered top row: shown, then a repeat is still
		cov := x.ed.text.LineStart(last - 1)
		x.ed.Jump(x.host, cov, cov)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantCentred(t, "past end: covered row", x.ed, cov)
		aOff, aDy, tl = x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
		rt, rb, _, _ = x.ed.RowInView(cov)
		x.ed.Jump(x.host, cov, cov)
		rev2FrameWith(t, x.ed, x.host, w, ht, sh)
		rev2WantStill(t, "past end: repeat", x.ed, cov, aOff, aDy, tl, rt, rb)
	})
}

// Q2 (fold): Go file, band on (wrap off: folds and wrap do not mix), func F folded above the view, the
// view inside func M (band M), a pending parse: a jump into folded F opens
// the fold (keepUnfolded, before jumpTo reads the view) and shows the target
// in the middle under the band; a repeat is still.
func TestZZRev3JRFoldedJumpPending(t *testing.T) {
	src, lnF, _, lnM := rev2WrappedGo()
	origSync := godecl.SyncBytes
	t.Cleanup(func() { godecl.SyncBytes = origSync })
	x := newHarness(t, src)
	x.doc.Path = "p.go"
	x.ed.Sticky, x.ed.Wrap = true, false // folds need wrap off (foldOK)
	th := DefaultTheme(true)
	w, ht := float32(340)+laneZone(&th), float32(testH)
	sh := fakeShaper{W: testCW}
	rev2FrameWith(t, x.ed, x.host, w, ht, sh)
	x.setSel(0, selection.Caret(x.ed.text.LineStart(lnF+1)))
	rev2FrameWith(t, x.ed, x.host, w, ht, sh)
	if !x.ed.Fold() {
		t.Fatal("setup: Fold() returned false")
	}
	rev2FrameWith(t, x.ed, x.host, w, ht, sh)
	if _, ok := x.ed.folded(lnF); !ok {
		t.Fatal("setup: func F did not fold")
	}
	x.ed.PutBack(x.ed.text.LineStart(lnM+10), lnM+10)
	rev2FrameWith(t, x.ed, x.host, w, ht, sh)
	godecl.SyncBytes = 64 // the next revision's parse is off the frame (folded first: Fold reads the parse)
	le := x.ed.text.LineEnd(lnM + 12)
	if _, err := x.ed.AgentReplace(le, le, " // note"); err != nil {
		t.Fatal(err)
	}
	x.ed.sync()
	off := x.ed.text.LineStart(lnF+30) + 2
	x.ed.Jump(x.host, off, off)
	rev2FrameWith(t, x.ed, x.host, w, ht, sh)
	if _, ok := x.ed.folded(lnF); ok {
		t.Fatal("jump into folded F did not open it")
	}
	rev2FrameWith(t, x.ed, x.host, w, ht, sh)
	rev2WantCentred(t, "jump into folded F", x.ed, off)
	aOff, aDy, tl := x.ed.anchorOff, x.ed.anchor.dy, x.ed.TopLine()
	rt, rb, _, _ := x.ed.RowInView(off)
	x.ed.Jump(x.host, off, off)
	rev2FrameWith(t, x.ed, x.host, w, ht, sh)
	rev2WantStill(t, "repeat jump into once-folded F", x.ed, off, aOff, aDy, tl, rt, rb)
}
