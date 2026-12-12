package reviewdoc

import (
	"bytes"
	"reflect"
	"slices"
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// What a pane needs to show a new document by building again only what
// changed (ui/reviewcomp's per-file patch, R103 Stage 0 part 3):
//
//   - Every document has a number of its own (Gen). A document a mark made
//     (local) keeps, for its last sinceMax ancestors, which of its rows
//     differ from the parent's at the same index: a mark never moves a row,
//     and only the lapsed marks' row near the end may come or go (from Tail
//     on; the ignored line, last, moves with it). Since answers from
//     that, without keeping the ancestors alive.
//   - A reload is a new build: SameRow says whether a row of one document
//     is the same row of another (every field a pane reads), off the UI
//     goroutine (the loader's).

// docGen numbers documents; 0 is "none" (a Doc made by hand).
var docGen atomic.Uint64

// sinceMax bounds the steps a document remembers (one per mark): a pane
// further behind builds whole.
const sinceMax = 64

// sinceStep is one local document made from its parent: the parent's
// number, the rows that differ (sorted), and from where on the rows at the
// end may differ (-1: none).
type sinceStep struct {
	from uint64
	rows []int
	tail int
}

// Gen is the document's own number (0 for a Doc not made by this package).
func (d *Doc) Gen() uint64 { return d.gen }

// Since returns the rows of d that may differ from the document numbered
// gen at the same index, sorted, and from where on rows may differ at the
// end (tail, -1 for none): d was made from it by marks alone (Session.Mark,
// MarkAll, Unmark, Dismiss), at most sinceMax of them. ok is false when it
// was not (a reload, a document further back, another session's).
func (d *Doc) Since(gen uint64) (rows []int, tail int, ok bool) {
	tail = -1
	if d == nil || gen == 0 {
		return nil, -1, false
	}
	if d.gen == gen {
		return nil, -1, true
	}
	for i := len(d.since) - 1; i >= 0; i-- {
		st := d.since[i]
		rows = append(rows, st.rows...)
		if st.tail >= 0 && (tail < 0 || st.tail < tail) {
			tail = st.tail
		}
		if st.from == gen {
			slices.Sort(rows)
			return slices.Compact(rows), tail, true
		}
	}
	return nil, -1, false
}

// stepFrom records that d (a copy of d0, its rows at the same indexes) is
// d0 with rows changed and, from tail on (-1: none), rows at the end.
func (d *Doc) stepFrom(d0 *Doc, rows []int, tail int) {
	d.gen = docGen.Add(1)
	keep := d0.since
	if len(keep) >= sinceMax {
		keep = keep[len(keep)-sinceMax+1:]
	}
	slices.Sort(rows)
	d.since = append(slices.Clip(keep), sinceStep{from: d0.gen, rows: slices.Compact(rows), tail: tail})
}

// SameRow reports whether row a (of one document) shows exactly what row b
// (of another) shows: the same kind of row with the same fields, an item
// row's item the same in every field but its place in its ledger (SameItem).
// It reads every byte of both: run it off the UI goroutine.
func SameRow(a, b Row) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || reflect.TypeOf(a) != reflect.TypeOf(b) {
		return false
	}
	if x, ok := a.(*ItemRow); ok {
		return SameItem(x.Item, b.(*ItemRow).Item)
	}
	if x, ok := a.(*Placeholder); ok {
		y := b.(*Placeholder)
		if x.Section != y.Section || x.Count != y.Count || x.Atoms != y.Atoms || x.Reviewed != y.Reviewed || x.Lapsed != y.Lapsed || len(x.Items) != len(y.Items) {
			return false
		}
		for i := range x.Items {
			if !SameItem(x.Items[i], y.Items[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

// SameItem reports whether a and b are the same item in every field a
// view reads, and of the same file bytes on both sides (its excerpts and
// base file): only the place in its ledger may differ.
func SameItem(a, b *Item) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	x, y := *a, *b
	x.seq, y.seq, x.file, y.file = 0, 0, nil, nil
	if !reflect.DeepEqual(x, y) {
		return false
	}
	fa, fb := a.file, b.file
	if (fa == nil) != (fb == nil) {
		return false
	}
	if fa == nil {
		return true
	}
	same := func(p, q *changeset.Entry) bool {
		return p.Mode == q.Mode && p.Size == q.Size && p.Sum == q.Sum && bytes.Equal(p.Data, q.Data)
	}
	return fa.OldPath == fb.OldPath && fa.NewPath == fb.NewPath && fa.Status == fb.Status &&
		same(&fa.Old, &fb.Old) && same(&fa.New, &fb.New)
}
