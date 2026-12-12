package rowtree

import (
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
)

// The heights the random operations use. Several are not multiples of
// 1/64 px, nor of any binary fraction: the tree must give exact, consistent
// answers for them all the same.
var (
	rowHeights   = []float64{16, 20, 18.5, 17.1, 16.333}
	lineHeights  = []float64{0, 0, 24, 30.25, 19.3, 0.004}
	blockHeights = []float64{0, 10, 37.5, 100, 33.33, 1e-9}
)

// source supplies the choices of a random operation: next(n) is in [0, n).
// ok turns false when a fuzz input runs out.
type source interface {
	next(n int) int
	ok() bool
}

type rngSource struct{ *rand.Rand }

func (r rngSource) next(n int) int { return r.IntN(n) }
func (r rngSource) ok() bool       { return true }

type byteSource struct{ data []byte }

func (b *byteSource) ok() bool { return len(b.data) > 0 }
func (b *byteSource) next(n int) int {
	if len(b.data) == 0 {
		return 0
	}
	v := int(b.data[0])
	b.data = b.data[1:]
	return v % n
}

// op is one applied operation, for failure messages and for mapping
// positions through it.
type op struct {
	desc         string
	at, del, ins int  // of a splice
	rowless      bool // a splice whose new lines came between lines without rows and have none
	refused      bool // the edit broke the rule about fold headers and changed nothing
}

// try applies an edit that the rule about fold headers can refuse: the
// model says whether it must be. A refused edit leaves the model alone and
// the caller with the tree from before it, which carries no error.
func try(t *Tree, m *model, desc string, edit func(Tree) Tree, apply func(*model)) op {
	next := m.clone()
	apply(next)
	u := edit(*t)
	if !next.valid() {
		refused(*t, u, ErrHeaderRows)
		return op{desc: desc + " refused", refused: true}
	}
	if err := u.Err(); err != nil {
		panic(fmt.Sprintf("%s: %v", desc, err))
	}
	*t, *m = u, *next
	return op{desc: desc}
}

// step applies one random operation to both tree and model. Every line it
// touches is below limit, and so is every block it touches; with limit ==
// Count nothing is off limits, and whole-window operations (zoom, wrap
// reset) are included.
func step(t *Tree, m *model, s source, limit int) op {
	n := len(m.lines)
	everything := limit == n
	pick := func(k int) int { return s.next(max(k, 1)) } // a line in [0, k)
	block := func() BlockID {                            // a block on a line below limit, or one that does not exist
		var ids []BlockID
		for _, b := range m.layout().blocks {
			if b.Line < limit || n == 0 {
				ids = append(ids, b.ID)
			}
		}
		if len(ids) == 0 || everything && s.next(16) == 0 {
			return m.lastID + 1
		}
		return ids[s.next(len(ids))]
	}
	kind := s.next(20)
	if limit == 0 && kind >= 5 && !everything {
		return op{desc: "nothing"}
	}
	switch {
	case kind < 5 || n == 0:
		at := s.next(limit + 1)
		del, ins := 0, 0
		switch s.next(6) {
		case 0, 1:
			ins = 1 + s.next(3)
		case 2:
			del = min(1+s.next(3), limit-at)
		case 3:
			del, ins = min(1+s.next(4), limit-at), 1+s.next(3)
		case 4:
			del = s.next(limit - at + 1) // up to everything below
		case 5:
			ins = 1 + s.next(20)
		}
		if n > 60 && everything {
			del = min(del+s.next(30), limit-at)
		}
		*t = t.Splice(at, del, ins)
		rowless := m.splice(at, del, ins)
		return op{desc: fmt.Sprintf("Splice(%d, %d, %d)", at, del, ins), at: at, del: del, ins: ins, rowless: rowless}
	case kind < 7:
		first, rows := pick(limit), s.next(5)
		if s.next(4) > 0 {
			return try(t, m, fmt.Sprintf("SetWrap(%d, %d)", first, rows),
				func(t Tree) Tree { return t.SetWrap(first, rows) },
				func(m *model) { m.lines[first].rows = rows })
		}
		last := first + s.next(min(limit-first, 6))
		if s.next(2) == 0 {
			rows = 0 // ranges of lines without rows: widgets, and the middles of flows
		}
		return try(t, m, fmt.Sprintf("SetWraps(%d, %d, %d)", first, last, rows),
			func(t Tree) Tree { return t.SetWraps(first, last, rows) },
			func(m *model) {
				for i := first; i <= last; i++ {
					m.lines[i].rows = rows
				}
			})
	case kind < 8:
		line, h := pick(limit), lineHeights[s.next(len(lineHeights))]
		*t = t.SetRowHeight(line, h)
		m.lines[line].h = h
		return op{desc: fmt.Sprintf("SetRowHeight(%d, %v)", line, h)}
	case kind < 11:
		first := pick(limit)
		last := first + s.next(min(limit-first, 8))
		if s.next(3) == 0 {
			return try(t, m, fmt.Sprintf("Unfold(%d, %d)", first, last),
				func(t Tree) Tree { return t.Unfold(first, last) },
				func(m *model) { m.fold(first, last, -1) })
		}
		return try(t, m, fmt.Sprintf("Fold(%d, %d)", first, last),
			func(t Tree) Tree { return t.Fold(first, last) },
			func(m *model) { m.fold(first, last, 1) })
	case kind < 12:
		line := pick(limit)
		*t = t.Unhide(line)
		m.unhide(line)
		return op{desc: fmt.Sprintf("Unhide(%d)", line)}
	case kind < 15:
		line, side, order, h := pick(limit), Side(s.next(2)), s.next(3)-1, blockHeights[s.next(len(blockHeights))]
		var id BlockID
		*t, id = t.AddBlock(line, side, order, h)
		if want := m.addBlock(line, side, order, h); id != want {
			panic(fmt.Sprintf("AddBlock gave ID %d, want %d", id, want))
		}
		return op{desc: fmt.Sprintf("AddBlock(%d, %v, %d, %v) = %d", line, side, order, h, id)}
	case kind < 16:
		id, h := block(), blockHeights[s.next(len(blockHeights))]
		u, ok := t.ResizeBlock(id, h)
		if ok != m.resizeBlock(id, h) {
			panic("ResizeBlock disagrees about existence")
		}
		*t = u
		return op{desc: fmt.Sprintf("ResizeBlock(%d, %v)", id, h)}
	case kind < 17:
		id, line, side := block(), pick(limit), Side(s.next(2))
		u, ok := t.MoveBlock(id, line, side)
		if ok != m.moveBlock(id, line, side) {
			panic("MoveBlock disagrees about existence")
		}
		*t = u
		return op{desc: fmt.Sprintf("MoveBlock(%d, %d, %v)", id, line, side)}
	case kind < 19:
		id := block()
		u, ok := t.RemoveBlock(id)
		if _, mok := m.removeBlock(id); ok != mok {
			panic("RemoveBlock disagrees about existence")
		}
		*t = u
		return op{desc: fmt.Sprintf("RemoveBlock(%d)", id)}
	case !everything:
		return op{desc: "nothing"}
	case s.next(4) == 0:
		*t = t.ResetWraps()
		for i := range m.lines {
			m.lines[i].rows = 1
		}
		return op{desc: "ResetWraps"}
	default:
		h := rowHeights[s.next(len(rowHeights))]
		*t = t.SetDefaultRowHeight(h)
		m.def = h
		return op{desc: fmt.Sprintf("SetDefaultRowHeight(%v)", h)}
	}
}

// TestRandom drives tree and model through thousands of mixed operations
// and compares every query after each one. It also keeps old snapshots
// and checks at the end that later edits left them alone.
func TestRandom(t *testing.T) {
	type snapshot struct {
		tree  Tree
		model *model
	}
	seeds := uint64(8)
	if testing.Short() {
		seeds = 2 // all eight in scripts/check full
	}
	for seed := range seeds {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			t.Parallel()
			rng := rngSource{rand.New(rand.NewPCG(seed, 7))}
			lines := rng.next(40)
			tree, m := New(lines, 16), newModel(lines, 16)
			agree(t, tree, m)
			var kept []snapshot
			var log []string
			defer func() {
				if t.Failed() {
					t.Logf("last operations: %v", log[max(0, len(log)-12):])
				}
			}()
			var refusals, rowless int
			for i := range 3000 {
				o := step(&tree, m, rng, len(m.lines))
				log = append(log, o.desc)
				if o.refused {
					refusals++
				}
				if o.rowless {
					rowless++
				}
				agree(t, tree, m)
				if i%100 == 0 {
					kept = append(kept, snapshot{tree, m.clone()})
				}
			}
			// The cases the second review found are among those tried.
			t.Logf("%d edits refused for a fold header without rows, %d splices between lines without rows", refusals, rowless)
			if refusals == 0 || rowless == 0 {
				t.Errorf("not covered: %d refusals, %d splices between lines without rows", refusals, rowless)
			}
			for _, s := range kept {
				agree(t, s.tree, s.model)
			}
		})
	}
}

// TestSnapshotReadsDuringEdits reads one snapshot from several goroutines
// while edits derived from it go on; run with -race.
func TestSnapshotReadsDuringEdits(t *testing.T) {
	rng := rngSource{rand.New(rand.NewPCG(3, 3))}
	tree, m := New(30, 16), newModel(30, 16)
	for range 300 {
		step(&tree, m, rng, len(m.lines))
	}
	snap, want := tree, m.clone()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 20 {
				agree(t, snap, want)
			}
		})
	}
	for range 2000 {
		step(&tree, m, rng, len(m.lines))
	}
	wg.Wait()
	agree(t, tree, m)
}

func FuzzOperations(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19})
	f.Add([]byte("\x0c\x00\x00\x01\x02\x0c\x00\x01\x01\x02\x00\x00\x04\x00"))
	f.Add([]byte("\x00\x03\x05\x13\x09\x02\x07\x09\x04\x06\x00\x00\x02\x0d\x05\x01\x02\x02\x00\x01\x02"))
	f.Fuzz(func(t *testing.T, data []byte) {
		s := &byteSource{data}
		lines := s.next(12)
		tree, m := New(lines, 16), newModel(lines, 16)
		var log []string
		for s.ok() {
			log = append(log, step(&tree, m, s, len(m.lines)).desc)
		}
		defer func() {
			if t.Failed() {
				t.Logf("operations: %v", log)
			}
		}()
		agree(t, tree, m)
	})
}
