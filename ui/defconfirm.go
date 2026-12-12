package ui

// Answer first, confirm after: cmd-click's definition jumps on an answer
// from the last walk, then a walk checks it. A confirm that finds another
// answer, or fails for any reason, marks the place jumped to Stale; it never
// jumps again.

import (
	"context"
	"errors"
	"fmt"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/internal/safego"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// DefFastFunc answers a definition (LookDef) first, from the last walk of
// the tree: confirm, if not nil, walks and checks the answer (same, or the
// answer asked again). lookup/serve gives it; nil: DefFunc alone.
type DefFastFunc func(ctx context.Context, r DefRequest) (v wire.LookupResult, confirm Confirm, err error)

// Confirm is DefFastFunc's check of its answer.
type Confirm func(ctx context.Context) (v wire.LookupResult, same bool, err error)

// SetDefFast gives the window its answer-first definition; nil: off (the
// definition walks first). Any goroutine.
func (w *Workspace) SetDefFast(fn DefFastFunc) { w.defFastFn.Store(&fn) }

// SetDefFast is Workspace.SetDefFast.
func (c *Control) SetDefFast(fn DefFastFunc) { c.w.SetDefFast(fn) }

// defFast is fn for a definition, with the answer-first one when there is
// one: its confirm is put in *conf.
func (w *Workspace) defFast(k LookKind, fn DefFunc, conf *Confirm) DefFunc {
	p := w.defFastFn.Load()
	if k != LookDef || p == nil || *p == nil {
		return fn
	}
	fast := *p
	return func(ctx context.Context, r DefRequest) (wire.LookupResult, error) {
		v, c, err := fast(ctx, r)
		*conf = c
		return v, err
	}
}

// defConfirm is the one confirm in flight, then its Stale mark (UI
// goroutine): from the jump to its outcome, a newer lookup, esc, Close or
// the target tab closing; a mark lasts while the caret stays on the place.
type defConfirm struct {
	cancel context.CancelCauseFunc
	t      *tab
	ed     *view.Editor
	a, b   int        // the place jumped to
	rev    buffer.Rev // its buffer then: an edit ends the mark
	stale  string     // the mark's words, once not confirmed
}

// errConfirmEsc ends a confirm at esc: its place is marked, not confirmed.
var errConfirmEsc = errors.New("not confirmed: cancelled")

// confirm checks the definition just jumped to at [a, b) in t (hit, as the
// answer had it) off the UI goroutine. check is the same question's reading
// of the confirm's answer (defAsk); same: no Go file changed since.
func (w *Workspace) confirm(name string, t *tab, a, b int, hit wire.LookupHit, check func(context.Context) (defAnswer, bool)) {
	w.dropConfirm()
	life := w.life
	if life == nil { // a Workspace not made by New (tests)
		life = context.Background()
	}
	ctx, cancel := context.WithCancelCause(life)
	c := &defConfirm{cancel: cancel, t: t, ed: t.ed, a: a, b: b, rev: t.doc.Buf.Snapshot().Rev()}
	w.defConf = c
	w.mu.Lock()
	w.checks++ // Loading and Busy until its outcome is taken in
	w.mu.Unlock()
	w.loader("confirm a definition", func() {
		var d defAnswer
		var same bool
		safego.Run("ui: confirm a definition", func(what string, r any, stack []byte) {
			w.panicked(what, r, stack)
			d = defAnswer{err: errors.New("internal error")} // marked, and Busy ends
		}, func() { d, same = check(ctx) })
		esc := errors.Is(context.Cause(ctx), errConfirmEsc)
		dropped := ctx.Err() != nil && !esc
		cancel(context.Canceled)
		w.postDone(w.checkDone, func(h port.Host) {
			if w.defConf != c {
				return // a newer lookup's, the tab closed, Close: not this one's to touch
			}
			if dropped || !w.onPlace(c) {
				w.defConf = nil // moved off: no words
				return
			}
			words := "Stale · " + name
			switch n := len(d.hits); {
			case esc:
				words += " · " + errConfirmEsc.Error()
			case same:
				w.defConf = nil
				return
			case d.err != nil:
				words += " · not confirmed: " + display.SafeLine(d.err.Error())
			case d.why != "":
				words += " · " + d.why
			case n == 1 && d.hits[0].Path == hit.Path && d.hits[0].Line == hit.Line && d.hits[0].Col == hit.Col:
				w.defConf = nil // asked again, the same place (outside ones beside it too: walk-first jumps here as well)
				return
			case n == 1:
				words += fmt.Sprintf(" now %s:%d", display.SafeLine(w.pathText(d.hits[0].Path)), d.hits[0].Line)
			case n == 0 && d.ext != "":
				words += " · defined outside workspace: " + display.SafeLine(d.ext)
			case n == 0:
				words += " · " + fmt.Sprintf(lookWords[LookDef].none, name)
			default:
				words += fmt.Sprintf(" · now %d definitions", n)
			}
			c.stale = words
			w.say("%s", words)
			h.Invalidate()
		})
	})
}

// escConfirm ends the confirm in flight at esc (its walk would hold the
// index's lock from search, quick open and dt): on its place, marked;
// elsewhere, dropped. UI goroutine.
func (w *Workspace) escConfirm() {
	switch c := w.defConf; {
	case c == nil || c.stale != "":
	case w.onPlace(c):
		c.cancel(errConfirmEsc)
	default:
		w.dropConfirm()
	}
}

// dropConfirm ends the confirm in flight and any mark, unmarked. UI goroutine.
func (w *Workspace) dropConfirm() {
	if c := w.defConf; c != nil {
		c.cancel(context.Canceled)
		w.defConf = nil
		if w.msg == c.stale && c.stale != "" {
			w.msg = ""
		}
	}
}

// keepStale keeps the Stale mark in the strip while the caret is on the
// place in the editor with the keys; off it, the mark ends. Another note
// shows its time over it. UI goroutine, each frame.
func (w *Workspace) keepStale() {
	c := w.defConf
	if c == nil || c.stale == "" {
		return
	}
	if !w.onPlace(c) {
		w.dropConfirm()
		return
	}
	if w.msg != c.stale {
		if w.noteUp() {
			return
		}
		w.say("%s", c.stale)
	}
	w.msgAt = w.now // never timed out while on the place
}

// onPlace: the caret is on c's place, in its tab's editor with the keys,
// its buffer as jumped to.
func (w *Workspace) onPlace(c *defConfirm) bool {
	m := c.ed.Selections().Main()
	return w.tabs[c.t.path] == c.t && w.focusedEditor() == c.ed && c.t.doc.Buf.Snapshot().Rev() == c.rev && m.Head >= c.a && m.Head <= c.b
}
