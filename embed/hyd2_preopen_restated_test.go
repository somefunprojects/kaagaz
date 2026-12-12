package embed

import (
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// TestHyd2PreOpenFrameRestated restates
// TestZZHyd2LookbgPreOpenFrameThenCloseDisagreesWithLastPainted
// (zz_hyd2_lookbg_order_test.go, skipped in zz_skips_test.go):
//
// The original assumed no workspace exists until the first Open, so a pre-Open
// Frame always took client.Frame's ws == nil path (canvasBeforeWorkspace) and
// painted a single second.Canvas fill. Since mailbox #1 (New spawns loadBook ->
// makeWorkspace -> ui.NewEmpty) and the empty state (w.emptyUp once w.topKnown
// closes), a Frame before any Open either runs before the workspace is made
// (one canvasBeforeWorkspace fill) or runs on the empty workspace (the empty
// state in SetLook's resolved theme, starting with w.th.Panel and painting
// w.th.Canvas in the empty pane when visible).
//
// Promise: both pre-Open states paint using SetLook's theme (never Options.Look's
// first canvas), and after CloseDiscard before any Open, Editor.Look() keeps
// the last look taken (second.Canvas, no rollback).
func TestHyd2PreOpenFrameRestated(t *testing.T) {
	first := view.Theme{Canvas: 0x112233ff}
	second := view.Theme{Light: true, Canvas: 0xaabbccff}
	wantResolved := second.Resolve()

	t.Run("before_workspace", func(t *testing.T) {
		root, dir := stateRoot(t)
		release := olderHoldsStateDir(t, root, dir)
		r := newRig(t, Options{Root: root, StateDir: dir, Look: &first, CloseWait: 50 * time.Millisecond})
		r.ed.SetLook(second)

		if ws := r.ed.cl.ws.Load(); ws != nil {
			t.Fatal("premise: workspace made while older editor held StateDir")
		}
		cv := &fillCanvas{}
		r.sf.on(func(cl port.Client, h port.Host) {
			cl.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 80, Y: 60}, Scale: 1}, cv, testShaper{W: 8})
		})
		if len(cv.fills) != 1 || cv.fills[0] != second.Canvas {
			t.Fatalf("pre-workspace Frame painted %08x, want [%08x]", cv.fills, uint32(second.Canvas))
		}
		painted := cv.fills[0]

		r.ed.CloseDiscard()
		<-r.ed.Done()
		release()

		got, ok := r.ed.Look()
		if !ok || got.Canvas != painted {
			t.Fatalf("after CloseDiscard, Editor.Look().Canvas = %08x (%v), while view last painted %08x", uint32(got.Canvas), ok, uint32(painted))
		}
	})

	t.Run("empty_workspace", func(t *testing.T) {
		r := newRig(t, Options{Root: localRoot(t), Look: &first})
		<-r.ed.ready
		waitFor(t, "empty state shown", func() bool {
			var ok bool
			r.onWS(func(ws *ui.Workspace, _ port.Host) { ok = ws.EmptyShown() })
			return ok
		})

		r.ed.SetLook(second)
		cv := &fillCanvas{}
		r.sf.on(func(cl port.Client, h port.Host) {
			cl.Frame(h, port.FrameInfo{Now: time.Now(), Size: port.Point{X: 900, Y: 700}, Scale: 1}, cv, testShaper{W: 8})
		})
		if len(cv.fills) < 2 || cv.fills[0] != wantResolved.Panel || !slices.Contains(cv.fills, second.Canvas) {
			t.Fatalf("empty-workspace Frame painted %08x, want Panel %08x and Canvas %08x",
				cv.fills, uint32(wantResolved.Panel), uint32(second.Canvas))
		}
		if slices.Contains(cv.fills, first.Canvas) {
			t.Fatalf("empty-workspace Frame leaked old Canvas %08x in %08x", uint32(first.Canvas), cv.fills)
		}

		r.ed.CloseDiscard()
		<-r.ed.Done()

		got, ok := r.ed.Look()
		if !ok || got.Canvas != second.Canvas {
			t.Fatalf("after CloseDiscard, Editor.Look().Canvas = %08x (%v), want %08x", uint32(got.Canvas), ok, uint32(second.Canvas))
		}
	})
}
