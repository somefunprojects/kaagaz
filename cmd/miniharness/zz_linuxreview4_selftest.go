package main

// Linux review 4 (2026-11-20, d-rev4 at 5aa792d). MEDIUM. After the person
// has selected text in the terminal with the mouse, a file the host opens
// in the editor (embed.Editor.Open, which gives the view the keyboard) no
// longer gets the keyboard: Fyne's window keeps the drag's press in
// mousePressed (a release that ends a drag never clears it), and the pane
// (05365d9, viewFocus / fynePressBeatsRetake) takes every report of the
// view having the keyboard while Fyne "holds a press" and its focus is off
// the pane for the view's own retake on window activation: it blurs the
// view and leaves Fyne's focus on the terminal. What the person then types
// for the editor goes to the shell. embed/fyne's
// TestZZLinuxReview4OpenAfterTerminalSelectionLosesTheKeyboard is the same
// without a display (macOS too).
//
//	testrig/vm/embed.sh        (FAIL zz4 in wm, nowm and wayland)

import (
	"fmt"
	"reflect"
	"time"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
	"github.com/somefunprojects/kaagaz/embed"
)

// zz4Pressed: what Fyne's window holds a press for. Main thread.
func zz4Pressed(win fyne.Window) string {
	v := reflect.ValueOf(win)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return "?"
	}
	f := v.Elem().FieldByName("mousePressed")
	if !f.IsValid() || f.Kind() != reflect.Interface {
		return "?"
	}
	if f.IsNil() {
		return "nothing"
	}
	return f.Elem().Type().String()
}

func (s *selfTest) zzLinuxReview4OpenAfterSelection() {
	if view, _ := s.focus(); !view {
		s.check("zz4 open after a selection in the terminal: precondition, editor has the keyboard", false, "it does not")
		return
	}
	var x0, y0, x1 float64
	main0(func() {
		k := synth.ContentWidth(s.ns) / float64(s.win.Canvas().Size().Width)
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(s.term)
		sz := s.term.Size()
		x0, x1 = (float64(pos.X)+float64(sz.Width)*0.25)*k, (float64(pos.X)+float64(sz.Width)*0.75)*k
		y0 = (float64(pos.Y) + float64(sz.Height)/2) * k
	})
	if !synth.Drag(s.ns, x0, y0, x1, y0) {
		fmt.Println("NOTE zz4 open after a selection in the terminal: skipped (no synthetic drag on this platform)")
		return
	}
	// The drag's press gave the terminal the keyboard; nothing is pending
	// once the double-tap delay is out.
	time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 300*time.Millisecond)
	probe := []rune("uiop")
	ok, detail := s.keysTo(false, s.term, &probe)
	var pressed string
	main0(func() { pressed = zz4Pressed(s.win) })
	if ok && pressed == "nothing" {
		// Under openbox the first synthetic press on a window it had not
		// focused is replayed by its click-to-focus grab and no drag
		// starts; with the terminal focused the next one is a drag.
		synth.Drag(s.ns, x0, y0, x1, y0)
		time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 300*time.Millisecond)
		ok, detail = s.keysTo(false, s.term, &probe)
		main0(func() { pressed = zz4Pressed(s.win) })
	}
	if !ok {
		s.check("zz4 open after a selection in the terminal: precondition, the terminal has the keyboard", false, "%s", detail)
	} else {
		fmt.Printf("NOTE zz4: long after the drag's release Fyne still holds a press for %s\n", pressed)
		// The host opens a file in the editor: no press, the window
		// active all along, the pointer still over the terminal.
		if err := s.pane.Editor().Open(s.file, embed.Lines{}); err != nil {
			s.check("zz4 open after a selection in the terminal: Open", false, "%v", err)
		} else {
			ok, detail = s.keysTo(true, s.pane, &probe)
			s.check("zz4 open after a selection in the terminal: Open gives the editor the keyboard", ok, "%s; Fyne held a press for %s", detail, pressed)
		}
	}
	// The checks after start from the editor, with no press held.
	s.clickOn(s.pane)
	main0(func() { s.win.Canvas().Focus(s.pane) })
	waitFor(2*time.Second, func() bool { view, _ := s.focus(); return view })
}
