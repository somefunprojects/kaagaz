package ui

// Reviewer of E1 (R80.1): the SMALLs.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Promise 3: a caret key puts the caret in code again, also where it already
// is at the end it goes to. At 49057a1 each of these comments.
func TestRev12E1CaretKeyWhereTheCaretIs(t *testing.T) {
	for _, c := range []struct {
		name string
		key  port.Key
	}{{"home at the line's start", port.KeyHome}, {"up on the first line", port.KeyUp}, {"left at the start", port.KeyLeft}} {
		t.Run(c.name, func(t *testing.T) {
			r := newR801(t)
			r.goTo("package a")
			r.press(r.head(), 1)
			r.stroke(c.key, 0)
			r.commentsOn(c.name, "package a")
		})
	}
}

// Promise 2: the input method taking back its marked text types nothing.
func TestRev12E1CancelledCompositionIsNotTyping(t *testing.T) {
	r := newR801(t)
	ti := r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "k")
	ti.SetMarkedRange(a, a+1) // composing
	r.frames()
	r.press(r.head(), 1)
	ti.ReplaceText(a, a+1, "") // cancelled
	r.refused("after a composition was cancelled")
}

// Promise 1: the empty space at the pane's left edge is the pane's too.
func TestRev12E1DividersGripInThePane(t *testing.T) {
	r := newR801(t)
	p := port.Point{X: r.w.reviewRect().Min.X + 1, Y: r.w.reviewRect().Max.Y - 3}
	if !in(r.w.reviewRect(), p) {
		t.Fatal("premise: not in the review pane")
	}
	r.press(p, 1)
	r.refused("after a press inside the pane's left edge")
}

// Promise 1, from a host's button with no key bound: a sentence, no command id.
func TestRev12E1SentenceWithNoKeyBound(t *testing.T) {
	r := newR801(t)
	r.press(r.head(), 1)
	keys := Keymap{keys: map[string][]port.Stroke{}}
	for id, ks := range r.w.keymap().keys {
		if id != CmdComment {
			keys.keys[id] = ks
		}
	}
	r.w.cfg.Keys = &keys
	r.w.Run(r.s.h, CmdComment)
	if m := r.w.Message(); m == "" || strings.Contains(m, CmdComment) {
		t.Fatalf("the host's button said %q", m)
	}
}
