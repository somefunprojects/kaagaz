package reviewdoc

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"
)

// CallOrder returns items in call order, section by section (code, tests,
// generated, as they come in items), without the binary section's items:
// there is nothing in them to read in any order (their bytes are not
// shown). Within a section: the changed functions no other changed
// function of the section calls (entry points) each with what it calls,
// depth first, the entry point that reaches the most changed functions
// first (ties in items' order); a type, var or
// const just before the first item placed that mentions it; then what is
// left of those in items' order (a cycle nothing outside calls, a type
// nothing changed mentions); then the items with nothing to place
// (imports, comments, files that are not Go) in items' order.
//
// Names only (Item.Flow): Name(...) is a changed function of that name in
// the same directory; pkg.Name(...), pkg an import of the file, every
// changed function of that name in another directory, in items' order;
// x.Name(...) otherwise the one changed method or function (in another
// directory) of that name, and nothing when there are several. A call
// through an interface or a function value names no declaration: not
// followed. Each item is placed once.
func CallOrder(items []*Item) []*Item {
	var secs []Section
	by := map[Section][]*Item{}
	for _, it := range items {
		s := it.Section()
		if s == SectionBinary {
			continue
		}
		if _, ok := by[s]; !ok {
			secs = append(secs, s)
		}
		by[s] = append(by[s], it)
	}
	out := make([]*Item, 0, len(items))
	for _, s := range secs {
		out = append(out, callOrderIn(by[s])...)
	}
	return out
}

func callOrderIn(items []*Item) []*Item {
	n := len(items)
	dir := make([]string, n)
	isFn, placeable := make([]bool, n), make([]bool, n)
	funcs, methods, values := map[string][]int{}, map[string][]int{}, map[string][]int{}
	for i, it := range items {
		fl := it.Flow
		if fl == nil {
			continue
		}
		dir[i] = path.Dir(itemPath(it.OldPath, it.NewPath))
		for _, nm := range fl.Funcs {
			funcs[nm] = append(funcs[nm], i)
		}
		for _, nm := range fl.Methods {
			methods[nm] = append(methods[nm], i)
		}
		for _, nm := range fl.Values {
			values[nm] = append(values[nm], i)
		}
		isFn[i] = len(fl.Funcs)+len(fl.Methods) > 0
		placeable[i] = isFn[i] || len(fl.Values) > 0
	}
	// match appends to into the items of list a name names from item i:
	// same directory for a bare name, any (methods) or another (pkg.Name)
	// for a name after a dot; in items' order, i itself and repeats left out.
	match := func(into []int, seen map[int]bool, i int, list []int, sel bool) []int {
		for _, j := range list {
			if j == i || seen[j] || (!sel && dir[j] != dir[i]) {
				continue
			}
			seen[j] = true
			into = append(into, j)
		}
		return into
	}
	other := func(i int, list []int) []int { // funcs[name] in another directory
		var out []int
		for _, j := range list {
			if dir[j] != dir[i] {
				out = append(out, j)
			}
		}
		return out
	}
	callees := make([][]int, n)
	called := make([]bool, n)
	for i := range items {
		if !isFn[i] {
			continue
		}
		seen := map[int]bool{}
		for _, c := range items[i].Flow.Calls {
			switch {
			case !c.Sel:
				callees[i] = match(callees[i], seen, i, funcs[c.Name], false)
			case c.Pkg:
				callees[i] = match(callees[i], seen, i, other(i, funcs[c.Name]), true)
			default:
				// x.M(): only a name one changed declaration has (err.Error(),
				// f.Close() name none of the review's)
				self := map[int]bool{i: true}
				cands := match(nil, self, -1, methods[c.Name], true)
				cands = match(cands, self, -1, other(i, funcs[c.Name]), true)
				if len(cands) == 1 && !seen[cands[0]] {
					seen[cands[0]] = true
					callees[i] = append(callees[i], cands[0])
				}
			}
		}
		for _, j := range callees[i] {
			called[j] = true
		}
	}
	deps := func(i int) []int { // the types, vars and consts item i mentions
		var out []int
		seen := map[int]bool{}
		for _, u := range items[i].Flow.Uses {
			list := values[u.Name]
			if u.Sel {
				list = other(i, list)
			}
			out = match(out, seen, i, list, u.Sel)
		}
		return out
	}
	// entry points, the one reaching the most changed functions first
	var roots []int
	for i := range items {
		if isFn[i] && !called[i] {
			roots = append(roots, i)
		}
	}
	reach := make([]int, n)
	if len(roots) > 1 {
		stamp, stack := make([]int, n), []int{}
		for r, root := range roots {
			stack = append(stack[:0], root)
			stamp[root] = r + 1
			for len(stack) > 0 {
				i := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				reach[root]++
				for _, j := range callees[i] {
					if stamp[j] != r+1 {
						stamp[j] = r + 1
						stack = append(stack, j)
					}
				}
			}
		}
		slices.SortStableFunc(roots, func(a, b int) int { return cmp.Compare(reach[b], reach[a]) })
	}
	out := make([]*Item, 0, n)
	emitted, busy, expanded := make([]bool, n), make([]bool, n), make([]bool, n)
	// place puts item i after what it mentions (unless it is already being
	// placed further up: a cycle of mentions)
	var place func(i int)
	place = func(i int) {
		if emitted[i] || busy[i] {
			return
		}
		busy[i] = true
		for _, d := range deps(i) {
			place(d)
		}
		busy[i] = false
		if !emitted[i] {
			emitted[i] = true
			out = append(out, items[i])
		}
	}
	var visit func(i int)
	visit = func(i int) {
		if expanded[i] {
			return
		}
		expanded[i] = true
		place(i)
		for _, c := range callees[i] {
			visit(c)
		}
	}
	for _, r := range roots {
		visit(r)
	}
	for i := range items {
		if isFn[i] {
			visit(i) // a cycle no entry point reaches
		}
	}
	for i := range items {
		if placeable[i] {
			place(i)
		}
	}
	for i := range items {
		if !emitted[i] {
			emitted[i] = true
			out = append(out, items[i])
		}
	}
	return out
}

// OrderKeys names each of items so that a reload of the same review names
// the same item the same way while its text changes: its file and the Go
// declarations it is in, or its file and its place among that file's
// items without declarations; a repeat gets its count. items in the
// document's order.
func OrderKeys(items []*Item) []string {
	out := make([]string, len(items))
	seen, at := map[string]int{}, map[string]int{}
	for i, it := range items {
		p := itemPath(it.OldPath, it.NewPath)
		var k string
		if len(it.Decls) > 0 {
			k = p + "\x00" + strings.Join(it.Decls, "\x00")
		} else {
			at[p]++
			k = p + "\x00#" + strconv.Itoa(at[p])
		}
		if seen[k]++; seen[k] > 1 {
			k += "\x00" + strconv.Itoa(seen[k])
		}
		out[i] = k
	}
	return out
}
