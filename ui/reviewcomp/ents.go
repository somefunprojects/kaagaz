package reviewcomp

import (
	"iter"
	"sort"
)

// entList is a snapshot's entries (ent) in order, in chunks that a splice
// shares with the snapshot it is made from: a patch makes again the chunks
// its replacements fall in and a header a chunk (a word or so each), not
// a copy of every entry (R102: a fold of one more file among a thousand
// folded copied 32 B a segment). A chunk is never written once made, so a
// snapshot a frame holds never changes under it; tail, the entries after
// the chunks, is only appended to (a build's addSeg), as a slice is.
//
// Every chunk holds chunkMin to chunkMax entries, but for a list of one
// chunk: a splice makes again the chunks it touches with their
// neighbour when too few are left (as a B-tree's leaves).
type entList struct {
	chunks []entChunk
	tail   []ent // after the chunks; their start as is
	n      int   // entries
}

// entChunk is entries of a list, from entry nb on; shift is added to each
// one's start (a splice before them moved their items).
type entChunk struct {
	e     []ent // capacity clipped: never appended to
	shift int
	nb    int
}

const chunkMin, chunkMax = 32, 64

func (l *entList) len() int { return l.n }

// chunk is chunk c of the list, the tail the last (shift 0).
func (l *entList) chunk(c int) entChunk {
	if c < len(l.chunks) {
		return l.chunks[c]
	}
	return entChunk{e: l.tail, nb: l.n - len(l.tail)}
}

// nchunks is the chunks of the list, the tail one if it holds entries.
func (l *entList) nchunks() int {
	if len(l.tail) > 0 {
		return len(l.chunks) + 1
	}
	return len(l.chunks)
}

func (ch *entChunk) at(i int) ent {
	e := ch.e[i]
	e.start += ch.shift
	return e
}

// items is how many items the chunk's entries hold.
func (ch *entChunk) items() int {
	last := ch.e[len(ch.e)-1]
	return last.start + last.sg.len() - ch.e[0].start
}

// at is entry k.
func (l *entList) at(k int) ent {
	if t := l.n - len(l.tail); k >= t {
		return l.tail[k-t]
	}
	c := sort.Search(len(l.chunks), func(c int) bool { return l.chunks[c].nb+len(l.chunks[c].e) > k })
	ch := &l.chunks[c]
	return ch.at(k - ch.nb)
}

// search is the first entry for which f is true (len() if none); f is
// false up to some entry and true from it on (sort.Search).
func (l *entList) search(f func(e ent) bool) int {
	c := sort.Search(len(l.chunks), func(c int) bool {
		ch := &l.chunks[c]
		return f(ch.at(len(ch.e) - 1))
	})
	if c < len(l.chunks) {
		ch := &l.chunks[c]
		return ch.nb + sort.Search(len(ch.e), func(i int) bool { return f(ch.at(i)) })
	}
	t := l.n - len(l.tail)
	return t + sort.Search(len(l.tail), func(i int) bool { return f(l.tail[i]) })
}

// all is the entries with their index, in order.
func (l *entList) all() iter.Seq2[int, ent] {
	return func(yield func(int, ent) bool) {
		for c, nc := 0, l.nchunks(); c < nc; c++ {
			ch := l.chunk(c)
			for i := range ch.e {
				if !yield(ch.nb+i, ch.at(i)) {
					return
				}
			}
		}
	}
}

// push appends e (a full build's index pass).
func (l *entList) push(e ent) {
	l.tail = append(l.tail, e)
	l.n++
	if len(l.tail) == chunkMax {
		l.chunks = append(l.chunks, entChunk{e: l.tail[:chunkMax:chunkMax], nb: l.n - chunkMax})
		l.tail = nil
	}
}

// entsOf is a list of the entries es, owning es (their start as is).
func entsOf(es []ent) entList {
	var b entsBuilder
	b.put(es, false)
	return b.l
}

// entsBuilder makes a list from the front.
type entsBuilder struct {
	l     entList
	items int // the items of the entries so far: the next one's start
}

// ref puts chunk ch of another list next, sharing its entries.
func (b *entsBuilder) ref(ch entChunk) {
	b.l.chunks = append(b.l.chunks, entChunk{e: ch.e[:len(ch.e):len(ch.e)], shift: b.items - ch.e[0].start, nb: b.l.n})
	b.l.n += len(ch.e)
	b.items += ch.items()
}

// put puts entries es next, in chunks of chunkMin to chunkMax when there
// are chunkMin; starts sets their start from the items before them (else
// es hold them).
func (b *entsBuilder) put(es []ent, starts bool) {
	if len(es) == 0 {
		return
	}
	if starts {
		for i := range es {
			es[i].start = b.items
			b.items += es[i].sg.len()
		}
	} else {
		last := es[len(es)-1]
		b.items = last.start + last.sg.len()
	}
	m := (len(es) + chunkMax - 1) / chunkMax
	for i := range m {
		lo, hi := len(es)*i/m, len(es)*(i+1)/m
		b.l.chunks = append(b.l.chunks, entChunk{e: es[lo:hi:hi], shift: 0, nb: b.l.n})
		b.l.n += hi - lo
	}
}

// pop takes the last chunk out, returning its entries (their start as
// they are shown), or nil when there is none.
func (b *entsBuilder) pop() []ent {
	if len(b.l.chunks) == 0 {
		return nil
	}
	ch := b.l.chunks[len(b.l.chunks)-1]
	b.l.chunks = b.l.chunks[:len(b.l.chunks)-1]
	b.l.n -= len(ch.e)
	b.items -= ch.items()
	return ch.appendTo(nil)
}

// appendTo appends the chunk's entries to es, their start as shown.
func (ch *entChunk) appendTo(es []ent) []ent {
	for i := range ch.e {
		es = append(es, ch.at(i))
	}
	return es
}

// spliced is the list with the replacements repl (in order, apart) made:
// entries [k0, k1) of each give way to entries of its segments (their
// start and rows from the segment). The chunks no replacement falls in
// are shared; those it falls in, and the chunk of the place a
// replacement of nothing puts its segments, are made again together, with
// the next chunk (or the one before) when fewer than chunkMin are left.
func (l *entList) spliced(repl []segRepl) entList {
	nc := l.nchunks()
	var b entsBuilder
	if nc == 0 {
		var es []ent
		for _, r := range repl {
			for _, g := range r.segs {
				es = append(es, ent{sg: g, r0: g.r0, r1: g.r1})
			}
		}
		b.put(es, true)
		return b.l
	}
	// dirty: the chunks a replacement falls in, or puts its segments in
	// (ranges of chunks, in order), and a tail too short to be a chunk
	chunkOf := func(k int) int {
		if k >= l.n-len(l.tail) {
			return nc - 1
		}
		return sort.Search(len(l.chunks), func(c int) bool { return l.chunks[c].nb+len(l.chunks[c].e) > k })
	}
	var ranges [][2]int
	for _, r := range repl {
		a, z := chunkOf(min(r.k0, l.n-1)), chunkOf(min(max(r.k1-1, r.k0), l.n-1))
		ranges = append(ranges, [2]int{a, z})
	}
	if len(l.tail) > 0 && len(l.tail) < chunkMin && len(l.chunks) > 0 {
		ranges = append(ranges, [2]int{nc - 1, nc - 1})
	}
	p := 0
	dirty := func(c int) bool { // c never less than the last asked
		for p < len(ranges) && ranges[p][1] < c {
			p++
		}
		return p < len(ranges) && ranges[p][0] <= c
	}
	b.l.chunks = make([]entChunk, 0, nc+len(repl)+1)
	next := 0 // the replacement the region being made applies next
	for c := 0; c < nc; {
		if !dirty(c) {
			b.ref(l.chunk(c))
			c++
			continue
		}
		// the dirty chunks from c on, one region
		d := c + 1
		for d < nc && dirty(d) {
			d++
		}
		lo := l.chunk(c).nb
		last := l.chunk(d - 1)
		hi := last.nb + len(last.e)
		m := hi - lo + chunkMax
		for _, r := range repl[next:] {
			if r.k0 >= hi {
				break
			}
			m += len(r.segs)
		}
		es := make([]ent, 0, m)
		k := lo
		for ; next < len(repl) && (repl[next].k0 < hi || hi == l.n && repl[next].k0 == hi); next++ {
			r := repl[next]
			for ; k < r.k0; k++ {
				es = append(es, l.at(k))
			}
			for _, g := range r.segs {
				es = append(es, ent{sg: g, r0: g.r0, r1: g.r1})
			}
			k = max(k, r.k1)
		}
		for ; k < hi; k++ {
			es = append(es, l.at(k))
		}
		c = d
		if len(es) == 0 {
			continue
		}
		if len(es) < chunkMin {
			switch {
			case c < nc: // with the next chunk
				ch := l.chunk(c)
				es = ch.appendTo(es)
				c++
			default: // with the one before
				es = append(b.pop(), es...)
			}
		}
		b.put(es, true)
	}
	return b.l
}
