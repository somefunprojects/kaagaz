package ui

import (
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// changes are t's changed places in snap (its own diff against the
// review's base, chgState), sorted: none before its first diff lands, and
// none for a file the base has no text of.
func (w *Workspace) changes(t *tab, snap *buffer.Snapshot) []chgRange {
	if t == nil || !w.chgOn() {
		return nil
	}
	return t.chg.at(snap)
}

// changeMarks are the changes of t's file meeting [from, to] of snap as
// the file pane paints them: a changed range has a bar in the gutter and a
// faint wash over its lines; an empty one (lines removed there) a red triangle
// on the line edge where they were. A changed range that replaced old lines
// also carries the triangle, at the top of its first line, keyed as its bar.
// Each change ticks the scrollbar's lane once.
func (w *Workspace) changeMarks(t *tab, snap *buffer.Snapshot, from, to int) []decor.Span {
	return w.changeMarksFor(t, nil, snap, from, to)
}

func (w *Workspace) changeMarksFor(t *tab, ed *view.Editor, snap *buffer.Snapshot, from, to int) []decor.Span {
	fs := w.changes(t, snap)
	if len(fs) == 0 {
		return nil
	}
	var v *vtab
	if ed != nil {
		v = w.vtabOfEditor(ed)
	}
	hasBase := len(t.chg.baseLines) == len(fs)
	baseReady := t.chg.base != nil && !t.chg.noBase
	wash, bar, dot := w.th.Tints.AddedTint, w.th.Added, w.th.Removed // the review's added rows' colours
	out := make([]decor.Span, 0, len(fs))
	for i, f := range fs {
		if f.from > to || f.to < from {
			continue
		}
		var bkey uint64
		var open bool
		if hasBase {
			bl := t.chg.baseLines[i]
			if bl[1] > bl[0] {
				r := baseRange{start: bl[0], end: bl[1]}
				bkey = remKey(r)
				if v != nil && v.remOpen[r] != 0 && baseReady {
					open = true
				}
			}
		}
		sp := decor.Span{From: f.from, To: f.from, BarKey: bkey, Tick: decor.TickChange}
		if f.to > f.from {
			sp.To, sp.LineBg, sp.Bar = f.to, wash, bar
		}
		if bkey != 0 || f.to == f.from { // lines removed there; a replaced range's only with its click key
			sp.Dot, sp.DotOpen = dot, open
		}
		out = append(out, sp)
	}
	return out
}

// stepChange is Next Change (or Previous Change, back): the caret, alone,
// to the start of the next change below the main caret's line, round from
// the end. false: no file view has the keys. No changes: nothing, quietly.
func (w *Workspace) stepChange(h port.Host, back bool) bool {
	if w.keysRole() != paneLeft || !w.focusIs(kindFile) {
		return false
	}
	ed, t := w.focusedEditor(), w.focusedFile()
	if ed == nil || t == nil {
		return false
	}
	text := ed.TextView().Text
	snap := t.doc.Buf.Snapshot()
	if snap.Text().Len() != text.Len() {
		return true // the view is behind its buffer for a moment: nothing to aim at
	}
	fs := w.changes(t, snap)
	if len(fs) == 0 {
		return true
	}
	at := text.OffsetToPoint(ed.Selections().Main().Head).Line
	pick := -1
	if back {
		for i := len(fs) - 1; i >= 0 && pick < 0; i-- {
			if text.OffsetToPoint(fs[i].from).Line < at {
				pick = i
			}
		}
		if pick < 0 {
			pick = len(fs) - 1
		}
	} else {
		for i := 0; i < len(fs) && pick < 0; i++ {
			if text.OffsetToPoint(fs[i].from).Line > at {
				pick = i
			}
		}
		if pick < 0 {
			pick = 0
		}
	}
	p := fs[pick].from
	w.jumpTo(h, ed, p, p)
	return true
}
