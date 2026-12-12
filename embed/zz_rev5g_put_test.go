package embed

// Fifth review of G (R84): the put record (Editor.Put, codeMoved) against the
// person's own edits and other views. Promise 6: a person working normally
// (press, then the comment key after the frame painted, typing their own
// edits) is never refused; promise 5: the key acts on the place the person
// last put.

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// r5Pressed puts the caret at the start of line's text, as a person's press.
func (p *ev12) r5PressStart(line int, text string) {
	p.t.Helper()
	at, _ := p.seeLine(line, text)
	p.press(at, 1, 0)
}

// r5Keyed: the comment key after the frame painted must open a box, and the
// comment must reach Deliver on want.
func (p *ev12) r5Keyed(how string, want ev12Want) {
	p.t.Helper()
	p.settle()
	p.commentKey()
	if !p.composing() {
		p.t.Fatalf("REFUSED IN ORDINARY USE: %s, the frame painted, then the comment key: %q", how, p.note())
	}
	p.say(g84Words)
	p.send()
	p.wantOne(want)
}

// The person presses the start of line 10 and presses backspace: line 10
// joins line 9, the caret on the joined line, painted. The comment key then
// is ordinary use. The put record's start maps into line 9's end (not a
// line start), so Put() is false and the key says "the code changed as you
// pressed" (it did not: the person typed).
func TestZZRev5gJoinByBackspaceThenKey(t *testing.T) {
	for _, s := range ev12CodeSurfaces {
		t.Run(string(s), func(t *testing.T) {
			root, head := r4Roots()[0].mk(t)
			p := ev12New(t, root, head, "")
			p.into(s, r4File)
			p.r5PressStart(10, "target new")
			p.sf.key(port.KeyBackspace, 0)
			p.frame()
			p.r5Keyed("press line 10's start, backspace (join)", r4At(9, "bodyItarget new"))
		})
	}
}

// The person puts the caret at the end of line 9 (a press past its text)
// and presses delete: line 10 joins it. Same as above from the other side.
func TestZZRev5gJoinByDeleteThenKey(t *testing.T) {
	for _, s := range []ev12Surface{ev12File, ev12Multi} {
		t.Run(string(s), func(t *testing.T) {
			root, head := r4Roots()[0].mk(t)
			p := ev12New(t, root, head, "")
			p.into(s, r4File)
			_, end := p.seeLine(9, "bodyI")
			p.press(port.Point{X: end.X + 40, Y: end.Y}, 1, 0)
			p.sf.key(port.KeyDelete, 0)
			p.frame()
			p.r5Keyed("press past line 9's end, delete (join)", r4At(9, "bodyItarget new"))
		})
	}
}

// The same with the host: press line 10, the host shows other.go, then
// r4File again (no lines: the caret is where the person put it), painted.
// Refusing is ruled ("another view took its place"), but the sentence must
// say why: the code did not change.
func TestZZRev5gHostAwayAndBackSaysWhy(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.open("other.go", Lines{})
	p.settle()
	p.open(r4File, Lines{})
	p.settle()
	p.commentKey()
	if p.composing() {
		return
	}
	if n := p.note(); strings.Contains(n, "code changed") {
		t.Errorf("WRONG WHY: nothing in %s changed since the press; the refusal says %q", r4File, n)
	}
}

// cmd-X with a caret and no selection: does it cut the whole line? If so the
// caret is on the next line, the person's own edit, painted: the key must
// comment there.
func TestZZRev5gCutLineThenKey(t *testing.T) {
	root, head := r4Roots()[0].mk(t)
	p := ev12New(t, root, head, "")
	p.into(ev12File, r4File)
	p.press(p.r4Line(10, "target new"), 1, 0)
	p.sf.chord('X', 0)
	p.frame()
	t.Logf("after cmd-X: %q", p.text()[:80])
	if strings.Contains(p.text(), "target new") {
		t.Skip("cmd-X with no selection cuts nothing here")
	}
	p.r5Keyed("press line 10, cmd-X (the line cut)", r4At(10, "second new"))
}
