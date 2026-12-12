package main

import (
	"fmt"
	"reflect"
	"time"

	"fyne.io/fyne/v2"
)

// Fyne (GLFW driver) holds back the Tapped of a click on a DoubleTappable
// (the terminal) for DoubleTapDelay after the release, in case a second
// click comes, then delivers it: Terminal.Tapped focuses the terminal. A
// tap still held when a later step runs lands in that step: at bc40571 it
// landed while the dialog of "dialog gone: back, focused" was up
// (canvas.Focus falls back to the content's focus manager under an
// overlay), so Fyne's focus came back to the terminal, not the pane (17 of
// 30 guest config-runs; stack: waitForDoubleTapEnded -> Terminal.Tapped).
// That is Fyne's behaviour in any Fyne app, not the pane's; the self-test
// must not start the next step before the tap it caused has landed.
//
// Fyne has no public way to ask whether a tap is held: its window keeps the
// clicked object in mouseLastClick from the release until the tap is
// delivered (or a second click makes it a double tap). heldTap reads that
// field; ok is false when the window has no such field (another driver or
// a Fyne that changed), and the caller falls back to waiting the delay out.
func heldTap(win any) (held, ok bool) {
	v := reflect.ValueOf(win)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return false, false
	}
	f := v.Elem().FieldByName("mouseLastClick")
	if !f.IsValid() || f.Kind() != reflect.Interface {
		return false, false
	}
	return !f.IsNil(), true
}

// tapHeld: main thread (Fyne writes the field there).
func (s *selfTest) tapHeld() (held, ok bool) {
	main0(func() { held, ok = heldTap(s.win) })
	return held, ok
}

// tapLanded waits until the tap of a click just made on o has been
// delivered. A click Fyne does not hold (the editor's view, which Fyne
// never sees) leaves no state to wait on: it gets the old pause, so that
// what the click does (the window manager's focus on click, the view's
// take) is over before the checks after it look (a check of who has the
// keyboard holds already when the clicked pane had it before).
func (s *selfTest) tapLanded(o fyne.CanvasObject) {
	delay := fyne.CurrentApp().Driver().DoubleTapDelay()
	if _, dbl := o.(fyne.DoubleTappable); !dbl {
		time.Sleep(delay + 150*time.Millisecond)
		return
	}
	if _, ok := s.tapHeld(); !ok {
		fmt.Println("NOTE Fyne's held tap cannot be read (no mouseLastClick): waiting the double-tap delay out")
		time.Sleep(delay + 150*time.Millisecond)
		return
	}
	// The click reaches Fyne after synth sends it; the tap is held at
	// least delay from then, far longer than waitFor's poll.
	waitFor(2*time.Second, func() bool { h, _ := s.tapHeld(); return h })
	waitFor(delay+2*time.Second, func() bool { h, _ := s.tapHeld(); return !h })
}
