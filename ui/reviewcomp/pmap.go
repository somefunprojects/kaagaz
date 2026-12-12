package reviewcomp

import "slices"

// pmap is a persistent hash map (a hash trie, 16 ways a level): set returns
// a new map and leaves the old one as it was, copying only the nodes on the
// key's path. A patched composite (patch.go) keeps the lookups of the
// segments it made in one, laid over the last full build's maps: the work
// of a patch is its own items times the trie's depth (log16 of the items
// patched since that build), never the review's size.
type pmap[K comparable, V any] struct {
	root *pnode[K, V]
	n    int
	hash func(K) uint64
}

// pnode is a branch (kids) or, with leaf set, the entries whose keys hash
// to h: a path ends as soon as one key is under it.
type pnode[K comparable, V any] struct {
	kids [16]*pnode[K, V]
	leaf []pentry[K, V]
	h    uint64
}

type pentry[K comparable, V any] struct {
	k K
	v V
}

func newPmap[K comparable, V any](hash func(K) uint64) *pmap[K, V] {
	return &pmap[K, V]{hash: hash}
}

func (n *pnode[K, V]) isLeaf() bool { return n.leaf != nil }

// get returns the value of k.
func (m *pmap[K, V]) get(k K) (v V, ok bool) {
	if m == nil {
		return v, false
	}
	h := m.hash(k)
	n := m.root
	for d := 0; n != nil && !n.isLeaf(); d++ {
		n = n.kids[(h>>(4*d))&15]
	}
	if n == nil || n.h != h {
		return v, false
	}
	for _, e := range n.leaf {
		if e.k == k {
			return e.v, true
		}
	}
	return v, false
}

// set returns m with k set to v.
func (m *pmap[K, V]) set(k K, v V) *pmap[K, V] {
	return m.setAll([]K{k}, []V{v})
}

// setAll returns m with each of ks set to its value in vs (vs[i] is
// ks[i]'s): the nodes on their paths are copied once each, whatever
// number of the keys share them.
func (m *pmap[K, V]) setAll(ks []K, vs []V) *pmap[K, V] {
	if len(ks) == 0 {
		return m
	}
	out := &pmap[K, V]{hash: m.hash, n: m.n, root: m.root}
	owned := map[*pnode[K, V]]bool{} // nodes this call made: changed in place
	own := func(n *pnode[K, V]) *pnode[K, V] {
		if n != nil && owned[n] {
			return n
		}
		c := &pnode[K, V]{}
		if n != nil {
			*c = *n
			if n.leaf != nil {
				c.leaf = append([]pentry[K, V](nil), n.leaf...)
			}
		}
		owned[c] = true
		return c
	}
	var put func(n *pnode[K, V], d int, h uint64, k K, v V) *pnode[K, V]
	put = func(n *pnode[K, V], d int, h uint64, k K, v V) *pnode[K, V] {
		switch {
		case n == nil:
			out.n++
			c := own(nil)
			c.h, c.leaf = h, []pentry[K, V]{{k, v}}
			return c
		case n.isLeaf() && n.h == h:
			c := own(n)
			for i, e := range c.leaf {
				if e.k == k {
					c.leaf[i].v = v
					return c
				}
			}
			out.n++
			c.leaf = append(c.leaf, pentry[K, V]{k, v})
			return c
		case n.isLeaf():
			// another hash ends here: a branch, the leaf one level down
			b := own(nil)
			b.kids[(n.h>>(4*d))&15] = n
			return put(b, d, h, k, v)
		}
		c := own(n)
		i := (h >> (4 * d)) & 15
		c.kids[i] = put(c.kids[i], d+1, h, k, v)
		return c
	}
	for j, k := range ks {
		out.root = put(out.root, 0, m.hash(k), k, vs[j])
	}
	return out
}

// hashID spreads an item ID over the trie (they are counted from 1).
func hashID(id uint64) uint64 {
	id ^= id >> 33
	id *= 18397679294719823053 // splitmix64's (MurmurHash3's fmix64) multipliers
	id ^= id >> 33
	id *= 14181476777654086739
	id ^= id >> 33
	return id
}

// hashContent is a content id's first 8 bytes: it is a hash already.
func hashContent(c [32]byte) uint64 {
	var h uint64
	for i := 0; i < 8; i++ {
		h = h<<8 | uint64(c[i])
	}
	return h
}

// delAll returns m without the keys ks (those it has): the nodes on their
// paths are copied once each; a node left empty goes.
func (m *pmap[K, V]) delAll(ks []K) *pmap[K, V] {
	if m == nil || m.root == nil || len(ks) == 0 {
		return m
	}
	out := &pmap[K, V]{hash: m.hash, n: m.n, root: m.root}
	owned := map[*pnode[K, V]]bool{}
	own := func(n *pnode[K, V]) *pnode[K, V] {
		if owned[n] {
			return n
		}
		c := &pnode[K, V]{}
		*c = *n
		if n.leaf != nil {
			c.leaf = append([]pentry[K, V](nil), n.leaf...)
		}
		owned[c] = true
		return c
	}
	var del func(n *pnode[K, V], d int, h uint64, k K) *pnode[K, V]
	del = func(n *pnode[K, V], d int, h uint64, k K) *pnode[K, V] {
		if n == nil {
			return nil
		}
		if n.isLeaf() {
			if n.h != h {
				return n
			}
			i := slices.IndexFunc(n.leaf, func(e pentry[K, V]) bool { return e.k == k })
			if i < 0 {
				return n
			}
			out.n--
			if len(n.leaf) == 1 {
				return nil
			}
			c := own(n)
			c.leaf = slices.Delete(c.leaf, i, i+1)
			return c
		}
		i := (h >> (4 * d)) & 15
		kid := del(n.kids[i], d+1, h, k)
		if kid == n.kids[i] {
			return n
		}
		c := own(n)
		c.kids[i] = kid
		for _, x := range c.kids {
			if x != nil {
				return c
			}
		}
		return nil
	}
	for _, k := range ks {
		out.root = del(out.root, 0, m.hash(k), k)
	}
	return out
}
