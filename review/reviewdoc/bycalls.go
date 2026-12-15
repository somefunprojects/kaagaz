package reviewdoc

import (
	"cmp"
	"slices"
	"strings"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// ByCalls is a Lens (Options.Lens, with LensReadsNoMarks) that lays each
// section out in call order (CallOrder) with a file's items together:
// files in the order of their first item in the call order, a file's items
// in that order; then the section's changed types taken out of their
// files' runs and put first, as one block (typesFirst), so that a type
// comes before its users; the binary section, which CallOrder leaves
// out, in rank order with a file's items together too (moved up to its
// first).
// CallOrder breaks its ties by ranked's order, so the layout is as
// deterministic as the rank. It reads no marks.
func ByCalls(ranked []*Item) []*Item {
	return typesFirst(byFiles(ranked))
}

// byFiles is ByCalls before typesFirst: a file's items all together.
func byFiles(ranked []*Item) []*Item {
	at := make(map[*Item]int, len(ranked))
	for i, it := range CallOrder(ranked) {
		at[it] = i
	}
	for i, it := range ranked {
		if _, ok := at[it]; !ok {
			at[it] = len(ranked) + i // not placed: after the placed, in rank order
		}
	}
	first := make(map[string]int) // per file (Header.Title): its first item's place
	for _, it := range ranked {
		if p, ok := first[it.Header.Title]; !ok || at[it] < p {
			first[it.Header.Title] = at[it]
		}
		if it.AddedGo() {
			at[it] = -1 // "file added" leads its file's rows (front, 2026-12-14); the file's place is as it was
		}
	}
	out := slices.Clone(ranked)
	slices.SortStableFunc(out, func(a, b *Item) int {
		return cmp.Or(cmp.Compare(a.Section(), b.Section()),
			cmp.Compare(first[a.Header.Title], first[b.Header.Title]),
			cmp.Compare(at[a], at[b]))
	})
	return out
}

// Ranked is the document's items in rank order: Items when the document
// was built without a lens. An order of its own (the call order's walk)
// starts from it, so that it is the same in every layout.
func (d *Doc) Ranked() []*Item {
	if d.fr == nil || d.fr.opt.Lens == nil {
		return d.Items
	}
	out := slices.Clone(d.Items)
	rank(out) // total (its last key is the ledger's order): Items' order does not matter
	return out
}

// AddedGo reports whether it is an added Go file's creation row: the textless row headed "file added".
// A link or a submodule named x.go is not one, and neither is a copy.
func (it *Item) AddedGo() bool {
	return it.OldPath == "" && strings.HasSuffix(it.NewPath, ".go") && len(it.Excerpts) == 1 && it.Excerpts[0].Kind == changeset.KindAdd &&
		(it.Excerpts[0].NewMode == changeset.ModeFile || it.Excerpts[0].NewMode == changeset.ModeExec)
}
