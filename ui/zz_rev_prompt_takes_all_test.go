package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// BIG; also fails on editor cbbfb6787 (by reading: on editor even the first
// Esc cancels the wait and drops the lookup; on 73a5be213 the first Esc keeps
// them, and the held-Esc repeat that heldKeyEvent suppresses still runs heard
// before heldKeyEvent because w.modal is already nil).
func TestZZRevPromptTakesAllHeldEscRepeatChangesBehind(t *testing.T) {
	t.Run("walk_waiting", func(t *testing.T) {
		r, release := ptaWalkWaiting(t)
		before := ptaNow(r.w)
		// First Esc cancels the prompt (modalKey sets modalHeld=true); a held
		// key auto-repeat arrives before KeyRelease and is suppressed by
		// heldKeyEvent, so it belongs to the prompt's Esc and must change
		// nothing behind it.
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() {
			t.Fatal("premise: Esc did not close the prompt")
		}
		if !r.w.modalHeld {
			t.Fatal("premise: modalHeld not set on cancelling Esc")
		}
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		r.w.Event(r.s.h, port.KeyRelease{Key: port.KeyEscape})
		if r.w.rv.code.landAfter == nil || r.w.touches != before.touches || r.w.keys != before.keys {
			t.Fatalf("held Esc repeat after cancelling prompt changed behind it: waiting %v, touches %d->%d, keys %d->%d, msg %q",
				r.w.rv.code.landAfter != nil, before.touches, r.w.touches, before.keys, r.w.keys, r.w.Message())
		}
		release()
		r.s.until("the step landed", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
		r.frames()
		if r.w.rv.here == nil || r.w.Message() != ptaLanded {
			t.Fatalf("after held-Esc Cancel the step did not land: here %v, %q", r.w.rv.here != nil, r.w.Message())
		}
	})

	t.Run("walk_highlight", func(t *testing.T) {
		r := ptaBehind["walk highlight"](t)
		before := ptaNow(r.w)
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() {
			t.Fatal("premise: Esc did not close the prompt")
		}
		r.w.Event(r.s.h, port.Stroke{Key: port.KeyEscape})
		r.w.Event(r.s.h, port.KeyRelease{Key: port.KeyEscape})
		r.s.frame()
		if r.w.rv.here == nil || r.w.keys != before.keys || r.w.touches != before.touches {
			t.Fatalf("held Esc repeat after cancelling prompt dropped walk highlight: here %v, touches %d->%d, keys %d->%d",
				r.w.rv.here != nil, before.touches, r.w.touches, before.keys, r.w.keys)
		}
	})

	t.Run("pending_lookup", func(t *testing.T) {
		r := newDefRig(t)
		finish := defPhases[0].start(r)
		ptaPromptOver(t, r.w, r.h, r.w.cur.doc)
		r.frame()
		keys := r.w.keys
		r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
		if r.w.CloseModalOpen() {
			t.Fatal("premise: Esc did not close the prompt")
		}
		r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
		r.w.Event(r.h, port.KeyRelease{Key: port.KeyEscape})
		r.frame()
		if r.w.keys != keys || strings.Contains(r.w.Message(), "discarded") {
			t.Fatalf("held Esc repeat after cancelling prompt dropped pending lookup: keys %d->%d, %q", keys, r.w.keys, r.w.Message())
		}
		finish()
		r.settle()
		r.wantAt("b.go", "Helper")
	})
}

// SMALL; passes on editor cbbfb6787 when answered via TestAnswerCloseModal
// (by reading: editor's endModal did not call cancelLandWait; fails on
// 73a5be213 because endModal calls cancelLandWait for every non-Cancel outcome
// even when CloseTab closes an unrelated file tab and the review stays open).
func TestZZRevPromptTakesAllCloseOtherTabDropsWalkLanding(t *testing.T) {
	r := newGitOrderRig(t)
	if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
	t.Cleanup(release)
	r.w.Run(r.s.h, CmdCallNext)
	<-started
	if r.w.rv.code.landAfter == nil || r.w.Message() != ptaWait {
		t.Fatalf("premise: waiting %v, %q", r.w.rv.code.landAfter != nil, r.w.Message())
	}
	// Make unrelated file tab other.txt dirty, then ask to close ONLY other.txt
	// (CloseTab via host CloseFile, leaving the review tab open).
	ed := r.w.FileEditor()
	ed.TextInput().ReplaceText(0, 0, "unsaved\n")
	if err := r.w.CloseFile(r.s.h, "other.txt"); err != errAsking {
		t.Fatalf("premise: CloseFile(other.txt) err = %v, want errAsking", err)
	}
	r.s.frame()
	if !r.w.CloseModalOpen() || r.w.modal.why != CloseTab {
		t.Fatalf("premise: modal open=%v why=%v", r.w.CloseModalOpen(), r.w.modal)
	}
	r.w.TestAnswerCloseModal(ChooseDiscardAll)
	if r.w.reviewTab() == nil {
		t.Fatal("premise: closing other.txt closed the review tab")
	}
	release()
	r.s.until("the read landed", func() bool { return !r.w.Busy() && !r.w.codeBuilding() })
	r.frames()
	if r.w.rv.here == nil || r.w.Message() != ptaLanded {
		t.Fatalf("closing unrelated tab other.txt dropped the review's waiting walk landing: here %v, waiting %v, %q",
			r.w.rv.here != nil, r.w.rv.code.landAfter != nil, r.w.Message())
	}
}
