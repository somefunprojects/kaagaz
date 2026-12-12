package view

import (
	"slices"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// replacing is what commit needs to know while Replace runs.
type replacing struct {
	on    bool // a change met at the same moment is not carried over (R39): found again instead
	shown bool // the caller checked that every edit lies in text its pane shows
	met   bool // set by commit: the edit met a change made at the same moment
	// headOnly: made at the editor's rev or not at all (ReplaceOpts.HeadOnly)
	headOnly bool
}

// ReplaceOpts is how Replace treats its edits.
type ReplaceOpts struct {
	// Shown: the caller checked that every edit lies in text its pane
	// shows (a multibuffer's excerpts); the editor's own window is not asked.
	Shown bool
	// CaretAfter: a caret after the last edit's text; else the selection
	// maps through the edits.
	CaretAfter bool
	// Seen: only if every edit's start was painted in the latest frame
	// and its line is unchanged since, by anyone (startSeen: the front's
	// narrowest rule, 2026-11-24); else nothing is done and Unseen is set
	// (show its start first: Jump).
	Seen bool
	// HeadOnly: only at base itself, never carried over a change that
	// landed since (Stale): edits counted in that very text (rename).
	HeadOnly bool
}

// Replaced is what Replace did.
type Replaced struct {
	Stale  bool   // the text is not at base, or a change landed under the edits: find again
	Unseen bool   // Seen was asked and an edit's lines were not seen as they are
	Why    string // refused, with the words typing would get ("" if not)
}

// Replace makes edits, in the coordinates of the text at revision base
// (sorted, disjoint), as the person's one undo group of the document: find's
// replace. It goes through the person's edit (commit), so it is refused
// where typing would be (read-only, Locked, a window's bounds unless
// Shown) with the same words. The text must still be at base: if anything
// changed it since, or a change lands under the edits as they are made,
// nothing is applied (Stale: find again, then replace what is there now).
// It scrolls nothing.
func (e *Editor) Replace(h port.Host, base buffer.Rev, edits []change.Replace, o ReplaceOpts) Replaced {
	e.sync()
	e.host = h
	e.msg = ""
	e.endComposition()
	if e.rev != base {
		return Replaced{Stale: true}
	}
	if o.Seen {
		for _, ed := range edits {
			if !e.startSeen(ed.Start) {
				return Replaced{Unseen: true}
			}
		}
	}
	own := ownEdit{mapSel: func(cs change.Set, sel selection.Set) selection.Set { return sel.Map(cs) }}
	if o.CaretAfter && len(edits) > 0 {
		own = ownEdit{after: func() (int, []selection.Range) { return 0, caretsAfter(edits)[len(edits)-1:] }}
	}
	e.replacing = replacing{on: true, shown: o.Shown, headOnly: o.HeadOnly}
	defer func() { e.replacing = replacing{} }()
	ok := e.commit(edits, buffer.GroupNew, own)
	why := e.msg
	e.msg = "" // the caller says it, once
	switch {
	case !ok && e.replacing.met:
		return Replaced{Stale: true}
	case !ok:
		if why == "" {
			why = "not edited"
		}
		return Replaced{Why: why}
	}
	e.autoLeave()
	h.Invalidate()
	return Replaced{}
}

// startSeen reports whether byte at of the current text was painted in the
// latest frame (inside the bytes of its line that frame showed whole:
// PaintedLine's seen spans, sides and rows both) and its line is byte for
// byte as that frame painted it, whoever edited since (lineSince). Nothing
// is asked of the rest of a range that starts there: find's replace, whose
// show press (Jump) puts a match's start in view, so the next press always
// replaces, whatever the font, the line's length or the wrap.
func (e *Editor) startSeen(at int) bool {
	if e.aimSnap == nil || at < 0 || at > e.text.Len() {
		return false
	}
	t := e.text
	p := t.OffsetToPoint(at)
	a, _, ok := e.lineSince(e.aimSnap.Rev(), t.LineStart(p.Line), t.LineEnd(p.Line))
	if !ok {
		return false
	}
	line := e.aimSnap.Text().OffsetToPoint(a).Line
	k := slices.IndexFunc(e.aimLines, func(pl PaintedLine) bool { return pl.Line == line })
	if k < 0 || e.aimLines[k].R0 > e.aimLines[k].R1 {
		return false
	}
	_, ok = e.aimLines[k].seenStart(p.Col)
	return ok
}
