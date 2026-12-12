package ui

import (
	"fmt"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// Piece 11: in-place removed lines in a file tab.
//
// Each open triangle or replacement bar is tracked per view tab (vtab.remOpen)
// keyed by its 0-based [start, end) line range in the base text (baseRange).
// Because the key is the base range rather than a buffer line number, open
// blocks survive edits elsewhere in the file, disappear when the hunk goes
// away or changes, and close cleanly if the base moves to a different blob.
// Nothing is stored on disk; closing the tab drops vtab and its open set.

// baseRange identifies a hunk's removed lines in the base text (0-based [start, end)).
type baseRange struct {
	start, end int
}

const (
	remShown    uint8 = 1 // open (cut past removedBlockMax lines)
	remExpanded uint8 = 2 // open whole (past the "⋯ N more removed lines" note)
)

const (
	// removedBlockMax and removedBlockShown match the review's tall-block cut
	// (ui/reviewcomp/tint.go) without reaching into review paint state.
	removedBlockMax   = 200
	removedBlockShown = 10
)

const (
	remNoteBit uint64 = 1 << 63
	remMask    uint64 = (1 << 31) - 1
	remEndMask uint64 = (1 << 32) - 1
)

func remKey(r baseRange) uint64 {
	if r.start < 0 || r.end <= r.start {
		return 0
	}
	return (uint64(r.start+1)&remMask)<<32 | uint64(r.end)&remEndMask
}

func remNoteKey(r baseRange) uint64 {
	k := remKey(r)
	if k == 0 {
		return 0
	}
	return remNoteBit | k
}

func parseRemKey(k uint64) (r baseRange, note, ok bool) {
	note = k&remNoteBit != 0
	k &^= remNoteBit
	s := int((k >> 32) & remMask)
	if s <= 0 {
		return baseRange{}, false, false
	}
	e := int(k & remEndMask)
	if e <= s-1 {
		return baseRange{}, false, false
	}
	return baseRange{start: s - 1, end: e}, note, true
}

// chgHover is the clickable change mark currently under the pointer in a file tab.
type chgHover struct {
	side paneID
	v    *vtab
	key  uint64
	r    port.Rect // hit rect in view coordinates
}

// vtabOfEditor returns the file vtab whose editor is ed (O(1) fast path for
// the currently shown tab on either side).
func (w *Workspace) vtabOfEditor(ed *view.Editor) *vtab {
	if ed == nil {
		return nil
	}
	for p := range w.sides {
		if v := w.sides[p].cur; v != nil && v.kind == kindFile && v.ed == ed {
			return v
		}
	}
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind == kindFile && v.ed == ed {
				return v
			}
		}
	}
	return nil
}

// anyRemovedOpen reports whether any currently shown view of t has at least
// one removed-lines block open.
func (w *Workspace) anyRemovedOpen(t *tab) bool {
	if t == nil {
		return false
	}
	for p := range w.sides {
		if v := w.sides[p].cur; v != nil && v.kind == kindFile && v.file == t && len(v.remOpen) > 0 {
			return true
		}
	}
	return false
}

// reconcileRemovedOpen updates every open file view of t after a diff lands:
// if the base moved or disappeared, all open blocks close (never stale rows);
// otherwise any open hunk no longer present in the new diff is pruned.
func (w *Workspace) reconcileRemovedOpen(t *tab, oldKey string, ok bool) {
	c := &t.chg
	reset := c.noBase || !ok || c.key == "" || c.key != oldKey
	for p := range w.sides {
		for _, v := range w.sides[p].tabs {
			if v.kind != kindFile || v.file != t || len(v.remOpen) == 0 {
				continue
			}
			if reset {
				clear(v.remOpen)
				if v.ed != nil {
					v.ed.RevealBlock(0)
				}
				continue
			}
			for r := range v.remOpen {
				found := false
				for _, bl := range c.baseLines {
					if bl[0] == r.start && bl[1] == r.end {
						found = true
						break
					}
				}
				if !found {
					delete(v.remOpen, r)
				}
			}
			if len(v.remOpen) == 0 && v.ed != nil {
				v.ed.RevealBlock(0)
			}
		}
	}
}

// removedBlocks builds the view.RowBlock list for open removed hunks in ed's
// file tab at snap. Uses only t.chg's own diff and base text.
func (w *Workspace) removedBlocks(t *tab, ed *view.Editor, snap *buffer.Snapshot) []view.RowBlock {
	if t == nil || snap == nil || !w.chgOn() || t.chg.noBase || t.chg.base == nil {
		return nil
	}
	v := w.vtabOfEditor(ed)
	if v == nil || len(v.remOpen) == 0 {
		return nil
	}
	fs := w.changes(t, snap)
	if len(fs) == 0 || len(t.chg.baseLines) != len(fs) {
		return nil
	}
	text := snap.Text()
	lineCount := text.LineCount()
	var out []view.RowBlock
	for i, f := range fs {
		bl := t.chg.baseLines[i]
		if bl[1] <= bl[0] {
			continue
		}
		r := baseRange{start: bl[0], end: bl[1]}
		state := v.remOpen[r]
		if state == 0 {
			continue
		}
		lines := t.chg.baseLineStrings(r)
		if len(lines) == 0 {
			continue
		}
		line := text.OffsetToPoint(f.from).Line
		below := false
		if f.to == f.from && f.from > text.LineStart(line) {
			below = true
		}
		if line >= lineCount {
			line = max(0, lineCount-1)
			below = true
		}
		blk := view.RowBlock{
			Key:      remKey(r),
			Line:     line,
			Below:    below,
			Lines:    lines,
			BaseLine: r.start,
			Toggle:   true,
		}
		if len(lines) > removedBlockMax && state != remExpanded {
			more := len(lines) - removedBlockShown
			blk.Lines = lines[:removedBlockShown]
			note := view.RowBlock{
				Key:      remNoteKey(r),
				Line:     line,
				Below:    below,
				Lines:    []string{fmt.Sprintf("⋯ %d more removed lines", more)},
				BaseLine: -1,
				Note:     true,
			}
			out = append(out, blk, note)
		} else {
			out = append(out, blk)
		}
	}
	return out
}

// toggleRemoved opens or closes the removed-lines block identified by key in v.
func (w *Workspace) toggleRemoved(h port.Host, v *vtab, key uint64) {
	if v == nil || v.kind != kindFile || v.file == nil || v.ed == nil {
		return
	}
	r, note, ok := parseRemKey(key)
	if !ok || note {
		return
	}
	t := v.file
	if !w.chgOn() || t.chg.noBase {
		return
	}
	if v.remOpen[r] != 0 {
		delete(v.remOpen, r)
		v.ed.RevealBlock(0)
	} else {
		if v.remOpen == nil {
			v.remOpen = map[baseRange]uint8{}
		}
		v.remOpen[r] = remShown
		v.ed.RevealBlock(remKey(r))
	}
	h.Invalidate()
}

// expandRemoved expands a cut removed-lines block ("⋯ N more removed lines")
// in v when its note row is clicked.
func (w *Workspace) expandRemoved(h port.Host, v *vtab, key uint64) bool {
	if v == nil || v.kind != kindFile || v.file == nil {
		return false
	}
	r, note, ok := parseRemKey(key)
	if !ok || !note || v.remOpen[r] == 0 {
		return false
	}
	v.remOpen[r] = remExpanded
	h.Invalidate()
	return true
}

// focusedFileView returns the focused file tab view if focus is on a file tab.
func (w *Workspace) focusedFileView() *vtab {
	if !w.focusIs(kindFile) {
		return nil
	}
	s := w.sideOf(w.kside)
	if s == nil || s.cur == nil || s.cur.kind != kindFile || s.cur.ed == nil || s.cur.file == nil {
		return nil
	}
	return s.cur
}

// removedHunkAtCaret finds the hunk with removed lines in v at or touching the
// main caret's line (the line below, the line above, or any line of a replaced
// range). When onlyOpen is true, only already-open blocks are considered.
func (w *Workspace) removedHunkAtCaret(v *vtab, onlyOpen bool) (baseRange, bool) {
	if v == nil || v.ed == nil || v.file == nil {
		return baseRange{}, false
	}
	t, ed := v.file, v.ed
	if onlyOpen && len(v.remOpen) == 0 {
		return baseRange{}, false
	}
	snap := t.doc.Buf.Snapshot()
	fs := w.changes(t, snap)
	if len(fs) == 0 || len(t.chg.baseLines) != len(fs) {
		return baseRange{}, false
	}
	text := snap.Text()
	head := clampOff(ed.Selections().Main().Head, text.Len())
	caretLine := text.OffsetToPoint(head).Line
	var hit baseRange
	found := false
	for i, f := range fs {
		bl := t.chg.baseLines[i]
		if bl[1] <= bl[0] {
			continue
		}
		r := baseRange{start: bl[0], end: bl[1]}
		if onlyOpen && v.remOpen[r] == 0 {
			continue
		}
		startLine := text.OffsetToPoint(f.from).Line
		endLine := startLine
		if f.to > f.from {
			pEnd := text.OffsetToPoint(f.to)
			endLine = pEnd.Line
			if pEnd.Col == 0 && endLine > startLine {
				endLine--
			}
		}
		if caretLine >= startLine && caretLine <= endLine {
			hit, found = r, true
			break
		}
		below := f.to == f.from && f.from > text.LineStart(startLine)
		if !found && !below && startLine == caretLine+1 && ed.Folded(caretLine) == 0 {
			hit, found = r, true
		}
	}
	if !found {
		return baseRange{}, false
	}
	return hit, true
}

// closeRemovedAtCaret hides an open removed-lines block in the focused file tab
// when the main caret sits on a line beside it. Returns true if a block was closed.
func (w *Workspace) closeRemovedAtCaret(h port.Host) bool {
	v := w.focusedFileView()
	hit, ok := w.removedHunkAtCaret(v, true)
	if !ok {
		return false
	}
	delete(v.remOpen, hit)
	v.ed.RevealBlock(0)
	h.Invalidate()
	return true
}

// toggleRemovedAtCaret implements CmdToggleRemoved ("Toggle removed lines"),
// opening or closing the removed lines of the hunk at or touching the caret's line.
func (w *Workspace) toggleRemovedAtCaret(h port.Host) bool {
	v := w.focusedFileView()
	if v == nil {
		return false
	}
	if hit, ok := w.removedHunkAtCaret(v, false); ok {
		w.toggleRemoved(h, v, remKey(hit))
	}
	return true
}

// chgHoverAt returns the clickable change mark under window point p, if any.
func (w *Workspace) chgHoverAt(p port.Point) chgHover {
	if !w.ptr.in || w.ptr.down || w.modal != nil || w.dropdown.open() {
		return chgHover{}
	}
	if w.comp != nil && in(w.lay.compBox, p) || w.inp != nil && in(w.lay.inputBox, p) {
		return chgHover{}
	}
	if w.onDivider(p) {
		return chgHover{}
	}
	for _, row := range w.lay.rows {
		if in(row.r, p) {
			return chgHover{}
		}
	}
	q, r := w.sideAt(p)
	if q == noSide {
		return chgHover{}
	}
	v := w.sides[q].cur
	if v == nil || v.kind != kindFile || v.ed == nil || v.file == nil || v == w.emptyTab {
		return chgHover{}
	}
	local := port.Point{X: p.X - r.Min.X, Y: p.Y - r.Min.Y}
	if _, ok := v.ed.MarkAt(local); ok {
		return chgHover{}
	}
	key, hr, ok := v.ed.ChangeHitAt(local)
	if !ok {
		return chgHover{}
	}
	return chgHover{side: q, v: v, key: key, r: hr}
}

// chgHoverLabel returns the editor-speak hover label for ch:
// "Show Removed Lines · N" when closed, "Hide Removed Lines" when open.
func (w *Workspace) chgHoverLabel(ch chgHover) string {
	if ch.v == nil || ch.v.file == nil || ch.key == 0 {
		return ""
	}
	r, note, ok := parseRemKey(ch.key)
	if !ok || note {
		return ""
	}
	if ch.v.remOpen[r] != 0 {
		return "Hide Removed Lines"
	}
	return fmt.Sprintf("Show Removed Lines · %d", r.end-r.start)
}

// removedHoverLabel reports the currently hovered change-mark label (for tests
// and painting).
func (w *Workspace) removedHoverLabel() string {
	return w.chgHoverLabel(w.hoverChg)
}

// paintRemovedHover draws the floating hover label beside the hovered change
// triangle or replacement bar.
func (w *Workspace) paintRemovedHover(c port.Canvas) {
	ch := w.chgHoverAt(w.ptr.at)
	w.hoverChg = ch
	if w.shaper == nil {
		return
	}
	label := w.chgHoverLabel(ch)
	if label == "" {
		return
	}
	body := w.lay.body[ch.side]
	if !visible(body) {
		return
	}
	sp := &w.th.Space
	f := w.th.UI(view.StepSmall, 400)
	sl := w.cache.Get(w.shaper, label, f)
	padX, padY := sp.Gap, sp.Unit
	bw := sl.Width + 2*padX
	bh := max(sp.KeyCap, sl.Metrics.Ascent+sl.Metrics.Descent+2*padY)
	bx := body.Min.X + ch.r.Max.X + sp.Unit
	by := body.Min.Y + ch.r.Min.Y - bh - sp.Unit/2
	if by < body.Min.Y+sp.Unit {
		by = body.Min.Y + (ch.r.Min.Y+ch.r.Max.Y)/2 - bh/2
	}
	bx = max(sp.Unit, min(bx, w.size.X-bw-sp.Unit))
	by = max(sp.Unit, min(by, w.size.Y-bh-sp.Unit))
	box := port.R(bx, by, bx+bw, by+bh)
	line := max(float32(1), sp.Divider)
	c.Fill(box, w.th.ControlBorder)
	c.Fill(port.R(box.Min.X+line, box.Min.Y+line, box.Max.X-line, box.Max.Y-line), w.th.Floating)
	base := by + (bh-(sl.Metrics.Ascent+sl.Metrics.Descent))/2 + sl.Metrics.Ascent
	c.Glyphs(sl, 0, len(label), port.Point{X: bx + padX, Y: base}, w.th.Text)
}
