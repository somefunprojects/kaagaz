package reviewcomp

import (
	"math/rand"
	"testing"
)

// The persistent map against a plain one, every older version kept as it
// was: random keys, colliding hashes included.
func TestPmapPersistent(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, hash := range []func(uint64) uint64{hashID, func(k uint64) uint64 { return k % 7 }} {
		m := newPmap[uint64, int](hash)
		var versions []*pmap[uint64, int]
		var plains []map[uint64]int
		plain := map[uint64]int{}
		for step := 0; step < 300; step++ {
			n := 1 + r.Intn(20)
			ks, vs := make([]uint64, n), make([]int, n)
			for i := range ks {
				ks[i], vs[i] = uint64(r.Intn(500)), r.Int()
				plain[ks[i]] = vs[i]
			}
			if r.Intn(4) == 0 { // some taken out
				m = m.delAll(ks)
				for _, k := range ks {
					delete(plain, k)
				}
			} else if r.Intn(2) == 0 {
				m = m.setAll(ks, vs)
			} else {
				for i := range ks {
					m = m.set(ks[i], vs[i])
				}
			}
			cp := make(map[uint64]int, len(plain))
			for k, v := range plain {
				cp[k] = v
			}
			versions, plains = append(versions, m), append(plains, cp)
		}
		for i, v := range versions {
			if v.n != len(plains[i]) {
				t.Fatalf("version %d: %d keys, want %d", i, v.n, len(plains[i]))
			}
			for k := uint64(0); k < 500; k++ {
				got, ok := v.get(k)
				want, wok := plains[i][k]
				if ok != wok || got != want {
					t.Fatalf("version %d key %d: %v %v, want %v %v", i, k, got, ok, want, wok)
				}
			}
		}
	}
}
