package ui

// Reviewer of E1 (R80.1), promise 1: cmd-K "says one short sentence". The
// workspace's message is not that: the person has to be able to read it. A
// refusal that paints nothing is a dead key, and what is typed next (meant
// for the box) goes into the code at the old caret.

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

func TestRev12E1TheSentenceIsPainted(t *testing.T) {
	for _, c := range []struct {
		mb    bool
		width float32
	}{{false, 1920}, {false, 1600}, {false, 1280}, {false, 700}, {true, 900}, {true, 700}} {
		t.Run(fmt.Sprintf("multibuffer %v, %v wide", c.mb, c.width), func(t *testing.T) {
			r := newR801(t)
			r.s.size.X = c.width
			if c.mb {
				r.multibuffer()
			}
			// a narrow UI font (6 px a character): the kindest case
			r.w.cache = view.NewShapeCache()
			canvas := &testCanvas{keep: true}
			frame := func() {
				canvas.texts = nil
				r.w.Frame(r.s.h, port.FrameInfo{Now: r.w.now, Size: r.s.size, Scale: 2}, canvas, testShaper{W: 6})
			}
			frame()
			var head port.Point
			if c.mb {
				head = r.mbHead()
			} else {
				head = r.head()
			}
			r.press(head, 1)
			r.cmdK()
			if r.w.comp != nil || !strings.Contains(r.w.Message(), "click a code line first") {
				t.Fatalf("premise: no refusal: %q", r.w.Message())
			}
			frame()
			if !slices.ContainsFunc(canvas.texts, func(s string) bool { return strings.Contains(s, "code line") && strings.Contains(s, "click") }) {
				t.Fatalf("cmd-K opened nothing and painted no word of %q", r.w.Message())
			}
		})
	}
}
