package reviewcomp

import (
	"fmt"
	"strings"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/composite"
)

// partRef names a part of an item: Item.Excerpts[Excerpt].Parts[Part].
type partRef struct{ Excerpt, Part int }

func partOf(it *reviewdoc.Item, r partRef) (*reviewdoc.Part, error) {
	if r.Excerpt < 0 || r.Excerpt >= len(it.Excerpts) || r.Part < 0 || r.Part >= len(it.Excerpts[r.Excerpt].Parts) {
		return nil, fmt.Errorf("no part %d of excerpt %d", r.Part, r.Excerpt)
	}
	return &it.Excerpts[r.Excerpt].Parts[r.Part], nil
}

// checkBound is the binding guard: a live excerpt is used only if the file
// holds each part's new bytes where it was bound (disk[at[k]]), and the
// window it makes draws exactly each part's removed lines at its place
// (the buffer may hold the reader's own unsaved text over the new bytes:
// then the item shows as changed). Otherwise the item is shown as a
// read-only copy of the document's text, never as an excerpt that leaves a
// removed line out (a mark of it would count as reviewed).
func checkBound(it *reviewdoc.Item, x *composite.Excerpt, parts []partRef, n view.Item, disk string, at [][2]int) error {
	if n.Kind != view.TextWindow || n.Text == nil || n.Text.Doc == nil || n.Text.Doc.Buf != x.Buf || n.Text.Window == nil {
		return fmt.Errorf("the excerpt does not show its file's buffer")
	}
	if len(at) != len(parts) {
		return fmt.Errorf("%d disk ranges for %d parts", len(at), len(parts))
	}
	for k, ref := range parts {
		p, err := partOf(it, ref)
		if err != nil {
			return err
		}
		r := at[k]
		if r[0] < 0 || r[1] < r[0] || r[1] > len(disk) || disk[r[0]:r[1]] != string(p.New) {
			return fmt.Errorf("the file does not hold part %d's new bytes where it was bound", ref.Part)
		}
	}
	snap := x.Buf.Snapshot()
	fs, ok := x.Focuses(snap)
	if !ok || len(fs) != len(parts) {
		return fmt.Errorf("the excerpt has %d focus ranges for %d parts", len(fs), len(parts))
	}
	for k, ref := range parts {
		if p, _ := partOf(it, ref); len(p.New) > 0 && (fs[k].End <= fs[k].Start || fs[k].Deleted) {
			// the text moved under the binding (an edit between the
			// build's reading of the file and the markers)
			return fmt.Errorf("part %d's new bytes are not in its excerpt", ref.Part)
		}
	}
	w, ok := n.Text.Window(snap)
	if !ok {
		return fmt.Errorf("the excerpt has no window")
	}
	text := snap.Text()
	blocks := map[int][]string{} // by the line they are drawn at
	for _, b := range w.Blocks {
		blocks[b.Line] = append(blocks[b.Line], b.Lines...)
	}
	for k, ref := range parts {
		p, _ := partOf(it, ref)
		line := text.OffsetToPoint(fs[k].Start).Line
		if line < w.First || line > w.Last {
			return fmt.Errorf("part %d is outside the lines its excerpt shows", ref.Part)
		}
		want := cutLines(p.Old)
		got := blocks[line]
		if len(got) < len(want) || strings.Join(got[:len(want)], "\n") != strings.Join(want, "\n") {
			return fmt.Errorf("the removed lines of part %d are not shown at its place", ref.Part)
		}
		blocks[line] = got[len(want):]
	}
	for line, rest := range blocks {
		if len(rest) > 0 {
			return fmt.Errorf("%d rows at line %d are no part's removed lines", len(rest), line+1)
		}
	}
	return nil
}

// FoldedLines is how many text lines items hold (R70: lines, not rows as
// laid out, so the count is the same at any width): a text item's lines
// and the owned lines drawn between them, one for a row of words (one line
// of the document's text, however it wraps).
func FoldedLines(items []view.Item) int {
	n := 0
	for _, it := range items {
		if it.Kind != view.TextWindow || it.Text == nil {
			n++
			continue
		}
		if it.Text.Doc == nil {
			if it.Text.EnsureDoc != nil {
				n += max(1, it.EstLines)
			} else {
				n++
			}
			continue
		}
		snap := it.Text.Doc.Buf.Snapshot()
		if it.Text.Window == nil {
			n += snap.Text().LineCount()
			continue
		}
		win, ok := it.Text.Window(snap)
		if !ok {
			n++
			continue
		}
		if !win.Hide {
			n += win.Last - win.First + 1
		}
		for _, b := range win.Blocks {
			n += len(b.Lines)
		}
	}
	return n
}

// maxIgnoredGroups bounds the groups an opened IgnoredRow lists.
const maxIgnoredGroups = 200

// ShownLines is what a row without parts shows: its own lines, but for
// exactly these kinds of row behind More (R77).
func ShownLines(row reviewdoc.Row, behind bool) []string {
	var out []string
	for _, l := range reviewdoc.RowLines(row) {
		out = append(out, strings.TrimSpace(l.Text))
	}
	if r, ok := row.(*reviewdoc.IgnoredRow); ok && !behind {
		// opened: its groups, from the names the load holds; no item is built
		for _, l := range reviewdoc.IgnoredGroupLines(r, maxIgnoredGroups) {
			out = append(out, strings.TrimSpace(l))
		}
	}
	if !behind {
		return out
	}
	switch row := row.(type) {
	case *reviewdoc.WorkspaceRow:
		return nil
	case *reviewdoc.IgnoredRow:
		if row.Alone {
			return nil // an empty review is one line, "No changes yet." (R77); the count is behind More
		}
	case *reviewdoc.NoticeRow:
		if row.Torn {
			return []string{claim.TornShort}
		}
		return nil
	case *reviewdoc.BannerRow:
		return []string{claim.NotCovered} // the one warning line (R81); what failed, behind More
	case *reviewdoc.LapsedRow:
		if len(out) > 0 {
			out[0] = claim.LapsedShort(row.Count)
		}
	}
	return out
}

// rowRanges cuts byte ranges of a part's old bytes into ranges of each of
// its rows (cutLines: a row is a line without its "\n" or "\r\n").
func rowRanges(old []byte, rs [][2]int) [][][2]int {
	rows := cutLines(old)
	if len(rs) == 0 {
		return nil
	}
	out := make([][][2]int, len(rows))
	at := 0
	for i, row := range rows {
		for _, r := range rs {
			if a, z := max(r[0], at), min(r[1], at+len(row)); a < z {
				out[i] = append(out[i], [2]int{a - at, z - at})
			}
		}
		if j := strings.IndexByte(string(old[at:]), '\n'); j >= 0 {
			at += j + 1
		} else {
			at = len(old)
		}
	}
	return out
}

// sameEnding reports whether a part whose one side is empty puts in or
// takes out lines ending as the file's lines around it do (disk the file,
// off where the part's new bytes are): else the change of an ending would
// not show in the file's own lines (reviewdoc.Part.EndsKept for the rest).
func sameEnding(disk string, off int, pt *reviewdoc.Part) bool {
	side := pt.New
	if len(side) == 0 {
		side = pt.Old
	}
	end := reviewdoc.Ending(side)
	if end == "" || len(pt.Old) > 0 && len(pt.New) > 0 {
		return true
	}
	var near string
	if off > 0 { // the line before
		i := strings.LastIndexByte(disk[:off-1], '\n') + 1
		near = reviewdoc.Ending([]byte(disk[i:off]))
	} else { // the line after
		rest := disk[off+len(pt.New):]
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			rest = rest[:i+1] // its first line alone, not a copy of the rest of the file per part
		}
		near = reviewdoc.Ending([]byte(rest))
	}
	return near == "" || near == end
}

// focusesHold reports whether the focuses of lv, a live excerpt of an
// earlier build, still hold their parts: none deleted, and each exactly at
// the range bind found its part at in f's text (a part with no new bytes
// too: its place is the diff's offset, carried into the text when the
// document lags the diff, bind). Else an edit collapsed or moved one (a
// merge, a coarse one, the reader's), and the excerpt is not used again.
func focusesHold(lv *excerpt, f *mbuf.File, group []boundPart) bool {
	fs, ok := lv.X.Focuses(f.Now)
	if !ok || len(fs) != len(group) {
		return false
	}
	for k, c := range group {
		if fs[k].Deleted || fs[k].Start != c.buf[0] || fs[k].End != c.buf[1] {
			return false
		}
	}
	return true
}

// findPart is where text (the text the diff was made from, when known)
// holds part pt's new bytes: where the review says. Only when the review
// cannot say which text it read (known false) is a part's only other
// occurrence taken. A part with no new bytes has nothing to check its
// place by: it is placed only where the review's offsets are of text
// (held).
func findPart(text string, pt *reviewdoc.Part, held, known bool) (int, bool) {
	off, neu := pt.TargetOff, string(pt.New)
	if neu == "" && !held {
		return 0, false // the text is not the diff's, and the diff's is not held: until it is taken in
	}
	if off >= 0 && off+len(neu) <= len(text) && text[off:off+len(neu)] == neu {
		return off, true
	}
	if neu != "" && !known {
		if i := strings.Index(text, neu); i >= 0 && strings.LastIndex(text, neu) == i {
			return i, true
		}
	}
	return 0, false
}

// fileChange is the change set's change of the file at path (its target
// path), nil if the review has none: once a build.
func (b *builder) fileChange(path string) *changeset.FileChange {
	return b.fileChangeKey(fileKey{path: path})
}

func (b *builder) fileChangeKey(fk fileKey) *changeset.FileChange {
	if b.fcs == nil {
		if b.doc != nil && b.s.fcsDoc == b.doc && b.s.fcs != nil {
			b.fcs = b.s.fcs
		} else {
			var files []*changeset.FileChange
			if b.doc != nil && b.doc.Ledger != nil && b.doc.Ledger.ChangeSet != nil {
				files = b.doc.Ledger.ChangeSet.Files
			}
			m := make(map[fileKey]*changeset.FileChange, len(files))
			for _, fc := range files {
				if fc.NewPath != "" {
					m[fileKey{path: fc.NewPath}] = fc
				} else if fc.OldPath != "" {
					m[fileKey{path: fc.OldPath, deleted: true}] = fc
				}
			}
			b.fcs = m
			if b.doc != nil {
				b.s.fcsDoc, b.s.fcs = b.doc, m
			}
		}
	}
	return b.fcs[fk]
}

// against is f as the text the change set read of it (the ledger's), the
// one its parts' offsets are of: f itself when the document holds that
// text, else f.Against it (a merge, tickFile). known is false when the
// review cannot say what text it read (no ledger, or a text too large to
// keep: only its size); then held says whether f's text is that size (a
// part with no new bytes is placed only then). Once a build per file.
func (b *builder) against(path string, f *mbuf.File, fc *changeset.FileChange) (fd *mbuf.File, held, known bool) {
	if a, ok := b.againsts[f]; ok {
		return a.f, a.held, a.known
	}
	fd, held = f, true
	if fc == nil {
		fc = b.fileChange(path)
	}
	if fc != nil {
		switch to := fc.New; {
		case to.Data == nil && to.Size > 0:
			held = int64(len(f.Disk)) == to.Size
		default:
			if fd, known = f.Against(string(to.Data)), true; fd != f {
				b.ticks += tickFile
			}
		}
	}
	if b.againsts == nil {
		b.againsts = map[*mbuf.File]against{}
	}
	b.againsts[f] = against{fd, held, known}
	return fd, held, known
}

// stillHas reports whether a part bound in fd's text (the diff's, not the
// document's: f) at off, buf in the buffer, is still the file's: the
// buffer holds its bytes there, or the file as saved holds them where the
// diff's text carries to (the reader's unsaved typing over them).
func (b *builder) stillHas(f, fd *mbuf.File, off int, buf [2]int, neu string) bool {
	if now := f.Now.Text(); buf[1]-buf[0] == len(neu) && buf[1] <= now.Len() && now.Slice(buf[0], buf[1]).String() == neu {
		return true
	}
	at := b.diskCarrier(f, fd).Carry(off)
	return at+len(neu) <= len(f.Disk) && f.Disk[at:at+len(neu)] == neu
}

// diskCarrier carries offsets of fd's text (the diff's) into f's (the
// document's as saved), worked out once per file per build. With no
// unsaved edits (f.Same: the buffer is the text as saved) that is fd's own
// carry into the buffer (f.Against's one merge), not a second merge of the
// same two texts.
func (b *builder) diskCarrier(f, fd *mbuf.File) diskCarry {
	car, ok := b.toDisk[f]
	if !ok {
		if f.Same {
			car = diskCarry{fd: fd, n: len(f.Disk)}
		} else {
			car = diskCarry{car: mbuf.NewCarrier(fd.Disk, f.Disk)}
			b.ticks += tickFile
		}
		if b.toDisk == nil {
			b.toDisk = map[*mbuf.File]diskCarry{}
		}
		b.toDisk[f] = car
	}
	return car
}

// diskCarry carries offsets of the diff's text into the file's as saved:
// through a merge of the two (car), or, when the buffer is the text as
// saved, through fd's carry into the buffer (n: the saved text's length).
type diskCarry struct {
	car *mbuf.Carrier
	fd  *mbuf.File
	n   int
}

func (c diskCarry) Carry(off int) int {
	if c.car != nil {
		return c.car.Carry(off)
	}
	return max(0, min(c.fd.ToBuffer(off, false), c.n))
}

func (c diskCarry) CarryEnd(off int) int {
	if c.car != nil {
		return c.car.CarryEnd(off)
	}
	return max(0, min(c.fd.ToBuffer(off, true), c.n))
}

// carried is ranges of fd's text in f's (themselves when fd is f).
func (b *builder) carried(f, fd *mbuf.File, ranges [][2]int) [][2]int {
	if fd == f {
		return ranges
	}
	car := b.diskCarrier(f, fd)
	out := make([][2]int, len(ranges))
	prev := 0
	for k, r := range ranges {
		a := max(prev, car.Carry(r[0]))
		z := max(a, car.CarryEnd(r[1]))
		out[k], prev = [2]int{a, z}, z
	}
	return out
}

type against struct {
	f           *mbuf.File
	held, known bool
}
