package ui

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
)

// New File (cmd-N): a kind of the input slot (find.go) over the file
// pane (as quick open's, the review pane where it alone is shown), its text the shown file's folder. Enter opens the path as every
// opener does (openFile): a file there opens; a missing one is an empty
// tab bound to the path with no base, written by nothing until its first
// save, which is rule W's exclusive create (view: its missing folders are
// made then, never before). A name that is no file, or outside the
// workspace, is refused in the box, which stays.

const inputNewFile inputKind = 9

// Refusals, said in the box.
const (
	newFileNotFile = "Not a file name"
	newFileOutside = "Outside the workspace"
)

// openNewFile is cmd-N: the slot at the top of the file pane holding the
// shown file's folder relative to the root, the caret after it; again
// while open: its text selected.
func (w *Workspace) openNewFile(h port.Host) {
	if w.inp != nil && w.inp.kind == inputNewFile {
		w.inp.ed.SelectRange(paneHost{h}, 0, len(w.inp.ed.Text()))
		return
	}
	w.closeDrop(h)
	dir := ""
	if t := w.cur; t != nil && t.path != "" && !w.isLib(t.path) {
		if d := path.Dir(t.path); d != "." {
			dir = d + "/"
		}
	}
	pane := paneLeft // as quick open's: the review pane where it alone is shown
	if !visible(w.bodyOf(w.fileSide())) && visible(w.bodyOf(w.listSide())) {
		pane = paneRight
	}
	in := w.openInput(h, inputNewFile, pane, dir)
	in.ed.SelectRange(paneHost{h}, len(dir), len(dir)) // the name goes after the folder
	w.syncFocus(h)
}

// newFileGo is enter in the slot: the path opens (openFile, as the crumbs
// open one), or the box stays and says why not.
func (w *Workspace) newFileGo(h port.Host) {
	in := w.inp
	typed := in.ed.Text()
	p := typed
	if !filepath.IsAbs(p) {
		p = w.storePath(p)
	}
	name, err := w.rel(p)
	switch {
	case typed == "" || typed == "." || strings.HasSuffix(typed, "/") || strings.HasSuffix(typed, "/.") || strings.HasSuffix(typed, "/.."):
		in.why, in.whyFor = newFileNotFile, typed
	case err != nil || w.isLib(name) || name == ".." || strings.HasPrefix(name, "../"):
		in.why, in.whyFor = newFileOutside, typed
	case name == "." || name == "":
		in.why, in.whyFor = newFileNotFile, typed
	default:
		w.closeInput(h, false)
		w.openFile(h, p, display.SafeLine(name), false) // a folder there: its error, in the strip
		return
	}
	h.Invalidate()
}

// newFileSay is what the box says: its refusal while the text is the
// one refused, else what it is for.
func (w *Workspace) newFileSay() (string, port.Color) {
	if in := w.inp; in.why != "" && in.whyFor == in.ed.Text() {
		return in.why, w.th.NeedsYou
	}
	return "New file path", w.th.Tertiary
}
