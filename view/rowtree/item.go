package rowtree

import "github.com/somefunprojects/kaagaz/sumtree"

// BlockID identifies a block for as long as it is in a tree. IDs are
// allocated by AddBlock, start at 1 and are never reused within one line of
// history. Two trees edited separately from the same snapshot can allocate
// the same ID.
type BlockID uint64

// Side says whether a block sits above or below its line's text rows.
type Side uint8

const (
	Above Side = iota
	Below
)

func (s Side) String() string {
	if s == Above {
		return "Above"
	}
	return "Below"
}

// item is one tree node's worth of layout. It is either a run of identical
// lines (id == 0) or a block (id != 0). In sequence order, each run is
// preceded by the Above blocks of its first line and followed by the Below
// blocks of its last line; a line that has blocks therefore begins or ends
// a run.
type item struct {
	// Run: lines consecutive buffer lines, each of rows wrap rows (0 for
	// lines that start no row), hidden when depth > 0.
	lines int
	rows  int32
	depth uint16

	// Block: side, and hidden when the line it is attached to is. The
	// flag duplicates the owning run's depth because an item's summary
	// cannot look at its neighbour.
	side   Side
	hidden bool
	order  int

	// h is a run's row height (0 means the tree's default) or a block's
	// height.
	h units

	id BlockID
	// label orders blocks: labels strictly increase along the sequence,
	// so a block can be found from its label by a seek. See blocks.go.
	label uint64
}

func (it *item) isBlock() bool { return it.id != 0 }

// sameRun reports whether two runs can be one.
func (it *item) sameRun(o *item) bool {
	return !it.isBlock() && !o.isBlock() && it.rows == o.rows && it.depth == o.depth && it.h == o.h
}

// rowHeight is the height of one row of a run, given the default.
func (it *item) rowHeight(def units) units {
	if it.h == 0 {
		return def
	}
	return it.h
}

// lineHeight is the height of one line of a run: zero when hidden, and
// when the line has no rows.
func (it *item) lineHeight(def units) units {
	if it.depth > 0 {
		return 0
	}
	return it.rowHeight(def).times(int(it.rows))
}

// summary is what the tree knows about a stretch of items.
//
// Heights are kept in two parts so that changing the default row height
// (zoom) touches no node: defRows counts the visible rows that use the
// default, and px adds up everything with a height of its own.
type summary struct {
	lines   int
	rows    int    // visible wrap rows
	defRows int    // those of them at the default row height
	px      units  // custom-height rows and visible blocks
	label   uint64 // label of the last block, 0 if there is none
}

func (a summary) Add(b summary) summary {
	a.lines += b.lines
	a.rows += b.rows
	a.defRows += b.defRows
	a.px = a.px.plus(b.px)
	if b.label != 0 {
		a.label = b.label
	}
	return a
}

func (s *summary) height(def units) units { return def.times(s.defRows).plus(s.px) }

func (it item) Summary() summary {
	if it.id != 0 {
		s := summary{label: it.label}
		if !it.hidden {
			s.px = it.h
		}
		return s
	}
	s := summary{lines: it.lines}
	if it.depth == 0 {
		s.rows = it.lines * int(it.rows)
		if it.h == 0 {
			s.defRows = s.rows
		} else {
			s.px = it.h.times(s.rows)
		}
	}
	return s
}

// place is the part of a summary that position queries need: how many
// lines, and how much height, come before a point in the sequence. Seeks
// fold it instead of whole summaries because it is half the size, and the
// fold is most of what a seek costs.
type place struct {
	lines   int
	defRows int
	px      units
}

func (a place) Add(b place) place {
	return place{a.lines + b.lines, a.defRows + b.defRows, a.px.plus(b.px)}
}

func (p place) height(def units) units { return def.times(p.defRows).plus(p.px) }

var byPlace = sumtree.Measure[item, summary, place]{
	Summary: func(s *summary) place { return place{s.lines, s.defRows, s.px} },
	Item: func(it *item) place {
		s := it.Summary()
		return place{s.lines, s.defRows, s.px}
	},
}

// placeRows is place with the visible rows before the point as well: for
// finding the row next to a block.
type placeRows struct {
	place
	rows int
}

func (a placeRows) Add(b placeRows) placeRows {
	return placeRows{a.place.Add(b.place), a.rows + b.rows}
}

var byPlaceRows = sumtree.Measure[item, summary, placeRows]{
	Summary: func(s *summary) placeRows { return placeRows{place{s.lines, s.defRows, s.px}, s.rows} },
	Item: func(it *item) placeRows {
		s := it.Summary()
		return placeRows{place{s.lines, s.defRows, s.px}, s.rows}
	},
}

// labelled is the measure for finding a block by its label: the last
// label so far, and the place it is at.
type labelled struct {
	label uint64
	place
}

func (a labelled) Add(b labelled) labelled {
	a.place = a.place.Add(b.place)
	if b.label != 0 {
		a.label = b.label
	}
	return a
}

var byLabel = sumtree.Measure[item, summary, labelled]{
	Summary: func(s *summary) labelled { return labelled{s.label, place{s.lines, s.defRows, s.px}} },
	Item: func(it *item) labelled {
		s := it.Summary()
		return labelled{s.label, place{s.lines, s.defRows, s.px}}
	},
}

// rowCount is the measure for converting between lines and row numbers.
type rowCount struct{ lines, rows int }

func (a rowCount) Add(b rowCount) rowCount { return rowCount{a.lines + b.lines, a.rows + b.rows} }

var byRow = sumtree.Measure[item, summary, rowCount]{
	Summary: func(s *summary) rowCount { return rowCount{s.lines, s.rows} },
	Item: func(it *item) rowCount {
		s := it.Summary()
		return rowCount{s.lines, s.rows}
	},
}

// edge is the measure for opening a window: the line it starts at and the
// last block label before it.
type edge struct {
	lines int
	label uint64
}

func (a edge) Add(b edge) edge {
	a.lines += b.lines
	if b.label != 0 {
		a.label = b.label
	}
	return a
}

var byEdge = sumtree.Measure[item, summary, edge]{
	Summary: func(s *summary) edge { return edge{s.lines, s.label} },
	Item:    func(it *item) edge { return edge{it.lines, it.label} },
}

type (
	items  = sumtree.Tree[item, summary]
	cursor = sumtree.Cursor[item, summary]
)

// entry is one record of the block index: where to look for a block.
type entry struct {
	id    BlockID
	label uint64
}

// maxID summarises index entries, which are sorted by id.
type maxID BlockID

func (a maxID) Add(b maxID) maxID { return max(a, b) }

func (e entry) Summary() maxID { return maxID(e.id) }

type index = sumtree.Tree[entry, maxID]
