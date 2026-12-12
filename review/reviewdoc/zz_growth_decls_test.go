package reviewdoc

import "testing"

// Declarations in one file: 100 and 200 functions of 2 lines.
func TestGrowthOneFileDiffDecls(t *testing.T) {
	var a [2]uint64
	for i, funcs := range []int{100, 200} {
		l := growthLedger(t, 1, funcs, 2, 1)
		a[i] = growthAllocs(func() { growthOpen(t, NewMemStore(), l) })
	}
	growthCheck(t, "Open, one file of 100 → 200 changed functions", a[0], a[1])
}
