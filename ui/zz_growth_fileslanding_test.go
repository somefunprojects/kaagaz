package ui

import "testing"

// Changed files: 40 and 80 files of three functions, all in one directory
// (work per file that lists its directory is then quadratic).
func TestGrowthFilesLanding(t *testing.T) {
	ax := gaxisFilesIn(1)
	var f [2]gframes
	for i, n := range []int{40, 80} {
		f[i] = growthUIRuns(t, ax.scene(t, n))
	}
	growthUICheck(t, "landing frame, 40 → 80 changed files in one directory", f[0].landing.allocs, f[1].landing.allocs)
	growthUICheck(t, "page scroll after it, 40 → 80 changed files", f[0].scroll.allocs, f[1].scroll.allocs)
}
