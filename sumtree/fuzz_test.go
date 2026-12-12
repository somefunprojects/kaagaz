package sumtree

import (
	"slices"
	"testing"
)

type bytesSource []byte

func (b *bytesSource) IntN(n int) int {
	if len(*b) == 0 || n <= 0 {
		return 0
	}
	v := int((*b)[0])
	*b = (*b)[1:]
	if n > 256 && len(*b) > 0 {
		v = v<<8 | int((*b)[0])
		*b = (*b)[1:]
	}
	return v % n
}

func FuzzMutable(f *testing.F) {
	f.Add(uint16(300), []byte{1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Fuzz(func(t *testing.T, n0 uint16, data []byte) {
		src := bytesSource(data)
		base := seq(0, int(n0%4000))
		m := FromSlice(base).Mutable()
		model := slices.Clone(base)
		type snap struct {
			tr   tree
			want []val
		}
		snaps := []snap{{FromSlice(base), base}}
		next := 1 << 20
		for len(src) > 0 {
			op := src.IntN(8)
			n := len(model)
			from := src.IntN(n + 1)
			to := from + src.IntN(min(n-from, 40)+1)
			if op == 7 {
				to = from + src.IntN(n-from+1)
			}
			k := src.IntN(20)
			if op == 6 {
				k = src.IntN(300)
			}
			ins := seq(next, k)
			next += k
			m.Splice(from, to, ins...)
			model = slices.Concat(model[:from], ins, model[to:])
			if src.IntN(2) == 0 {
				snaps = append(snaps, snap{m.Freeze(), slices.Clone(model)})
			}
			if src.IntN(8) == 0 {
				m = m.Freeze().Mutable()
			}
		}
		check(t, treeOf(m.root), model)
		for _, s := range snaps {
			check(t, s.tr, s.want)
		}
	})
}
