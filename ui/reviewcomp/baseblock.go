package reviewcomp

import (
	"bytes"
	"slices"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- the removed lines (base side)

// BaseBlock is a run of removed lines a live excerpt shows as a row block
// (view.RowBlock): the rows are lines of the item's base file.
type BaseBlock struct {
	// Key is the block's key in the excerpt's window.
	Key uint64
	// Item is the review item; Path its base path (the file the lines are
	// of) and Text that file's bytes (reviewdoc.Item.BaseFile).
	Item *reviewdoc.Item
	Path string
	Text []byte
	// Start and End are the rows' bytes in Text; Rows the rows' text.
	Start, End int
	Rows       []string
	// At is a byte of the buffer line the block is drawn above, in the
	// snapshot asked for.
	At int
}

// baseRowEnd returns the end byte offset of row r starting at off in text,
// including its true line terminator ("\r\n", "\n", lone "\r" at EOF, or none
// at EOF). ok is false if text[off:] does not match r and a valid line end.
func baseRowEnd(text []byte, off int, r string) (end int, ok bool) {
	end = off + len(r)
	if off < 0 || end > len(text) || string(text[off:end]) != r {
		return 0, false
	}
	if end == len(text) {
		return end, true
	}
	if text[end] == '\n' {
		return end + 1, true
	}
	if text[end] == '\r' {
		if end+1 < len(text) && text[end+1] == '\n' {
			return end + 2, true
		}
		return end + 1, true
	}
	return 0, false
}

// baseRowsEnd returns the end byte offset of rows starting at start in text,
// using each row's true terminator in text (falling back to len(r)+1 if text
// does not match).
func baseRowsEnd(text []byte, start int, rows []string) int {
	end := start
	for _, r := range rows {
		if next, ok := baseRowEnd(text, end, r); ok {
			end = next
		} else {
			end += len(r) + 1
		}
	}
	return min(end, len(text))
}

// RowRange is the bytes of rows r0..r1 of the block in its Text, and their
// 0-based base lines.
func (b *BaseBlock) RowRange(r0, r1 int) (start, end, first, last int, ok bool) {
	if r0 < 0 || r1 < r0 || r1 >= len(b.Rows) {
		return 0, 0, 0, 0, false
	}
	at := b.Start
	for i := 0; i <= r1; i++ {
		if i == r0 {
			start = at
		}
		var rowOK bool
		at, rowOK = baseRowEnd(b.Text, at, b.Rows[i])
		if !rowOK {
			return 0, 0, 0, 0, false // the rows are not the base file's bytes there
		}
	}
	end = at
	line := diffLinesBefore(b.Text, start)
	return start, end, line, line + r1 - r0, true
}

// diffLinesBefore is the number of the diff's lines (bytetext: "\n", "\r\n"
// or a lone "\r" ends one) that end in text[:off], off a line's start.
func diffLinesBefore(text []byte, off int) int {
	head := text[:off]
	n := bytes.Count(head, []byte{'\n'})
	for i := bytes.IndexByte(head, '\r'); i >= 0; {
		if i+1 >= len(text) || text[i+1] != '\n' {
			n++ // a lone CR
		}
		j := bytes.IndexByte(head[i+1:], '\r')
		if j < 0 {
			break
		}
		i += j + 1
	}
	return n
}

// RowOf is the row of the block that byte off of Text is on.
func (b *BaseBlock) RowOf(off int) (int, bool) {
	if off < b.Start || off >= b.End {
		return 0, false
	}
	at := b.Start
	for i, r := range b.Rows {
		next, ok := baseRowEnd(b.Text, at, r)
		if !ok {
			next = min(at+len(r)+1, b.End)
		}
		at = next
		if off < at {
			return i, true
		}
	}
	return 0, false
}

// BaseBlocks returns the blocks of removed lines that text item id shows,
// with the bytes of the base file they are; nothing for an item that is
// not a live excerpt, or whose item has no base file held.
func (s *Snapshot) BaseBlocks(id view.ItemID, snap *buffer.Snapshot) []BaseBlock {
	lv := s.liveOf(id)
	if lv == nil {
		return nil
	}
	return lv.baseBlocks(snap)
}

// baseBlocks is BaseBlocks of live excerpt lv: the runs its window paints
// in snap, never a focus's the file's diff no longer has (an undo took it
// back).
func (lv *excerpt) baseBlocks(snap *buffer.Snapshot) []BaseBlock {
	if lv.Doc == nil || lv.X == nil || lv.baseOf == nil {
		return nil
	}
	_, text, ok := lv.baseOf.BaseFile()
	path := lv.basePath
	if !ok || path == "" {
		return nil
	}
	fs, ok := lv.X.Focuses(snap)
	if !ok || len(fs) != len(lv.Old) {
		return nil
	}
	var win view.Window
	if lv.Removed != nil {
		win, _ = lv.Window(snap)
	}
	var out []BaseBlock
	for k, rows := range lv.Old {
		if len(rows) == 0 {
			continue
		}
		pt := lv.part(k)
		if pt == nil {
			continue
		}
		start, end := lv.baseOff[k], lv.baseOff[k]+len(pt.Old)
		j := slices.IndexFunc(win.Blocks, func(b view.RowBlock) bool { return b.Key == uint64(k+1) })
		if j < 0 && lv.Removed != nil {
			continue // the diff does not paint it (an undo took the run back): no rows of it to comment on
		}
		if j >= 0 && len(win.Blocks[j].Lines) < len(rows) {
			rows = rows[:len(win.Blocks[j].Lines)] // cut (tintRemoved): the rows painted
			end = baseRowsEnd(text, start, rows)
		}
		out = append(out, BaseBlock{Key: uint64(k + 1), Item: lv.baseOf, Path: path, Text: text,
			Start: start, End: end, Rows: rows, At: fs[k].Start})
	}
	return append(out, paintedBlocks(win, lv, snap, path, text)...)
}

// paintedBlocks is the removed runs the file's diff paints in lv's window
// that are no focus of lv (R117 A: another item's run its window's lines
// show, or a run removed since the load), as base blocks: the exact raw
// base byte spans recorded by diffFile on the file's own fileTint (a byte
// order mark before the first line is not a row's).
func paintedBlocks(win view.Window, lv *excerpt, snap *buffer.Snapshot, path string, text []byte) []BaseBlock {
	var out []BaseBlock
	var r *tintRes
	st := snap.Text()
	for _, b := range win.Blocks {
		if b.Note || b.Key < keyRemoved || b.BaseLine < 0 || len(b.Lines) == 0 {
			continue
		}
		if r == nil {
			if lv.src == nil {
				return nil
			}
			t := lv.src.tints[lv.Doc]
			if t == nil || t.noBase {
				return nil
			}
			if r = t.diffAt(snap); r == nil {
				return nil
			}
		}
		span, fullRows, ok := r.blockSpan(b.Key)
		if !ok {
			continue
		}
		start, end := span[0], span[1]
		if start < 0 || end > len(text) || start > end {
			continue
		}
		if len(b.Lines) < fullRows {
			end = min(baseRowsEnd(text, start, b.Lines), end)
		}
		out = append(out, BaseBlock{Key: b.Key, Item: lv.baseOf, Path: path, Text: text,
			Start: start, End: end, Rows: b.Lines, At: st.LineStart(min(b.Line, st.LineCount()-1))})
	}
	return out
}

// cutBytesEnd returns the byte offset in text[start:end] where a removed run
// is cut under tintRemoved's rule: end when the run has at most maxRows lines,
// else the end of its first shown rows. Scans at most maxRows+1 lines.
func cutBytesEnd(text []byte, start, end, maxRows, shown int) int {
	if start >= end {
		return start
	}
	b := text[start:end]
	lines := 0
	endShown := end
	for pos := 0; pos < len(b); {
		nl := bytes.IndexAny(b[pos:], "\r\n") // a row's end as the diff's (cutLinesLF)
		if nl >= 0 && b[pos+nl] == '\r' && pos+nl+1 < len(b) && b[pos+nl+1] == '\n' {
			nl++ // "\r\n": one ending
		}
		lines++
		if lines > maxRows {
			return endShown
		}
		if nl < 0 {
			if lines == shown {
				endShown = end
			}
			break
		}
		pos += nl + 1
		if lines == shown {
			endShown = start + pos
		}
	}
	return end
}

func (s *Snapshot) baseIndex() map[string][]baseHomeEnt {
	if s.baseBy != nil {
		return s.baseBy
	}
	by := map[string][]baseHomeEnt{}
	for _, e := range s.ents.all() {
		if len(e.sg.st.liveOf) == 0 {
			continue
		}
		for j := e.sg.lo; j < e.sg.hi; j++ {
			if e.sg.st.state[j] == nil {
				continue // ghost: paints no removed rows (12-04 ruling)
			}
			id := e.sg.st.items[j].ID
			if lv := e.sg.st.liveOf[id]; lv != nil && lv.baseOf != nil && lv.basePath != "" {
				by[lv.basePath] = append(by[lv.basePath], baseHomeEnt{id: id, lv: lv})
			}
		}
	}
	s.baseBy = by
	return s.baseBy
}

// BaseHome is the text item that shows byte off of base file path as a
// removed row, if one does: where a comment on that removed line has its
// mark. A row is shown where the item's window paints it (BaseBlocks): a
// focus's run, or any other run of the file's diff on its lines. Several
// items may paint it (a neighbour's context lines): the item whose own
// change removed it is its home, else the first that paints it.
func (s *Snapshot) BaseHome(path string, off int) (view.ItemID, bool) {
	ents := s.baseIndex()[path]
	var first view.ItemID // the first item painting it: a neighbour's context, when its own item paints it not
	found := false
	for _, ent := range ents {
		id, lv := ent.id, ent.lv
		if lv.Doc == nil {
			if lv.mutable() || lv.ensure == nil {
				continue
			}
			_, text, ok := lv.baseOf.BaseFile()
			if !ok {
				continue
			}
			if lv.baseOf.NewPath == "" {
				start := 0
				if bytes.HasPrefix(text, bom) {
					start = len(bom)
				}
				end := len(text)
				if s.keepRemoved == nil || !s.keepRemoved(path, start, end) {
					end = cutBytesEnd(text, start, end, tintRemovedMax, tintRemovedShown)
				}
				if off >= start && off < end {
					return id, true
				}
				continue
			}
			for k, rows := range lv.Old {
				if len(rows) == 0 || k >= len(lv.baseOff) {
					continue
				}
				pt := lv.part(k)
				if pt == nil || len(pt.Old) == 0 {
					continue
				}
				start := lv.baseOff[k]
				if start == 0 && bytes.HasPrefix(text, bom) {
					start = len(bom)
				}
				end := min(lv.baseOff[k]+len(pt.Old), len(text))
				if len(rows) > tintRemovedMax && (s.keepRemoved == nil || !s.keepRemoved(path, start, end)) {
					end = cutBytesEnd(text, start, end, tintRemovedMax, tintRemovedShown)
				}
				if off >= start && off < end {
					return id, true
				}
			}
			continue
		}
		for _, b := range lv.baseBlocks(lv.Doc.Buf.Snapshot()) {
			if _, ok := b.RowOf(off); ok {
				if b.Key < keyRemoved {
					return id, true // the item whose own change removed it
				}
				if !found {
					first, found = id, true
				}
			}
		}
	}
	return first, found
}

// part is the document's part of focus k.
func (e *excerpt) part(k int) *reviewdoc.Part {
	if e.baseOf == nil || k < 0 || k >= len(e.parts) {
		return nil
	}
	ref := e.parts[k]
	if ref.Excerpt >= len(e.baseOf.Excerpts) || ref.Part >= len(e.baseOf.Excerpts[ref.Excerpt].Parts) {
		return nil
	}
	return &e.baseOf.Excerpts[ref.Excerpt].Parts[ref.Part]
}

// LiveLine is the line of snap that line l (0-based) of the review's text
// of the file (the change's new side, which Part.TargetLine counts) is now,
// in text item id: counted from where the item's nearest part starts now
// (its focus), so unsaved edits above it or between its parts move it with
// them; far is how many lines l is from that part (0 inside it): the
// lines between are taken as unedited. It is the one place the review's
// line numbers become the buffer's. ok is false for an item that is not a
// live excerpt, or when snap does not hold its focuses.
func (s *Snapshot) LiveLine(id view.ItemID, snap *buffer.Snapshot, l int) (line, far int, ok bool) {
	lv := s.liveOf(id)
	if lv == nil || lv.X == nil {
		return 0, 0, false
	}
	fs, ok := lv.X.Focuses(snap)
	if !ok || len(fs) != len(lv.parts) {
		return 0, 0, false
	}
	best, dist := -1, 0
	for k := range fs {
		pt := lv.part(k)
		if pt == nil || !pt.Lines {
			continue
		}
		lo, hi := pt.TargetLine, pt.TargetLine+bytetext.New(pt.New).Lines()-1
		d := 0
		switch {
		case l < lo:
			d = lo - l
		case l > hi:
			d = l - max(lo, hi)
		}
		if best < 0 || d < dist {
			best, dist = k, d
		}
	}
	if best < 0 {
		return 0, 0, false
	}
	t := snap.Text()
	n := t.OffsetToPoint(fs[best].Start).Line + l - lv.part(best).TargetLine
	return max(0, min(n, t.LineCount()-1)), dist, true
}
