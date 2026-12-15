package reviewdoc

import (
	"cmp"
	"container/heap"
	"path"
	"slices"
)

// typesFirst puts, in each section of out (ByCalls' layout: sections
// together and in order), the section's changed types first, as one block:
// in source order (path, then place in the base), except that a type
// another type uses comes before that one (a cycle of uses, A's field a B
// and B's an A, placed as one in source order). The other items follow in
// out's order. So a type comes before every item of its section that uses
// it, and a section with no types is out's as it is. A type is an item
// that declares a type (gounits.Flow.Types; a const never is) and no
// function: an item mixing both stays among the others. A type uses
// another of its package when its declaration (either side) names it,
// bare, in a type position (gounits.Flow.TypeRefs, typeIndex.uses). The
// binary section is left as it is.
func typesFirst(out []*Item) []*Item {
	for lo := 0; lo < len(out); {
		s, hi := out[lo].Section(), lo+1
		for hi < len(out) && out[hi].Section() == s {
			hi++
		}
		if s != SectionBinary {
			typesFirstIn(out[lo:hi])
		}
		lo = hi
	}
	return out
}

// isType: it declares a type-ish name and no function or method.
func isType(it *Item) bool {
	fl := it.Flow
	return fl != nil && len(fl.Types) > 0 && len(fl.Funcs)+len(fl.Methods) == 0
}

// srcPlace is where it's changes start in the source, one key for every
// item: their first base line (an insertion's is where it goes in the
// base), then their first target line.
func srcPlace(it *Item) [2]int {
	k := [2]int{-1, -1}
	for _, e := range it.Excerpts {
		for _, p := range e.Parts {
			if k[0] < 0 || p.BaseLine < k[0] || p.BaseLine == k[0] && p.TargetLine < k[1] {
				k = [2]int{p.BaseLine, p.TargetLine}
			}
		}
	}
	return k
}

// typesFirstIn reorders sec (one section) in place.
func typesFirstIn(sec []*Item) {
	var tys []*Item
	rest := make([]*Item, 0, len(sec))
	for _, it := range sec {
		if isType(it) && it.OldPath != "" { // a new file's rows stay together
			tys = append(tys, it)
		} else {
			rest = append(rest, it)
		}
	}
	if len(tys) == 0 {
		return
	}
	place := make(map[*Item][2]int, len(tys))
	for _, it := range tys {
		place[it] = srcPlace(it)
	}
	slices.SortStableFunc(tys, func(a, b *Item) int {
		pa, pb := place[a], place[b]
		return cmp.Or(cmp.Compare(itemPath(a.OldPath, a.NewPath), itemPath(b.OldPath, b.NewPath)),
			cmp.Compare(pa[0], pb[0]), cmp.Compare(pa[1], pb[1]))
	})
	ix := newTypeIndex(tys)
	uses := make([][]int, len(tys))
	for i := range tys {
		uses[i] = ix.uses(i)
	}
	out := make([]*Item, 0, len(sec))
	for _, i := range usedFirst(len(tys), uses) {
		out = append(out, tys[i])
	}
	copy(sec, append(out, rest...))
}

// usedFirst orders 0..n-1 so that one another uses (uses[i]: what i
// uses) comes before it, ties in ascending order. A cycle of uses (a
// strongly connected component) is placed as one, its members ascending,
// where its first member would be.
func usedFirst(n int, uses [][]int) []int {
	comp, comps := sccs(n, uses)       // comps: each component's members, ascending
	in := make([]int, len(comps))      // per component: the components it uses not yet out
	users := make([][]int, len(comps)) // per component: the components that use it
	seen := map[[2]int]bool{}
	for i, us := range uses {
		for _, u := range us {
			a, b := comp[i], comp[u]
			if a != b && !seen[[2]int{a, b}] {
				seen[[2]int{a, b}] = true
				in[a]++
				users[b] = append(users[b], a)
			}
		}
	}
	// ready components by their first member
	var ready intHeap
	first := make(map[int]int, len(comps)) // first member → component
	for c, m := range comps {
		first[m[0]] = c
		if in[c] == 0 {
			ready = append(ready, m[0])
		}
	}
	heap.Init(&ready)
	out := make([]int, 0, n)
	for ready.Len() > 0 {
		c := first[heap.Pop(&ready).(int)]
		out = append(out, comps[c]...)
		for _, u := range users[c] {
			if in[u]--; in[u] == 0 {
				heap.Push(&ready, comps[u][0])
			}
		}
	}
	return out
}

// sccs is the strongly connected components of the graph 0..n-1 →
// uses[i] (Tarjan's, without recursion): each node's component, and each
// component's members ascending.
func sccs(n int, uses [][]int) ([]int, [][]int) {
	index, low, comp := make([]int, n), make([]int, n), make([]int, n)
	for i := range index {
		index[i], comp[i] = -1, -1
	}
	onStack := make([]bool, n)
	var stack []int
	var comps [][]int
	next := 0
	type frame struct{ v, e int }
	for root := range n {
		if index[root] >= 0 {
			continue
		}
		call := []frame{{root, 0}}
		index[root], low[root] = next, next
		next++
		stack = append(stack, root)
		onStack[root] = true
		for len(call) > 0 {
			f := &call[len(call)-1]
			if f.e < len(uses[f.v]) {
				w := uses[f.v][f.e]
				f.e++
				if index[w] < 0 {
					index[w], low[w] = next, next
					next++
					stack = append(stack, w)
					onStack[w] = true
					call = append(call, frame{w, 0})
				} else if onStack[w] {
					low[f.v] = min(low[f.v], index[w])
				}
				continue
			}
			v := f.v
			call = call[:len(call)-1]
			if len(call) > 0 {
				p := call[len(call)-1].v
				low[p] = min(low[p], low[v])
			}
			if low[v] == index[v] {
				var m []int
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					comp[w] = len(comps)
					m = append(m, w)
					if w == v {
						break
					}
				}
				slices.Sort(m)
				comps = append(comps, m)
			}
		}
	}
	return comp, comps
}

type intHeap []int

func (h intHeap) Len() int           { return len(h) }
func (h intHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h intHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *intHeap) Push(x any)        { *h = append(*h, x.(int)) }
func (h *intHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// typeIndex finds the types a type's references name: by name, directory
// and package clause.
type typeIndex struct {
	tys []*Item
	dir []string
	by  map[[3]string][]int
}

func newTypeIndex(tys []*Item) *typeIndex {
	ix := &typeIndex{tys: tys, dir: make([]string, len(tys)), by: map[[3]string][]int{}}
	for i, it := range tys {
		ix.dir[i] = path.Dir(itemPath(it.OldPath, it.NewPath))
		for _, nm := range it.Flow.Types {
			for _, pk := range it.Flow.Packages {
				k := [3]string{nm, ix.dir[i], pk}
				ix.by[k] = append(ix.by[k], i)
			}
		}
	}
	return ix
}

// uses is the types (indexes into tys) type i names in its declaration
// (either side: a type's signature is its whole declaration), each once,
// not itself: a bare name, a type of its own directory and package clause.
// A qualified name (pkg.T) or a dot import makes no use: a type of
// another package keeps its place in source order.
func (ix *typeIndex) uses(i int) []int {
	var out []int
	seen := map[int]bool{i: true}
	for _, r := range ix.tys[i].Flow.TypeRefs {
		for _, t := range ix.by[[3]string{r.Name, ix.dir[i], r.Package}] {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}
