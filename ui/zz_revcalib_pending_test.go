package ui

// rev-calib, R72 and promise 2: only R72's list drops a pending answer, and
// one not shown says so.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// BIG, older: openAt withdraws without a word when the target's tab was
// closed while the answer waited its turn (ui/workspace.go, openAt).
func TestZZRevcalibTargetTabClosedWhileWaitingIsNotSilent(t *testing.T) {
	t.Skip("rev-calib BIG, older or beyond this batch, waits for the front's ruling: the target tab closed while waiting drops the answer without a word (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	r := newDefRigOf(t, r74Files())
	r.r74Tab("")
	a := r.click("Helper")
	o := r.w.Place() // a newer request, pending
	a.answer <- r74Answer(wire.LayerIndex, false)
	r.until("the answer taken in", func() bool {
		r.frame()
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		return r.w.checks == 0
	})
	if err := r.w.CloseFile(r.h, "b.go"); err != nil { // the tab, not the window
		t.Fatal(err)
	}
	o.End()
	r.settle()
	if r.w.cur.path != "b.go" && !strings.HasPrefix(r.w.Message(), notShownHead) {
		t.Fatalf("the answer was dropped without a word: in %s, strip %q", r.w.cur.path, r.w.Message())
	}
}
