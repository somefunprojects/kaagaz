package fyneembed

import (
	"testing"

	"fyne.io/fyne/v2"
)

// Promise: SetFrame called from Layout -> place() must not re-enter sync() or
// call back into the view while SetFrame is still on the stack; Show() during
// placement should defer sync instead of re-entering SetFrame.
func TestNeonResizePlaceSetFrameReentersSyncViaShow(t *testing.T) {
	r := newRig(t, nil)
	depth, maxDepth := 0, 0
	did := false
	r.ed.onFrame = func() {
		depth++
		if depth > maxDepth {
			maxDepth = depth
		}
		if !did {
			did = true
			r.win.Resize(fyne.NewSize(860, 450))
			r.p.Show() // calls p.sync() directly while p.placing == true
		}
		depth--
	}
	r.win.Resize(fyne.NewSize(800, 450))
	if maxDepth > 1 {
		t.Fatalf("Layout->place->SetFrame re-entered sync and called SetFrame inside SetFrame (depth %d)", maxDepth)
	}
	settle(r.q)
	r.wantFrame("after deferred sync")
}

// Promise: SetFrame called from Layout -> place() must not re-enter sync() when
// Hide() is invoked from a callback during SetFrame; hiding must wait until
// placement returns (via the deferred sync).
func TestNeonResizePlaceSetFrameReentersSyncViaHide(t *testing.T) {
	r := newRig(t, nil)
	reentered := false
	did := false
	r.ed.onFrame = func() {
		if !did {
			did = true
			r.p.Hide() // calls p.sync() directly while p.placing == true
			if r.ed.hidden {
				reentered = true
			}
		}
	}
	r.win.Resize(fyne.NewSize(800, 450))
	if reentered {
		t.Fatalf("Layout->place->SetFrame re-entered sync via Hide() and called SetHidden(true) inside SetFrame")
	}
	settle(r.q)
	if !r.ed.hidden {
		t.Fatal("after deferred sync, hidden pane left view shown")
	}
}
