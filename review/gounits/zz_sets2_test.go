package gounits

// Fix round of the per-side index (review of 737a7cb9): Unit's key and name
// sets, cut's look-ahead and errChange's renaming are now by map. Each is
// held to the code before, kept here verbatim as the oracle, on large
// rotated and renamed hunks, keys repeated at the start and end, keys that
// differ only in their receiver, and non-ASCII names.

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// oracleCut is Analysis.cut at 737a7cb9.
func oracleCut(a *Analysis, h diffcore.Hunk) ([]diffcore.Hunk, [][]string) {
	var os, ns []seg
	if a.Old != nil {
		os = a.Old.segs(h.Base)
	}
	if a.New != nil {
		ns = a.New.segs(h.Target)
	}
	whole := func() ([]diffcore.Hunk, [][]string) {
		var ks []string
		for _, s := range append(slices.Clone(os), ns...) {
			if !slices.Contains(ks, s.key) {
				ks = append(ks, s.key)
			}
		}
		if len(ks) == 0 {
			ks = []string{"package"}
		}
		return []diffcore.Hunk{h}, [][]string{ks}
	}
	if len(os)+len(ns) <= 1 || (len(os) <= 1 && len(ns) <= 1 && (len(os) == 0 || len(ns) == 0 || os[0].key == ns[0].key)) {
		return whole()
	}
	has := func(ss []seg, k string) bool {
		return slices.ContainsFunc(ss, func(s seg) bool { return s.key == k })
	}
	bpos, tpos := h.Base.Start, h.Target.Start
	var pieces []diffcore.Hunk
	var keys [][]string
	emit := func(ob, oe, nb, ne int, k string) {
		p := diffcore.Hunk{
			Base: bytetext.LineRange{Start: ob, End: oe}, Target: bytetext.LineRange{Start: nb, End: ne},
		}
		p.BaseOff, p.Old = span(a.Old, h, ob, oe, true)
		p.TargetOff, p.New = span(a.New, h, nb, ne, false)
		pieces = append(pieces, p)
		keys = append(keys, []string{k})
	}
	i, j := 0, 0
	for i < len(os) || j < len(ns) {
		switch {
		case i < len(os) && j < len(ns) && os[i].key == ns[j].key:
			emit(os[i].start, os[i].end, ns[j].start, ns[j].end, os[i].key)
			bpos, tpos = os[i].end, ns[j].end
			i++
			j++
		case i < len(os) && !has(ns[j:], os[i].key):
			emit(os[i].start, os[i].end, tpos, tpos, os[i].key)
			bpos = os[i].end
			i++
		case j < len(ns) && !has(os[i:], ns[j].key):
			emit(bpos, bpos, ns[j].start, ns[j].end, ns[j].key)
			tpos = ns[j].end
			j++
		default:
			return whole()
		}
	}
	// The pieces must give back h exactly.
	var ob, nb []byte
	for _, p := range pieces {
		ob = append(ob, p.Old...)
		nb = append(nb, p.New...)
	}
	if !bytes.Equal(ob, h.Old) || !bytes.Equal(nb, h.New) || len(pieces) == 0 ||
		pieces[0].BaseOff != h.BaseOff || pieces[0].TargetOff != h.TargetOff {
		return whole()
	}
	return pieces, keys
}

// sets2File is a Go file of the given declarations, one per line group.
func sets2File(decls []string) string {
	return "package p\n\n" + strings.Join(decls, "\n\n") + "\n"
}

// sets2Decls are declarations whose keys collide in the ways a set can
// get wrong: repeats, receivers, generics, non-ASCII, multi-name vars.
var sets2Decls = []string{
	"func A() int { return 1 }", "func A() int { return 2 }", "func (T) A() {}", "func (*T) A() {}",
	"func (U) A() {}", "func (T[K]) A() {}", "func Ünï() {}", "func ünï() {}", "func Ä(x int) {}",
	"var a, b = 1, 2", "var b, a = 1, 2", "var _ = f(1)", "var _ = f(2)", "func init() {}",
	"func init() { x() }", "type T struct{}", "type T int", "const X = 1", "const X, Ü = 1, 2",
	"//go:noinline\nfunc A() int { return 3 }", "func errFn() error {\n\tif err := g(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}",
	"func errFn() error {\n\tif e := g(); e != nil {\n\t\treturn e\n\t}\n\treturn nil\n}",
}

// sets2Check holds cut of every hunk of f, and Unit of every hunk and of
// all hunks together, to the oracles.
func sets2Check(t *testing.T, name string, f *changeset.FileChange) {
	t.Helper()
	a := Analyze(f)
	if a == nil || a.Problem != "" {
		return
	}
	var all []diffcore.Hunk
	for _, c := range f.Changes {
		for _, h := range c.Hunks {
			all = append(all, h)
			gp, gk := a.cut(h)
			wp, wk := oracleCut(a, h)
			if !reflect.DeepEqual(gp, wp) || !reflect.DeepEqual(gk, wk) {
				t.Fatalf("%s: cut differs from the old code\n got %v\nwant %v", name, gk, wk)
			}
			if g, w := a.Unit([]diffcore.Hunk{h}, false), revOracleUnit(a, []diffcore.Hunk{h}, false); !reflect.DeepEqual(g, w) {
				t.Fatalf("%s: Unit of a hunk differs from the old code\n got %+v\nwant %+v", name, g, w)
			}
		}
	}
	// One unit over every hunk, twice over (keys repeated across hunks).
	for _, hs := range [][]diffcore.Hunk{all, append(slices.Clone(all), all...)} {
		for _, test := range []bool{false, true} {
			if g, w := a.Unit(hs, test), revOracleUnit(a, hs, test); !reflect.DeepEqual(g, w) {
				t.Fatalf("%s: Unit of all hunks differs from the old code\n got %+v\nwant %+v", name, g, w)
			}
		}
	}
}

func TestSets2MatchOldCodeRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	pick := func(n int) []string {
		var out []string
		for range n {
			out = append(out, sets2Decls[r.IntN(len(sets2Decls))])
		}
		return out
	}
	for trial := range 400 {
		o := pick(1 + r.IntN(30))
		n := slices.Clone(o)
		switch r.IntN(5) {
		case 0: // rotate: the first to the end
			n = append(n[1:], n[0])
		case 1: // reverse
			slices.Reverse(n)
		case 2: // repeats at the start and the end
			d := sets2Decls[r.IntN(len(sets2Decls))]
			n = append(append([]string{d, d}, n...), d, d)
		case 3: // rename: every func A becomes func B
			for i := range n {
				n[i] = strings.ReplaceAll(n[i], "A()", "B()")
			}
		default:
			for range 1 + r.IntN(5) {
				i := r.IntN(len(n) + 1)
				n = slices.Insert(n, i, sets2Decls[r.IntN(len(sets2Decls))])
				if len(n) > 1 {
					j := r.IntN(len(n))
					n = slices.Delete(n, j, j+1)
				}
			}
		}
		osrc, nsrc := sets2File(o), sets2File(n)
		if osrc == nsrc {
			continue
		}
		sets2Check(t, fmt.Sprintf("trial %d", trial), fileChange(t, "p/x.go", osrc, nsrc))
	}
}

// TestSets2BigRotationAndRename: one hunk over hundreds of declarations,
// rotated (kept whole) and renamed (cut into pieces), both against the
// old code.
func TestSets2BigRotationAndRename(t *testing.T) {
	gen := func(n int, name string, rot bool) string {
		var ds []string
		for i := range n {
			ds = append(ds, fmt.Sprintf("func %s%d() int { return %d }", name, i, i))
			if i%7 == 0 {
				ds = append(ds, fmt.Sprintf("func (T%d) %s%d() {}", i%3, name, i))
			}
		}
		if rot {
			ds = append(ds[1:], ds[0])
		}
		return sets2File(ds)
	}
	base := gen(200, "F", false)
	for _, c := range []struct{ name, new string }{
		{"rotated", gen(200, "F", true)}, {"renamed", gen(200, "G", false)}, {"renamed non-ASCII", gen(200, "Ü", false)},
	} {
		f := fileChange(t, "p/x.go", base, c.new)
		sets2Check(t, c.name, f)
		// And Split as a whole: the pieces still give the file back.
		checkSplit(t, f)
	}
	_ = bytetext.LineRange{}
}
