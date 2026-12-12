package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
)

// The view is placed in the host's layout pass (place), with the deferred
// sync still queued behind it, once however many layouts came (DECISIONS.md,
// "Resize"). Fyne's test driver runs fyne.Do at once; the rig's p.later
// holds the deferred sync, so "placed before the queue ran" is seen here.

func TestLayoutPlacesTheViewBeforeTheDeferredSync(t *testing.T) {
	r := newRig(t, nil)
	n := r.ed.frames
	r.win.Resize(fyne.NewSize(900, 500))
	r.wantFrame("in the layout pass")
	if r.ed.frames == n {
		t.Fatal("no SetFrame in the layout pass")
	}
	if len(*r.q) != 1 {
		t.Fatalf("%d deferred syncs queued, want 1 (the backstop, once)", len(*r.q))
	}
	settle(r.q)
	r.wantFrame("after the deferred sync")
}

func TestLayoutStormQueuesOneSyncAndNoRepeatFrames(t *testing.T) {
	r := newRig(t, nil)
	n := r.ed.frames
	for i := 0; i < 50; i++ {
		r.win.Resize(fyne.NewSize(float32(700+4*i), 450))
		r.p.Refresh() // a Refresh with no new size: no new frame
	}
	// Two at most per step: the split moves the pane (Move), then sizes it
	// (Layout); both in the same turn, so one transaction shows the last.
	if got := r.ed.frames - n; got > 100 {
		t.Fatalf("%d SetFrame for 50 resizes", got)
	}
	if len(*r.q) != 1 {
		t.Fatalf("%d deferred syncs queued after 50 resizes, want 1", len(*r.q))
	}
	r.wantFrame("after the storm")
	m := r.ed.frames
	settle(r.q)
	if r.ed.frames != m {
		t.Fatal("the deferred sync set the frame again although nothing moved")
	}
}

func TestMoveWithoutResizePlacesTheView(t *testing.T) {
	var box *fyne.Container
	r := newRig(t, func(p *Pane) fyne.CanvasObject {
		box = container.NewWithoutLayout(p)
		p.Resize(fyne.NewSize(250, 300))
		return box
	})
	r.sync()
	r.wantFrame("start")
	n := r.ed.frames
	r.p.Move(fyne.NewPos(20, 30)) // no Layout: same size
	r.wantFrame("moved")
	if r.ed.frames != n+1 {
		t.Fatalf("%d SetFrame for one move, want 1", r.ed.frames-n)
	}
	r.p.Move(fyne.NewPos(20, 30))
	if r.ed.frames != n+1 || len(*r.q) != 1 {
		t.Fatalf("a move to the same place: %d SetFrame, %d queued", r.ed.frames-n-1, len(*r.q))
	}
}

// A layout that comes while sync or place is calling the view (a host
// callback, the editor's view running Gio) does not place again inside it:
// the deferred sync does, after.
func TestNoPlacementInsideSyncOrPlace(t *testing.T) {
	r := newRig(t, nil)
	depth, worst, grow := 0, 0, true
	r.ed.onFrame = func() {
		depth++
		if depth > worst {
			worst = depth
		}
		if grow {
			grow = false
			r.win.Resize(r.win.Canvas().Size().AddWidthHeight(40, 0)) // lays out again, now
		}
		depth--
	}
	r.win.Resize(fyne.NewSize(800, 450)) // place -> SetFrame -> Resize -> Layout
	if worst > 1 {
		t.Fatalf("SetFrame ran inside SetFrame (depth %d)", worst)
	}
	settle(r.q)
	r.wantFrame("after the deferred sync")

	grow = true
	r.p.Refresh()
	r.win.Resize(fyne.NewSize(700, 450)) // place, inside which the grow; then from sync too
	settle(r.q)
	r.sync() // and sync -> SetFrame -> Resize -> Layout
	settle(r.q)
	if worst > 1 {
		t.Fatalf("SetFrame ran inside SetFrame (depth %d)", worst)
	}
	r.wantFrame("settled")
}

func TestPlaceLeavesHiddenAndEmptyToSync(t *testing.T) {
	r := newRig(t, nil)
	r.p.Hide()
	settle(r.q)
	if !r.ed.hidden {
		t.Fatal("hidden pane, view shown")
	}
	n := r.ed.frames
	r.win.Resize(fyne.NewSize(820, 480))
	if r.ed.frames != n || !r.ed.hidden {
		t.Fatalf("hidden pane: %d SetFrame in the layout pass, hidden %v", r.ed.frames-n, r.ed.hidden)
	}
	r.p.Show()
	r.win.Content().Refresh() // the split lays the shown pane out again
	settle(r.q)
	r.sync()
	r.wantFrame("shown again")

	// No width: place sets no empty frame, sync hides the view.
	var box *fyne.Container
	r2 := newRig(t, func(p *Pane) fyne.CanvasObject {
		box = container.NewWithoutLayout(p)
		p.Resize(fyne.NewSize(250, 300))
		return box
	})
	r2.sync()
	n = r2.ed.frames
	r2.p.Resize(fyne.NewSize(0, 300))
	if r2.ed.frames != n {
		t.Fatalf("an empty pane: SetFrame %v in the layout pass", r2.ed.frame)
	}
	settle(r2.q)
	if !r2.ed.hidden {
		t.Fatal("an empty pane: the view stays shown")
	}
}

func TestPlaceAfterCloseAndWhileTheScaleChanges(t *testing.T) {
	r := newRig(t, nil)
	r.nat.k = 3 // the window and the canvas between sizes, or a new scale
	n := r.ed.frames
	r.win.Resize(fyne.NewSize(880, 470))
	if r.ed.frames != n {
		t.Fatalf("points per unit changed: %d SetFrame in the layout pass (sync's)", r.ed.frames-n)
	}
	settle(r.q)
	pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(r.p)
	if want := pos.X * 3; r.ed.frame[0] != want {
		t.Fatalf("after sync: x %v, want %v", r.ed.frame[0], want)
	}

	if err := r.p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	settle(r.q)
	n = r.ed.frames
	r.win.Resize(fyne.NewSize(640, 420))
	r.p.Move(fyne.NewPos(3, 3))
	settle(r.q)
	if r.ed.frames != n {
		t.Fatal("a closed pane placed the view")
	}
}

func TestTwoPanesEachPlacedInTheLayoutPass(t *testing.T) {
	test.NewTempApp(t)
	w := test.NewTempWindow(t, nil)
	mk := func() (*Pane, *fakeEditor, *[]func()) {
		ed := &fakeEditor{}
		p := newPane(w, &fakeNative{h: 0x1234, k: 2, key: true, win: w}, Options{}, nil, nil, nil)
		p.ed = ed
		q := new([]func())
		p.later = func(f func()) { *q = append(*q, f) }
		return p, ed, q
	}
	a, ea, qa := mk()
	b, eb, qb := mk()
	w.SetContent(container.NewHSplit(a, b))
	w.Resize(fyne.NewSize(600, 400))
	settle(qa)
	settle(qb)
	a.sync()
	b.sync()
	w.Resize(fyne.NewSize(1000, 400))
	for _, c := range []struct {
		p  *Pane
		ed *fakeEditor
	}{{a, ea}, {b, eb}} {
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(c.p)
		sz := c.p.Size()
		if want := [4]float32{pos.X * 2, pos.Y * 2, sz.Width * 2, sz.Height * 2}; c.ed.frame != want {
			t.Fatalf("pane at %v: frame %v, want %v", pos, c.ed.frame, want)
		}
	}
}

// The class of the review's two (Show, Hide inside place's SetFrame): a
// focus move inside it does not call the view there either, but after.
func TestNoFocusCallInsidePlace(t *testing.T) {
	r := newRig(t, nil)
	r.win.Canvas().Unfocus()
	settle(r.q)
	inside, did := -1, false
	r.ed.onFrame = func() {
		if !did {
			did = true
			n := len(r.ed.focusOps)
			r.win.Canvas().Focus(r.p) // FocusGained -> do(actFocusView)
			inside = len(r.ed.focusOps) - n
		}
	}
	r.win.Resize(fyne.NewSize(800, 450))
	if !did {
		t.Fatal("no SetFrame in the layout pass")
	}
	if inside != 0 {
		t.Fatalf("%d focus calls to the view inside SetFrame", inside)
	}
	settle(r.q)
	if !r.ed.focused {
		t.Fatalf("after the pass the view was not focused (ops %v)", r.ed.focusOps)
	}
}
