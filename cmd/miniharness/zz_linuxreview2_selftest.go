package main

// Linux review 2 (2026-11-20, d-rev2-pane at ba5d305). Finding: the "known
// quirk kept" is not acceptable product behaviour. The terminal focuses
// itself on mouse-down (Terminal.MouseDown) and again when Fyne delivers
// the held Tapped, DoubleTapDelay (300 ms) after the click. A person who
// clicks the terminal and then, within that delay, clicks into the editor
// and types gets the editor for a moment, then the held Tapped moves Fyne's
// focus to the terminal, the pane blurs the view, and the rest of what they
// type goes to the shell (where an Enter runs it). The last click must win.
//
//	go build && ./miniharness -selftest           (macOS; FAIL zz2 quick click)
//	cmd/miniharness/selftest-linux.sh nowm        (guest; FAIL zz2 quick click)

import (
	"time"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/cmd/miniharness/internal/synth"
)

// clickNow clicks the middle of o without waiting out the double-tap delay.
func (s *selfTest) clickNow(o fyne.CanvasObject) {
	main0(func() {
		k := synth.ContentWidth(s.ns) / float64(s.win.Canvas().Size().Width)
		pos := fyne.CurrentApp().Driver().AbsolutePositionForObject(o)
		sz := o.Size()
		synth.Click(s.ns, (float64(pos.X)+float64(sz.Width)/2)*k, (float64(pos.Y)+float64(sz.Height)/2)*k)
	})
}

func (s *selfTest) zzLinuxReview2QuickClick() {
	s.clickNow(s.term)
	time.Sleep(100 * time.Millisecond) // a person's quick second click
	s.clickNow(s.pane)
	time.Sleep(fyne.CurrentApp().Driver().DoubleTapDelay() + 300*time.Millisecond)
	probe := []rune("zxcv")
	ok, detail := s.keysTo(true, s.pane, &probe)
	s.check("zz2 quick click: terminal then editor within the double-tap delay, keys go to the editor", ok, "%s", detail)
	main0(func() { s.win.Canvas().Focus(s.pane) }) // the checks after start from the editor
	waitFor(2*time.Second, func() bool { view, _ := s.focus(); return view })
}
