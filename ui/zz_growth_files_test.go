package ui

// Doubling tests (growth audit, 2026-11-26): the frame that takes in a
// review, and a page of scrolling after it, grow at most linearly with the
// number of changed files and with the number of comments. They compare
// heap allocations (fewest of three runs, which load does not change) and
// use the rig of zz_growth_rig_test.go.

import (
	"testing"
)

// growthUIMax bounds allocations at 2n over n: linear work gives 2 or a
// little less, quadratic work 4 or a little less.
const growthUIMax = 2.3

func growthUICheck(t *testing.T, what string, small, big uint64) {
	t.Helper()
	r := float64(big) / float64(max(small, 1))
	t.Logf("%s: %d → %d allocations, ratio %.2f", what, small, big, r)
	if r > growthUIMax {
		t.Errorf("%s: allocations grow %.2f× when the size doubles (%d → %d), want at most %.1f×: superlinear", what, r, small, big, growthUIMax)
	}
}

// growthUIRuns is the fewest allocations of each measured frame over three
// workspaces opened on sc.
func growthUIRuns(t *testing.T, sc gscene) gframes {
	t.Helper()
	var ls, ss, as []gcost
	for r := 0; r < 3; r++ {
		f := grunUI(t, sc, nil)
		ls, ss, as = append(ls, f.landing), append(ss, f.scroll), append(as, f.after)
	}
	return gframes{gmin(ls), gmin(ss), gmin(as)}
}

func growthAboveUI(base, x uint64) uint64 {
	if x <= base {
		return 1
	}
	return x - base
}

// Comments: 0, 40 and 80 comments on changed lines of one file whose diff
// is fixed at 1600 lines; the frame that takes them in, the landing of the
// review loaded again, and a page of scrolling, above the cost with none.
func TestGrowthCommentsLanding(t *testing.T) {
	ax := gaxisComments()
	var f [3]gframes
	for i, n := range []int{0, 40, 80} {
		f[i] = growthUIRuns(t, ax.scene(t, n))
	}
	for _, c := range []struct {
		what string
		get  func(gframes) gcost
	}{
		{"frame taking in 40 → 80 comments", func(g gframes) gcost { return g.after }},
		{"landing of the reload with 40 → 80 comments", func(g gframes) gcost { return g.landing }},
		{"page scroll with 40 → 80 comments", func(g gframes) gcost { return g.scroll }},
	} {
		b := c.get(f[0]).allocs
		growthUICheck(t, c.what+" (above none)", growthAboveUI(b, c.get(f[1]).allocs), growthAboveUI(b, c.get(f[2]).allocs))
	}
}
