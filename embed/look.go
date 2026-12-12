package embed

import (
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/view"
)

// Layout is how the editor divides its view.
type Layout uint8

const (
	// LayoutFile, the default: a side column. The file alone, full width;
	// the review takes the whole pane when asked for (cmd-2) and cmd-1 or
	// esc goes back to the file (ui.LayoutFile).
	LayoutFile Layout = iota
	// LayoutSplit: the file and the review side by side, for a pane that
	// is a window's main area (ui.LayoutSplit).
	LayoutSplit
)

func (l Layout) ui() ui.Layout {
	if l == LayoutSplit {
		return ui.LayoutSplit
	}
	return ui.LayoutFile
}

// SetLook sets the editor's look (colour roles, faces, density; unset
// fields take note 14's defaults for l.Light). It returns at once, from
// any goroutine; the view takes it at its next frame (or when the first
// Open makes the workspace). The pairs of colours below the contrast the
// editor asks for are returned, and reported to OnEvent as EvLook with
// Event.Contrast; they are never adjusted: what to change is the host's
// (or its theme author's) call.
//
// Faces and sizes are roles too (R47(4)): Code and Interface name a face
// and size (UI steps follow Interface.Size; left 0, that follows
// Code.Size, R78), and CodeFont and
// InterfaceFont may hand a face over as the bytes of a TrueType or
// OpenType file. A new face or size lays everything out again, caret and
// scroll place kept. Font files are loaded at the next frame; EvFonts then
// lists any the view refused, with the reason, and those roles are drawn
// in the default face.
//
// Everything the editor paints reads it (ruling R32: view.Theme is the one
// theme; ui.Workspace.SetTheme hands it to every view).
func (e *Editor) SetLook(l view.Theme) []view.ContrastIssue {
	defer safego.Catch("embed: Editor.SetLook", e.caught(nil))
	issues := l.Check()
	if e.isClosed() {
		return issues
	}
	e.queueLook(l)
	return issues
}

// Look is the last look the editor took (SetLook, Options.Look), with
// every unset field filled as the view fills it (view.Theme.Resolve), and
// false if none was (the view then paints note 14's dark look). A host that
// paints around the view (embed/fyne's pane background) reads Canvas here,
// again at each EvLook. It is never taken back: a look taken just before a
// Close or Sleep decided stays here even if the view, closing, never drew
// it (the front's ruling, 2026-11-27). Any goroutine; it takes no lock.
func (e *Editor) Look() (view.Theme, bool) {
	defer safego.Catch("embed: Editor.Look", e.caught(nil))
	if l := e.look.Load(); l != nil {
		return *l, true
	}
	return view.Theme{}, false
}

// queueLook takes l, unless Close or Sleep has decided or the editor
// stopped (false: nothing is queued, stored or told). Taken, l's job is
// queued to the view, l becomes Look and EvLook is posted, all under
// lookMu: two SetLooks at once reach the view, Look and OnEvent in one
// order. lookMu is bookkeeping: the queue's lock and a wake on a
// goroutine, the dispatcher's queue; nothing of the view or the host.
func (e *Editor) queueLook(l view.Theme) bool {
	e.lookMu.Lock()
	defer e.lookMu.Unlock() // also on a panic
	if e.closing.Load() || e.cl.decided() {
		return false
	}
	if !e.cl.queue(func(_ port.Host, ws *ui.Workspace) { ws.SetTheme(l) }) {
		return false // dropped: the editor stopped
	}
	r := l.Resolve()
	e.look.Store(&r)
	e.post(Event{Kind: EvLook, Contrast: l.Check()})
	return true
}

// canvasBeforeWorkspace is what the view fills with before the first Open
// makes the workspace: the look's canvas, or the workspace's dark chrome.
func (e *Editor) canvasBeforeWorkspace() port.Color {
	if l := e.look.Load(); l != nil {
		return l.Canvas
	}
	return 0x15161aff
}
