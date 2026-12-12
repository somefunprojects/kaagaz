package mbuf

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/backend/textsurface"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Breaks Sentence 4.
// In a tiny multibuffer pane where the change cannot be highlighted on screen,
// List.Event forwards the raw ed.msg to List.Say without checking undoSaid /
// markPainted, so the status line says "press again to undo it" even though
// nothing is highlighted on screen.
func TestZZNeonR94S4TinyListSayClaimsPressAgainWithNothingHighlighted(t *testing.T) {
	var b strings.Builder
	for j := 1; j <= 40; j++ {
		fmt.Fprintf(&b, "f0 line %d\n", j)
	}
	v := &revView{t: t, d: newDisk(map[string]string{"f0": b.String()}), now: time.Unix(1_000_000, 0), files: []string{"f0"}}
	v.m = New(v.d)
	t.Cleanup(v.m.Close)
	v.m.Set([]Entry{code("cf0", "f0", 2, 10)})
	v.l = view.NewList(v.m, font)
	t.Cleanup(v.l.Close)
	v.l.ViewUndo, v.l.KeepCaret, v.l.Wrap = true, true, true
	var notes []string
	v.l.Say = func(s string) { notes = append(notes, s) }
	// 8 cols is narrower than the gutter + 4-col wrap floor: nothing of the text can be painted whole.
	v.sf = textsurface.New(v.l, textsurface.Options{Cols: 8, Rows: 6})
	v.sf.Send(port.FocusEvent{Focused: true})
	v.m.Rebuild()
	v.frame()
	v.frame()

	v.typeAt("f0", 5, "AAA ")
	v.sf.Send(key(false))
	v.frame()
	v.frame()

	if len(notes) > 0 && strings.Contains(notes[len(notes)-1], "press again") {
		t.Fatalf("Sentence 4 broken: List.Say emitted %q in a tiny 8-col pane where nothing is highlighted", notes[len(notes)-1])
	}
}
