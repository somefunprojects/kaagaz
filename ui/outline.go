package ui

import (
	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// The outline (ui/DECISIONS "Outline"): in a Go file the header's path
// ends with the top-level declaration at the caret; a press on that crumb
// drops the file's top-level funcs, methods and types in the crumbs'
// dropdown, read at the press. A row jumps there, as go to line does, if
// the text is still the one it was read from.

// outlineKey is the dropdown's dir while it is the outline, and crumbAt's
// answer on the declaration's crumb: no directory's path.
const outlineKey = "\x00outline"

// declCrumbOf is a file header's last crumb: the declaration at ed's caret.
func (w *Workspace) declCrumbOf(ed *view.Editor) string {
	if ed == nil {
		return ""
	}
	s, _ := ed.DeclAtCaret()
	return display.SafeLine(s)
}

// openOutline shows the outline of the current text in the dropdown, the
// caret's declaration marked and in view; it keeps the scroll of an
// outline already open (the list read again).
func (w *Workspace) openOutline(h port.Host) bool {
	es, _, at, ready, ok := w.cur.ed.Outline()
	if !ok {
		return false
	}
	if !ready { // a big file's parse runs elsewhere: filled by the frame after it ends (fillOutline)
		w.dropdown = &dirList{dir: outlineKey, rows: []dirRow{{text: "Loading symbols…"}}, reading: true, side: w.fileSide(), ed: w.cur.ed}
		h.Invalidate()
		return true
	}
	rows := make([]dirRow, len(es))
	nth := map[string]int{}
	for i, e := range es {
		t := display.SafeLine(e.Label)
		rows[i] = dirRow{name: t, text: t, nth: nth[t], here: i == at}
		nth[t]++
	}
	if len(rows) == 0 {
		rows = []dirRow{{text: "no functions or types here"}}
	}
	d := &dirList{dir: outlineKey, rows: rows, side: w.fileSide(), ed: w.cur.ed}
	if was := w.dropdown; was.open() && was.dir == outlineKey && !was.reading {
		d.scroll = was.scroll
	} else if at > 2 {
		d.scroll = float32(at-2) * w.th.Space.NoticeRow // paintDrop clamps it
	}
	w.dropdown = d
	h.Invalidate()
	return true
}

// jumpOutline is a press on an outline row as painted: the declaration it
// names (its label, the nth of that label) is looked up in the current
// text, whatever changed since, and the caret goes alone to the start of
// its line by the jump rule, the keys in the file. Gone: one line, and
// the list is read again. Never by an older text's offsets: while the
// current text is being parsed, one line and nothing more.
func (w *Workspace) jumpOutline(h port.Host, row dirRow) {
	ed := w.cur.ed
	es, _, _, ready, ok := ed.Outline()
	switch {
	case !ok:
		w.closeDrop(h)
		w.say("Outline unavailable: file is too large")
		return
	case !ready:
		w.say("Loading symbols — try again")
		return
	}
	n := 0
	for _, e := range es {
		if display.SafeLine(e.Label) != row.name {
			continue
		}
		if n++; n <= row.nth {
			continue
		}
		w.closeDrop(h)
		if m := ed.Selections(); len(m.Ranges()) > 1 || !m.Main().Empty() || m.Main().Head != e.Off {
			w.jumpTo(h, ed, e.Off, e.Off)
		} else {
			w.quietly(func() { w.jumpTo(h, ed, e.Off, e.Off) }) // nothing moves: no step back that goes nowhere
		}
		w.setFocus(h, paneLeft)
		return
	}
	w.say("%s is no longer in the file", row.name)
	w.openOutline(h)
}

// showOutline is the command: the outline, as a press on the crumb opens
// it, while the file pane's header shows the crumb; else nothing.
func (w *Workspace) showOutline(h port.Host) bool {
	if w.target() != paneLeft || !w.focusIs(kindFile) || w.lay.fileHead.Decl.W <= 0 {
		return false
	}
	return w.openOutline(h)
}

// fillOutline reads an outline that was waiting for its parse again, at
// each frame until it is there (or the file is no longer one that has one).
func (w *Workspace) fillOutline(h port.Host) {
	if d := w.dropdown; d.open() && d.reading && !w.openOutline(h) {
		w.closeDrop(h)
	}
}
