// Package pairwise picks the cases a matrix test runs under -short: a set of
// index tuples over axes of given sizes in which every value of every axis
// appears and every pair of values on any two axes appears in at least one
// tuple. The full product still runs without -short; this set is what runs at
// land. A bug that needs three axes at once is left to the full run.
//
// It is for tests only. The choice is deterministic (greedy, ties to the
// first tuple in product order), so a failing cell names the same cell on
// every run.
package pairwise

import "strconv"

// Cases returns the covering tuples for axes of the given sizes. allowed, if
// not nil, says which tuples the test can run at all (the cells its loops
// skip); a pair is owed only when some allowed tuple holds it, and no tuple
// outside allowed is returned. With one axis every allowed value is returned.
// An axis of size 0 (or less) makes the product empty: no tuples. No axes at
// all is the product of nothing, one empty tuple.
func Cases(sizes []int, allowed func(idx []int) bool) [][]int {
	var valid [][]int
	each(sizes, func(idx []int) {
		if allowed == nil || allowed(idx) {
			valid = append(valid, append([]int(nil), idx...))
		}
	})
	owed := map[pair]bool{}
	for _, t := range valid {
		for _, p := range pairsOf(t) {
			owed[p] = true
		}
	}
	var out [][]int
	used := make([]bool, len(valid))
	for len(owed) > 0 {
		best, bestN := -1, 0
		for i, t := range valid {
			if used[i] {
				continue
			}
			n := 0
			for _, p := range pairsOf(t) {
				if owed[p] {
					n++
				}
			}
			if n > bestN {
				best, bestN = i, n
			}
		}
		used[best] = true
		out = append(out, valid[best])
		for _, p := range pairsOf(valid[best]) {
			delete(owed, p)
		}
	}
	return out
}

// Keep returns whether a tuple is one of Cases(sizes, allowed); the test's
// nested loops call it with their indices and skip the rest under -short.
// An index outside its axis is never kept. Call it only under -short, so the
// full run does not depend on this package.
func Keep(sizes []int, allowed func(idx []int) bool) func(idx ...int) bool {
	set := map[string]bool{}
	for _, t := range Cases(sizes, allowed) {
		set[key(t)] = true
	}
	return func(idx ...int) bool {
		if len(idx) != len(sizes) {
			panic("pairwise: Keep called with the wrong number of indices")
		}
		for i, v := range idx {
			if v < 0 || v >= sizes[i] {
				return false
			}
		}
		return set[key(idx)]
	}
}

// pair is value a of axis i with value b of axis j (i < j). One axis alone
// is owed as the pair of itself (i == j), so every value appears; the empty
// tuple of no axes owes one pair of its own (i == j == -1).
type pair struct{ i, a, j, b int }

func pairsOf(t []int) []pair {
	switch len(t) {
	case 0:
		return []pair{{-1, 0, -1, 0}}
	case 1:
		return []pair{{0, t[0], 0, t[0]}}
	}
	var ps []pair
	for i := range t {
		for j := i + 1; j < len(t); j++ {
			ps = append(ps, pair{i, t[i], j, t[j]})
		}
	}
	return ps
}

func each(sizes []int, fn func(idx []int)) {
	for _, n := range sizes {
		if n <= 0 {
			return
		}
	}
	idx := make([]int, len(sizes))
	for {
		fn(idx)
		k := len(idx) - 1
		for k >= 0 {
			idx[k]++
			if idx[k] < sizes[k] {
				break
			}
			idx[k] = 0
			k--
		}
		if k < 0 {
			return
		}
	}
}

func key(t []int) string {
	b := make([]byte, 0, 4*len(t))
	for _, v := range t {
		b = strconv.AppendInt(b, int64(v), 10)
		b = append(b, ',')
	}
	return string(b)
}
