package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// R85b: the enter that closed a box (quick open, go to line) does nothing
// more until its key-up; another key, typed text, a pointer press or the
// window's focus ends that, so it never sticks.

// Held enter in quick open: one file opens, its repeats type nothing into
// it; once let go, enter types again.
func TestR85HeldEnterInQuickOpen(t *testing.T) {
	w, s := newQuick(t, quickFiles)
	s.quickOpen()
	s.typ("dtmain")
	for range 5 { // the press and its repeats
		s.press(port.KeyEnter, 0)
		s.settle()
	}
	if w.inp != nil || w.cur.path != "cmd/dt/main.go" || w.Text() != "package main\n" {
		t.Fatalf("held enter: box %v, shown %s, text %q", w.inp != nil, w.cur.path, w.Text())
	}
	w.Event(s.h, port.KeyRelease{Key: port.KeyEnter})
	s.press(port.KeyEnter, 0)
	s.settle()
	if strings.Count(w.Text(), "\n") != 2 {
		t.Fatalf("enter let go, then pressed: not typed: %q", w.Text())
	}
}

// Held enter in go to line: the caret goes once; its repeats break no line.
func TestR85HeldEnterInGotoLine(t *testing.T) {
	w, s := newTabs(t, "a.go", "b.go")
	s.key("ctrl-G")
	s.typePrompt("2")
	for range 4 {
		s.press(port.KeyEnter, 0)
		s.settle()
	}
	if w.inp != nil || w.cur.doc.Buf.Snapshot().Text().String() != "one\ntwo\n" {
		t.Fatalf("held enter in go to line: box %v, text %q", w.inp != nil, w.cur.doc.Buf.Snapshot().Text().String())
	}
}

// It never sticks: another key's text, a focus change, a pointer press
// each end it; a double tap (press, key-up, press) breaks the line.
func TestR85EnterHoldEnds(t *testing.T) {
	for _, end := range []string{"text", "focus", "press", "key-up"} {
		t.Run(end, func(t *testing.T) {
			w, s := newQuick(t, quickFiles)
			s.quickOpen()
			s.typ("dtmain")
			s.press(port.KeyEnter, 0)
			s.settle()
			switch end {
			case "text":
				s.typeText("x")
			case "focus":
				w.Event(s.h, port.FocusEvent{Focused: false})
				w.Event(s.h, port.FocusEvent{Focused: true})
			case "press":
				r := w.fileRect()
				s.click(port.Point{X: r.Min.X + r.Dx()/2, Y: r.Max.Y - 10}, 1)
			case "key-up":
				w.Event(s.h, port.KeyRelease{Key: port.KeyEnter})
			}
			s.settle()
			s.press(port.KeyEnter, 0)
			s.settle()
			if !strings.Contains(w.Text(), "\n\n") && strings.Count(w.Text(), "\n") < 2 {
				t.Fatalf("after %s, enter was still ignored: %q", end, w.Text())
			}
		})
	}
}
