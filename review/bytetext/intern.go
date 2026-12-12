package bytetext

import (
	"bytes"
	"hash/maphash"
)

// Interner maps byte strings to small dense ids: equal strings get equal ids,
// and ids are assigned 0, 1, 2, ... in first-seen order, so they can index
// slices. Diff algorithms compare ids instead of bytes.
//
// Interned strings are retained, not copied, so their bytes must not be
// modified while the Interner is in use; slices of a Text satisfy this.
//
// Ids are uint32, so an Interner holds at most 2^32-1 distinct strings;
// diffcore.Diff refuses inputs that could need more.
//
// The zero value is ready to use. An Interner is not safe for concurrent use.
type Interner struct {
	seed  maphash.Seed
	slots []uint32 // open addressing; 0 is empty, otherwise id+1
	keys  [][]byte // keys[id]
	hash  []uint64 // hash[id], kept for cheap probing and growth
}

// Len returns the number of distinct strings interned so far.
func (in *Interner) Len() int { return len(in.keys) }

// Intern returns the id of b, assigning the next id if b is new.
func (in *Interner) Intern(b []byte) uint32 {
	if in.slots == nil {
		in.seed = maphash.MakeSeed()
		in.slots = make([]uint32, 64)
	}
	h := maphash.Bytes(in.seed, b)
	mask := uint64(len(in.slots) - 1)
	for i := h & mask; ; i = (i + 1) & mask {
		s := in.slots[i]
		if s == 0 {
			id := uint32(len(in.keys))
			in.keys = append(in.keys, b)
			in.hash = append(in.hash, h)
			in.slots[i] = id + 1
			if 2*len(in.keys) > len(in.slots) {
				in.grow()
			}
			return id
		}
		if id := s - 1; in.hash[id] == h && bytes.Equal(in.keys[id], b) {
			return id
		}
	}
}

// grow doubles the table, keeping the load factor at most 1/2.
func (in *Interner) grow() {
	in.slots = make([]uint32, 2*len(in.slots))
	mask := uint64(len(in.slots) - 1)
	for id, h := range in.hash {
		i := h & mask
		for in.slots[i] != 0 {
			i = (i + 1) & mask
		}
		in.slots[i] = uint32(id) + 1
	}
}
