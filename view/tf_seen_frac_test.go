package view

import (
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
)

// R93 must not refuse a selection that IS wholly on screen: fractional
// glyph advances, a line over 32 KB not wrapped, and one wrapped (branch
// tf-seen-frac, after an independent review of replace).

func fracFrame(x *harness, w float32) {
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: testH}, Scale: 2}, &recCanvas{}, fakeShaper{W: w})
}

// fracHarness is newHarness whose every frame, the first too, shapes with
// advance w (a face's advances never change under one editor).
func fracHarness(t *testing.T, text string, w float32) *harness {
	x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
	x.doc = NewDocument(text, buffer.Options{Now: func() time.Time { return x.now }})
	x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	return x
}

// seenAfterJump jumps to [a, b), paints a few frames with advance w, and
// reports whether the selection counts as seen and whether its rows and
// columns were inside the view by the layout painted.
func seenAfterJump(t *testing.T, text string, wrap bool, w float32, a, b int) bool {
	t.Helper()
	x := fracHarness(t, text, w)
	e := x.ed
	e.Wrap = wrap
	fracFrame(x, w)
	fracFrame(x, w)
	e.Jump(x.host, a, b)
	for range 3 {
		fracFrame(x, w)
	}
	e.TextView()
	return e.SeenAsIs(a, b, true)
}

func TestTFSeenFracAdvances(t *testing.T) {
	for _, w := range []float32{7.3, 8.6, 6.66667, 9.1} {
		for _, wrap := range []bool{false, true} {
			// short lines: the selection in the middle of line 3, on screen
			text := strings.Repeat("alpha beta gamma delta epsilon\n", 10)
			a := strings.Index(text[60:], "gamma") + 60
			if !seenAfterJump(t, text, wrap, w, a, a+len("gamma delta")) {
				t.Errorf("advance %v, wrap %v: a selection on screen refused", w, wrap)
			}
			// a whole line selected
			if !seenAfterJump(t, text, wrap, w, 31, 61) {
				t.Errorf("advance %v, wrap %v: a whole line on screen refused", w, wrap)
			}
			// far right of a long line, revealed sideways
			long := "start " + strings.Repeat("x ", 3000) + "beta end\nnext\n"
			at := strings.Index(long, "beta")
			if !wrap && !seenAfterJump(t, long, wrap, w, at, at+4) {
				t.Errorf("advance %v: a jump far right of a long line refused after its frames", w)
			}
		}
	}
}

func TestTFSeenFracOver32KB(t *testing.T) {
	line := strings.Repeat("abcdefghij ", 4000) // 44 KB
	text := "top\n" + line + "TARGET here " + strings.Repeat("z ", 200) + "\nnext\n"
	at := strings.Index(text, "TARGET")
	for _, w := range []float32{testCW, 7.3} {
		if !seenAfterJump(t, text, false, w, at, at+len("TARGET")) {
			t.Errorf("advance %v, wrap off: a selection on a 44 KB line, scrolled into view, refused", w)
		}
		if !seenAfterJump(t, text, true, w, at, at+len("TARGET")) {
			t.Errorf("advance %v, wrap on: a selection on a 44 KB line, its row on screen, refused", w)
		}
		mid := strings.Index(text, "abcdefghij ") + 33000
		if !seenAfterJump(t, text, false, w, mid, mid+10) {
			t.Errorf("advance %v, wrap off: 10 bytes at 33 KB into the line refused", w)
		}
		if !seenAfterJump(t, text, true, w, mid, mid+10) {
			t.Errorf("advance %v, wrap on: 10 bytes at 33 KB into the line refused", w)
		}
	}
}

// Keys manager's causes for replace, asked of the comment keys: a selection
// nearly the view's width on a line over 32 KB, jumped to from the line's
// end and from its start (the long-line layout reveals the caret again);
// fractional advances at the reveal's edge.
func TestTFSeenFracWideOnLongLine(t *testing.T) {
	line := strings.Repeat("abcdefghij ", 4000)
	text := "top\n" + line + "\nnext\n"
	for _, w := range []float32{testCW, 7.4, 9.1} {
		cols := int(float32(testW-60) / w) // about the text area's cells
		for _, span := range []int{cols / 2, cols - 12, cols - 9} {
			for _, at := range []int{4 + 33000, 4 + 100, 4 + len(line) - span - 3} {
				if !seenAfterJump(t, text, false, w, at, at+span) {
					t.Errorf("advance %v: %d bytes at %d (view ~%d cells) refused", w, span, at, cols)
				}
			}
		}
		if seenAfterJump(t, text, false, w, 4+33000, 4+33000+cols+20) { // control: wider than the view
			t.Errorf("advance %v: %d bytes, wider than the view, counted as seen", w, cols+20)
		}
	}
}

// (c'): wrapped text wholly on screen acts: markdown (hanging rows), and an
// excerpt of a multibuffer (a List, wrapped).
func TestTFSeenFracWrappedMarkdownAndExcerpt(t *testing.T) {
	md := "# Title\n\n> > - [x] " + strings.Repeat("word ", 40) + "END\n\nafter\n"
	x := newHarnessDoc(t, func(o buffer.Options) *Document {
		d := NewDocument(md, o)
		d.Path = "notes.md"
		return d
	})
	e := x.ed
	e.Markdown, e.Wrap = true, true
	x.frame()
	a := strings.Index(md, "word word")
	b := strings.Index(md, "END") + 3
	e.Jump(x.host, a, b)
	x.frame()
	x.frame()
	e.TextView()
	if !e.SeenAsIs(a, b, true) {
		t.Error("markdown: a wrapped selection wholly on screen refused")
	}
	doc := NewDocument("one\n"+strings.Repeat("word ", 60)+"END\nthree\n", buffer.Options{})
	it, _ := excerptOf(t, 11, doc, 0, doc.Buf.Snapshot().Text().LineStart(3))
	src := &listSrc{snap: &listSnap{items: []Item{it}}}
	l := NewList(src, port.FontSpec{Family: "mono", Size: 12})
	l.Wrap = true
	lx := &listHarness{t: t, l: l, src: src, h: &nopHost{}, now: time.Unix(1000, 0), W: 600, H: 400}
	t.Cleanup(l.Close)
	l.Event(lx.h, port.FocusEvent{Focused: true})
	lx.frame()
	l.FocusItem(lx.h, 11)
	ed := l.EditorOf(11)
	s, f := 4, 4+len(strings.Repeat("word ", 60))+3
	ed.Jump(lx.h, s, f)
	lx.frame()
	ed.TextView()
	if !ed.SeenAsIs(s, f, true) {
		t.Error("excerpt: a wrapped selection wholly on screen refused")
	}
}
