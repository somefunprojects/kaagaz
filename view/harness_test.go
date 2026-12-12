package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/selection"
)

const (
	testW   = 800
	statusH = 26              // Space.StatusStrip: 24 at 13 px, so 26 in the harness's 14 (R78)
	testH   = 20*21 + statusH // 20 lines of 21 px
	testCW  = 8               // fake shaper's cell
)

// harness drives an Editor through the fake surface: no window, no GPU.
type harness struct {
	t    testing.TB
	ed   *Editor
	doc  *Document
	host *nopHost
	now  time.Time // the buffer's clock (undo grouping)
}

func newHarnessDoc(t testing.TB, mk func(opts buffer.Options) *Document) *harness {
	x := &harness{t: t, host: &nopHost{}, now: time.Unix(1_700_000_000, 0)}
	x.doc = mk(buffer.Options{Now: func() time.Time { return x.now }})
	x.ed = NewEditor(x.doc, port.FontSpec{Family: "Mono", Size: 14})
	x.ed.Event(x.host, port.FocusEvent{Focused: true})
	x.frame()
	return x
}

func newHarness(t testing.TB, text string) *harness {
	return newHarnessDoc(t, func(o buffer.Options) *Document { return NewDocument(text, o) })
}

func (x *harness) frame() *recCanvas {
	c := &recCanvas{}
	x.ed.Frame(x.host, port.FrameInfo{Now: time.Now(), Size: port.Point{X: testW, Y: testH}, Scale: 2}, c, fakeShaper{W: testCW})
	if c.depth != 0 {
		x.t.Fatalf("unbalanced canvas stack: %d", c.depth)
	}
	return c
}

// pause moves the buffer's clock: a pause longer than the history's group
// delay ends an undo group.
func (x *harness) pause(d time.Duration) { x.now = x.now.Add(d) }

// do runs a command by name.
func (x *harness) do(name string) { x.doArgs(name, Args{}) }

func (x *harness) doN(name string, n int) {
	for range n {
		x.do(name)
	}
}

func (x *harness) doArgs(name string, a Args) Result {
	x.t.Helper()
	undo := name == "edit.undo" || name == "edit.redo"
	if undo {
		x.frame() // the person presses having seen the text (R60b(3))
	}
	res, err := x.ed.Exec(x.host, name, a)
	if err == nil && undo && x.ed.UndoPending() {
		// the press went to the change (R60b): the person presses again,
		// having seen it highlighted (a press before that frame only shows it)
		x.frame()
		res, err = x.ed.Exec(x.host, name, a)
	}
	if err != nil {
		x.t.Fatal(err)
	}
	x.deliverPaste()
	return res
}

// key presses a key: only tests of the keymap use it.
func (x *harness) key(k port.Key, m port.Mods) {
	x.ed.Event(x.host, port.KeyEvent{Key: k, Mods: m})
	x.deliverPaste()
}

// cmd presses cmd-<letter>, with extra modifiers.
func (x *harness) cmd(r rune, m port.Mods) {
	x.ed.Event(x.host, port.KeyEvent{Key: port.KeyRune, Rune: r, Mods: m | port.ModCmd})
	x.deliverPaste()
}

// deliverPaste answers a paste request the way a backend does: later, with
// the clipboard's text.
func (x *harness) deliverPaste() {
	for x.host.paste > 0 {
		x.host.paste--
		x.ed.Event(x.host, port.PasteEvent{Text: x.host.clip})
	}
}

// typ types text the way the backend delivers committed keys: one
// ReplaceText per character, over the main selection.
func (x *harness) typ(s string) {
	for _, r := range s {
		a, b := x.ed.Selection()
		x.ed.ReplaceText(min(a, b), max(a, b), string(r))
	}
}

// at is the view point in the middle of the cell at (line, cell), where
// cell counts fake-shaper cells from the line start. frac shifts within the
// cell (0 = its left edge).
func (x *harness) at(line int, cell float32) port.Point {
	return port.Point{X: x.ed.textX() + cell*testCW, Y: x.ed.lineTop(line) + 10}
}

func (x *harness) press(line int, cell float32, clicks int, m port.Mods) {
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerPress, Pos: x.at(line, cell), Clicks: clicks, Mods: m})
}

func (x *harness) dragTo(line int, cell float32) {
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerDrag, Pos: x.at(line, cell)})
}

func (x *harness) release() {
	x.ed.Event(x.host, port.PointerEvent{Kind: port.PointerRelease})
}

func (x *harness) click(line int, cell float32, clicks int, m port.Mods) {
	x.press(line, cell, clicks, m)
	x.release()
}

func (x *harness) text() string { return x.ed.Text() }

// sel formats the selections: "5" a caret, "2>7" forward, "7<2" backward
// (anchor first), "*" after the main range when there are several.
func (x *harness) sel() string {
	s := x.ed.Selections()
	var parts []string
	for i, r := range s.Ranges() {
		p := fmt.Sprint(r.Head)
		switch {
		case r.Anchor < r.Head:
			p = fmt.Sprintf("%d>%d", r.Anchor, r.Head)
		case r.Anchor > r.Head:
			p = fmt.Sprintf("%d<%d", r.Anchor, r.Head)
		}
		if len(s.Ranges()) > 1 && i == s.MainIndex() {
			p += "*"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " ")
}

func (x *harness) wantSel(want string) {
	x.t.Helper()
	if got := x.sel(); got != want {
		x.t.Errorf("selection %q, want %q", got, want)
	}
}

func (x *harness) wantText(want string) {
	x.t.Helper()
	if got := x.text(); got != want {
		x.t.Errorf("text %q, want %q", got, want)
	}
}

func (x *harness) setSel(main int, rs ...selection.Range) {
	x.ed.sync()
	x.ed.setSel(main, rs...)
}

func numbered(n int) string {
	var sb strings.Builder
	for i := range n {
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	return sb.String()
}
