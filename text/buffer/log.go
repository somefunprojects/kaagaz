package buffer

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/somefunprojects/kaagaz/text/change"
)

// entryLog is an immutable view of the first n log entries. Entries live
// in fixed-size blocks, so appending never copies old entries (a single
// slice would copy the whole log every time it grew: over 100 MB, and
// milliseconds on one keystroke, at a million entries). Views share
// blocks: only the head's view is appended to, and it writes only at
// index n, which no other view reads.
type entryLog struct {
	blocks []*logBlock
	n      int
	cache  *composeCache // shared by every view of one buffer's log
}

const logBlockSize = 256

type logBlock [logBlockSize]Entry

// at returns entry i (0-based: the entry that made revision i+1).
func (l entryLog) at(i int) *Entry { return &l.blocks[i/logBlockSize][i%logBlockSize] }

// appended returns the view with e added. l must be the head's view.
func (l entryLog) appended(e Entry) entryLog {
	if l.n == len(l.blocks)*logBlockSize {
		l.blocks = append(l.blocks, new(logBlock))
	}
	*l.at(l.n) = e
	l.n++
	return l
}

// prefix returns the view of the first n entries; it must never be
// appended to.
func (l entryLog) prefix(n int) entryLog {
	nb := (n + logBlockSize - 1) / logBlockSize
	return entryLog{blocks: l.blocks[:nb:nb], n: n, cache: l.cache}
}

// composeCache keeps the compositions of aligned blocks of the log (of
// 256, 4096 and 65536 entries, forwards and as inverses), so that
// composing E entries costs a few block compositions instead of E. Blocks
// are immutable once complete, so every snapshot of a buffer shares one
// cache. It holds at most cacheBudget replacements; past that, blocks are
// composed but not kept.
type composeCache struct {
	mu     sync.Mutex
	blocks map[blockKey]change.Set
	size   int
}

type blockKey struct {
	level   uint8 // the block holds 1<<level entries
	inverse bool
	index   int
}

var cacheLevels = [...]uint8{16, 12, 8} // largest first

const cacheBudget = 1 << 21

func newComposeCache() *composeCache {
	return &composeCache{blocks: map[blockKey]change.Set{}}
}

// logReadHook, when set (by tests only), is called with the number of log
// entries every composition (compose) and replay (SnapshotAt) is about to
// read, on the goroutine that reads them. Tests use it to count where work
// in proportion to the log is done (with or without the buffer's lock)
// instead of timing it.
var logReadHook atomic.Pointer[func(entries int)]

func logRead(entries int) {
	if f := logReadHook.Load(); f != nil {
		(*f)(entries)
	}
}

// compose returns the composition of entries [from, to) (0-based), or of
// their inverses newest first if inverse is set. n is the length of the
// text at from (forwards) or at to (inverse), used when the range is
// empty.
func (l entryLog) compose(from, to int, inverse bool, n int) change.Set {
	logRead(to - from)
	if from == to {
		cs, _ := change.New(n)
		return cs
	}
	var pieces []change.Set
	for p := from; p < to; {
		took := false
		if l.cache != nil {
			for _, lv := range cacheLevels {
				size := 1 << lv
				if p%size == 0 && p+size <= to {
					pieces = append(pieces, l.block(blockKey{lv, inverse, p / size}))
					p += size
					took = true
					break
				}
			}
		}
		if !took {
			pieces = append(pieces, l.one(p, inverse))
			p++
		}
	}
	if inverse {
		slices.Reverse(pieces)
	}
	return composeAll(pieces)
}

func (l entryLog) one(i int, inverse bool) change.Set {
	if inverse {
		return l.at(i).Inverse
	}
	return l.at(i).Changes
}

// block returns a cached block, composing it (from the next level down, or
// from entries) if needed.
func (l entryLog) block(k blockKey) change.Set {
	c := l.cache
	c.mu.Lock()
	cs, ok := c.blocks[k]
	c.mu.Unlock()
	if ok {
		return cs
	}
	size := 1 << k.level
	from := k.index * size
	var pieces []change.Set
	if k.level > cacheLevels[len(cacheLevels)-1] {
		sub := k.level - 4
		for i := range 16 {
			pieces = append(pieces, l.block(blockKey{sub, k.inverse, k.index*16 + i}))
		}
	} else {
		for i := from; i < from+size; i++ {
			pieces = append(pieces, l.one(i, k.inverse))
		}
	}
	if k.inverse {
		slices.Reverse(pieces)
	}
	cs = composeAll(pieces)
	c.mu.Lock()
	if _, ok := c.blocks[k]; !ok && c.size+len(cs.Edits()) <= cacheBudget {
		c.blocks[k] = cs
		c.size += len(cs.Edits())
	}
	c.mu.Unlock()
	return cs
}

// composeAll composes sets in order, pairwise, so that each composition is
// of sets of similar size: O(T log k) for k sets of total size T.
func composeAll(sets []change.Set) change.Set {
	switch len(sets) {
	case 1:
		return sets[0]
	case 2:
		return sets[0].Compose(sets[1])
	}
	h := len(sets) / 2
	return composeAll(sets[:h]).Compose(composeAll(sets[h:]))
}
