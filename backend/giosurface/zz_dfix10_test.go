package giosurface

import (
	"reflect"
	"testing"
)

// D fix 10 (milestone review, wm finding). The toolkit's own Focus as its
// window comes back (Fyne's FocusGained) is Restore: the platform is asked
// with restore set, so the take is reported as the activation's, never as
// the host's act. A Focus asked since makes it the host's again; a Restore
// never turns a pending Focus into one.
func TestDFix10RestoreAsksRestore(t *testing.T) {
	v, n, _ := testView(ViewOptions{}, true)
	v.captured()
	v.SetFrame(0, 0, 10, 10)
	n.take()
	v.Restore()
	wantOps(t, "Restore", n.take(), viewOp{kind: opFocus, restore: true})
	v.Blur()
	n.take()
	v.Restore()
	v.Focus()
	wantOps(t, "Restore then Focus", n.take(), viewOp{kind: opFocus, restore: true}, viewOp{kind: opFocus})

	v2, n2, _ := testView(ViewOptions{}, true)
	v2.Focus() // pending: not attached yet
	v2.Restore()
	v2.captured()
	v2.SetFrame(0, 0, 10, 10)
	wantOps(t, "pending Focus, then Restore", n2.take(), frameOp(0, 0, 10, 10), showOp, viewOp{kind: opFocus})
}

// A claim and a blur in flight resolve to the platform's owner: a take a
// Blur, SetHidden(true) or Close undid before the next settle is never
// told (the platform does not hold it then); a take after it is, with its
// own cause. The host is told states: never a loss for a gain it was not
// told.
func TestDFix10StaleGainNotReported(t *testing.T) {
	var l causeLog
	v, p, m := truthView(t, true, l.on)
	p.setKey(true)
	drain(m)
	v.Focus() // the take, FocusHost
	v.Blur()  // applied before any settle ran
	drain(m)
	p.press() // a take after the blur: the person's
	drain(m)
	want := causeLog{has: []bool{true}, cause: []FocusCause{FocusPress}}
	if !reflect.DeepEqual(l, want) {
		t.Errorf("reports %v %v, want %v %v", l.has, l.cause, want.has, want.cause)
	}

	v.Blur()
	drain(m)
	l = causeLog{}
	p.press()
	v.SetHidden(true) // before the press's settle
	drain(m)
	if len(l.has) != 0 {
		t.Errorf("a gain told after SetHidden(true) undid it: %v %v", l.has, l.cause)
	}
}

// A take noted while the view owns the keyboard already leaves no cause
// behind for a later gain: the settle after it consumes it.
func TestDFix10NoteWhileOwningConsumed(t *testing.T) {
	var l causeLog
	v, p, m := truthView(t, true, l.on)
	p.press()
	drain(m)
	v.noteCause(FocusPress) // a take while the view owns the keyboard
	v.focusMoved()
	drain(m)
	p.setKey(false)
	drain(m)
	p.setKey(true) // the window came back
	drain(m)
	if got := l.cause[len(l.cause)-1]; got != FocusReactivate {
		t.Errorf("gain after a take that moved nothing: %v, want reactivate", got)
	}
}
