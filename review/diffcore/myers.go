package diffcore

import "math"

// myers computes a minimal edit script between two sequences of ids with
// the linear-space divide-and-conquer form of Myers' O(ND) algorithm
// ("An O(ND) Difference Algorithm and Its Variations", 1986, section 4b).
// The bookkeeping that keeps the search inside the edit graph follows the
// bisection in Neil Fraser's diff-match-patch (Apache-2.0).
//
// A search that passes a cost cutoff (about the square root of the
// subproblem size, at least 256 edits) stops and splits at its
// furthest-reaching forward point instead of the optimal one, as git's
// xdiff does. The result stays correct, possibly a little longer than
// minimal, and the time stays near O(N * sqrt(N)) instead of O(N * D).
//
// When the budget runs out inside a subproblem, that subproblem is emitted
// as one replacement and coarse is set; common leading and trailing
// elements and the subproblems already solved are kept.
type myers struct {
	bud    *budget
	out    *editList
	coarse bool
	v      []int // scratch for the forward and backward frontiers
}

// diff appends to m.out the edits turning a into b, where a and b start at
// offsets aOff and bOff of the sequences the edits refer to.
func (m *myers) diff(a, b []uint32, aOff, bOff int) {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
		aOff++
		bOff++
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	whole := edit{aOff, aOff + len(a), bOff, bOff + len(b)}
	if len(a) == 0 || len(b) == 0 {
		m.out.add(whole)
		return
	}
	// With the common ends trimmed and both sides non-empty, the edit
	// distance is at least 2, so the split point found below leaves two
	// strictly smaller subproblems.
	x, y, ok := m.split(a, b)
	if !ok {
		m.coarse = true
		m.out.add(whole)
		return
	}
	m.diff(a[:x], b[:y], aOff, bOff)
	m.diff(a[x:], b[y:], aOff+x, bOff+y)
}

// split returns a point (x, y) on an optimal path from (0, 0) to
// (len(a), len(b)), found where the forward and backward searches meet. It
// returns ok == false if the budget runs out first. Optimality only affects
// readability: any split point yields a correct diff.
func (m *myers) split(a, b []uint32) (x, y int, ok bool) {
	n, mm := len(a), len(b)
	maxD := (n + mm + 1) / 2
	off := maxD + 1 // index of diagonal 0
	size := 2*maxD + 3
	if cap(m.v) < 2*size {
		m.v = make([]int, 2*size)
	}
	vf, vb := m.v[:size], m.v[size:2*size]
	for i := range vf {
		vf[i], vb[i] = -1, -1
	}
	vf[off+1], vb[off+1] = 0, 0

	delta := n - mm
	odd := delta%2 != 0
	cutoff := max(256, isqrt(n+mm))
	bestX, bestY := 0, 0 // furthest-reaching forward point inside the graph
	// Diagonals that ran off the bottom or right of the graph are skipped
	// from then on.
	var fLo, fHi, bLo, bHi int
	for d := 0; d <= maxD; d++ {
		// Forward search: furthest-reaching d-paths from (0, 0) on
		// diagonals k = x - y.
		for k := -d + fLo; k <= d-fHi; k += 2 {
			i := off + k
			var x int
			if k == -d || k != d && vf[i-1] < vf[i+1] {
				x = vf[i+1]
			} else {
				x = vf[i-1] + 1
			}
			y := x - k
			x0 := x
			for x < n && y < mm && a[x] == b[y] {
				x++
				y++
			}
			if !m.bud.spend(1 + x - x0) {
				return 0, 0, false
			}
			vf[i] = x
			if x <= n && y <= mm && x+y > bestX+bestY && (x < n || y < mm) {
				bestX, bestY = x, y
			}
			switch {
			case x > n:
				fHi += 2
			case y > mm:
				fLo += 2
			case odd:
				// The backward diagonal through this point.
				kb := delta - k
				if j := off + kb; j >= 0 && j < size && inGrid(vb[j], kb, n, mm) && x+vb[j] >= n {
					return x, y, true
				}
			}
		}
		// Backward search: the same on the reversed sequences, where
		// (x, y) stands for (n-x, mm-y).
		for k := -d + bLo; k <= d-bHi; k += 2 {
			i := off + k
			var x int
			if k == -d || k != d && vb[i-1] < vb[i+1] {
				x = vb[i+1]
			} else {
				x = vb[i-1] + 1
			}
			y := x - k
			x0 := x
			for x < n && y < mm && a[n-1-x] == b[mm-1-y] {
				x++
				y++
			}
			if !m.bud.spend(1 + x - x0) {
				return 0, 0, false
			}
			vb[i] = x
			switch {
			case x > n:
				bHi += 2
			case y > mm:
				bLo += 2
			case !odd:
				// Split at the forward point on the same diagonal, as
				// diff-match-patch does: it lies on an optimal path.
				kf := delta - k
				if j := off + kf; j >= 0 && j < size && inGrid(vf[j], kf, n, mm) && vf[j]+x >= n {
					return vf[j], vf[j] - kf, true
				}
			}
		}
		if d >= cutoff && bestX+bestY > 0 {
			event("myers.cutoff")
			return bestX, bestY, true
		}
	}
	panic("diffcore: myers search did not meet") // unreachable: D <= maxD
}

// isqrt returns the integer square root of n >= 0.
func isqrt(n int) int {
	r := int(math.Sqrt(float64(n)))
	for r*r > n {
		r--
	}
	for (r+1)*(r+1) <= n {
		r++
	}
	return r
}

// inGrid reports whether frontier value x on diagonal k is a point inside
// the n by m edit graph. Unreached diagonals hold -1, and diagonals that ran
// off the graph keep their last, out-of-range value.
func inGrid(x, k, n, m int) bool {
	y := x - k
	return x >= 0 && x <= n && y >= 0 && y <= m
}
