package embed

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
)

// rev-tabs-d: the session's layout fields, attacked. Promise 7: which side
// has the keys, the orientation, the divider's share and the review's side
// are saved and restored. capture writes them; putSides puts them back only
// when the second side kept file tabs.

// layoutAfterRestart runs fn on a fresh view of root, closes it, opens
// another and returns its layout once the tabs are back.
func layoutAfterRestart(t *testing.T, fn func(ws *ui.Workspace, h port.Host)) (before, after ui.SidesLayout, ws2 func(func(*ui.Workspace, port.Host))) {
	t.Helper()
	root, dir := stateRoot(t)
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.open("a.go", Lines{})
	r.settle()
	r.onWS(fn)
	r.settle()
	r.onWS(func(ws *ui.Workspace, _ port.Host) { before = ws.LayoutState() })
	r.closeNow()
	r2 := newRig(t, Options{Root: root, StateDir: dir})
	r2.reopened()
	r2.settle()
	r2.onWS(func(ws *ui.Workspace, _ port.Host) { after = ws.LayoutState() })
	t.Cleanup(r2.closeNow)
	return before, after, r2.onWS
}

// The default sides (files first, the review second) turned to bottom: the
// second side holds no file tab, so nothing puts the orientation back.
func TestRevTabsDSessionKeepsBottomWithReviewOnlySecond(t *testing.T) {
	before, after, _ := layoutAfterRestart(t, func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdSplitTurn)
	})
	if !before.Bottom {
		t.Fatalf("setup: not turned: %+v", before)
	}
	if after.Bottom != before.Bottom {
		t.Fatalf("orientation not restored: before %+v after %+v", before, after)
	}
}

// The review moved into the first side (one side, everything in it): its
// side is saved (reviewSide 0) but comes back in a second side.
func TestRevTabsDSessionKeepsReviewInFirstSide(t *testing.T) {
	before, after, _ := layoutAfterRestart(t, func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdReviewPane)
		ws.Run(h, ui.CmdTabToFirst)
	})
	if before.ReviewSide != 0 {
		t.Fatalf("setup: review in side %d", before.ReviewSide)
	}
	if after.ReviewSide != 0 {
		t.Fatalf("the review's side not restored: before %+v after %+v", before, after)
	}
}

// Front's ruling (2026-11-24): a review the person closed stays closed
// after a restart; only a session with no saved state opens with it.
func TestRevTabsDSessionClosedReviewStaysClosed(t *testing.T) {
	_, _, on := layoutAfterRestart(t, func(ws *ui.Workspace, h port.Host) {
		ws.Run(h, ui.CmdReviewPane)
		ws.Run(h, ui.CmdTabClose)
		if ws.Focus() == "review" {
			t.Errorf("setup: the review did not close")
		}
	})
	on(func(ws *ui.Workspace, h port.Host) {
		if ws.Focus() == "review" {
			t.Errorf("restart: the keys in a review that was closed")
		}
		ws.Run(h, ui.CmdOtherSide)
		if ws.Focus() == "review" {
			t.Errorf("restart: the closed review is open again (%q)", ws.Message())
		}
		for range 3 {
			ws.Run(h, ui.CmdTabNext)
			if ws.Focus() == "review" {
				t.Errorf("restart: the closed review is a tab again")
				return
			}
		}
	})
}
