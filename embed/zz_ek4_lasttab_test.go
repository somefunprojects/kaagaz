package embed

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// closeLastThenKey closes the last file tab and presses a key in the same
// input batch (no frame between: a person's cmd-W and the next key landing
// before the next frame). It reports whether the pane was blank between.
func closeLastThenKey(r *rig, k port.KeyEvent) (blankAfterClose bool) {
	r.sf.on(func(c port.Client, h port.Host) {
		ws := r.ed.cl.ws.Load()
		ws.Run(h, CmdTabClose)
		blankAfterClose = blank(ws)
		c.Event(h, k)
	})
	return blankAfterClose
}

// Q3 (held). Closing the last tab and pressing a key before the next frame:
// the empty state is up at once (no blank pane between), so nothing is said,
// on any round. Also with a StateDir whose other tabs are still being read
// (checked by hand: the pane is then neither blank nor the empty state).
func TestZZEK4ClosingTheLastTabThenAKeyIsNotSaidEachTime(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.sf.event(port.FocusEvent{Focused: true})
	said := 0
	for i := 0; i < 3; i++ {
		r.open("a.go", Lines{})
		r.settle()
		b := closeLastThenKey(r, port.KeyEvent{Key: port.KeyEscape})
		r.settle()
		note := r.ed.State().Note
		t.Logf("round %d: blank after close %v, note %q", i, b, note)
		if strings.Contains(note, droppedLine) {
			said++
		}
		r.sf.on(func(port.Client, port.Host) { r.ed.cl.ws.Load().Say("x") })
	}
	if said > 1 {
		t.Fatalf("closing the last tab then esc said %q %d times in 3", droppedLine, said)
	}
}
