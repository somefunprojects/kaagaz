package pairwise

import "testing"

// key encodes each index with only 16 bits (byte(v>>8), byte(v)), so out-of-range
// indices differing by multiples of 65536 collide with kept tuples in Keep.
func TestZZSBRev2KeepNo16BitKeyCollision(t *testing.T) {
	keep := Keep([]int{2, 2}, nil)
	for _, bad := range [][2]int{{65536, 0}, {-65536, 0}, {0, 65536}, {65537, 1}} {
		if keep(bad[0], bad[1]) {
			t.Errorf("Keep([]int{2, 2}, nil)(%d, %d) = true, want false (16-bit key collision)", bad[0], bad[1])
		}
	}
}

// Empty axes (0-ary product) has 1 tuple ([]int{}), not 0; Cases([]int{}, nil)
// returns nil because pairsOf([]int{}) is empty.
func TestZZSBRev2EmptyAxes(t *testing.T) {
	got := Cases([]int{}, nil)
	if len(got) != 1 || len(got[0]) != 0 {
		t.Fatalf("Cases([]int{}, nil) = %v, want [[]]", got)
	}
}
