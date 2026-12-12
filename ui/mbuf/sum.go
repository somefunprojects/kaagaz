package mbuf

import (
	"crypto/sha256"
	"slices"

	"github.com/somefunprojects/kaagaz/view"
)

// Sum is the SHA-256 of the text entry key's live excerpt shows as its
// focuses: per focus the text of its whole lines wherever edits moved
// them, each line without its line break (a line added below the last
// line of a file with no final newline leaves the sum as it was). ok is
// false while the item is not live text: loading, failed, gone, a
// read-only copy, or a focus's text deleted (the item says so itself).
// UI goroutine; it reads the text in place.
func (m *MB) Sum(key string) (sum [32]byte, ok bool) {
	lv := m.lives[key]
	if st, _ := m.State(key); st != Live || lv == nil {
		return sum, false
	}
	snap := lv.Doc.Buf.Snapshot()
	fs, has := lv.X.Focuses(snap)
	if !has || len(fs) == 0 {
		return sum, false
	}
	h := sha256.New()
	text := snap.Text()
	for _, f := range fs {
		first, last := text.OffsetToPoint(f.Start).Line, text.OffsetToPoint(max(f.Start, f.End-1)).Line
		for l := first; l <= last; l++ {
			for ch := range text.Chunks(text.LineStart(l), text.LineEnd(l)) {
				h.Write([]byte(ch))
			}
			h.Write([]byte{'\n'})
		}
		h.Write([]byte{0}) // between focuses
	}
	h.Sum(sum[:0])
	return sum, true
}

// Forget lets go of entry key's live excerpt and what it was first bound
// to, so that the next Set binds it by its line numbers as if new (a
// consumer handing over the same entries anew: a tour asked again names
// lines of the file as it is now, not where the old excerpt moved to).
// Its item keeps its ID. UI goroutine.
func (m *MB) Forget(key string) {
	if lv := m.lives[key]; lv != nil {
		lv.X.Release()
		delete(m.lives, key)
	}
	delete(m.bound, key)
}

// SetHead makes h the header row of entry key, if that entry is a head and
// h differs from it, and builds again: the consumer's way to change what a
// row says (a tour's "code changed" mark) without a Set, which would be a
// new list (Gone items tried again, folds and places of an older list let
// go). It reports whether the row changed. UI goroutine.
func (m *MB) SetHead(key string, h *view.HeadRow) bool {
	for i, e := range m.es {
		if e.Key != key || e.Head == nil {
			continue
		}
		o := e.Head
		if o.Kind == h.Kind && o.Wrap == h.Wrap && o.Done == h.Done && o.Lapsed == h.Lapsed && o.Total == h.Total &&
			o.Folded == h.Folded && o.Reviewed == h.Reviewed && slices.Equal(o.Cells, h.Cells) {
			return false
		}
		m.es[i].Head = h
		m.Rebuild()
		return true
	}
	return false
}
