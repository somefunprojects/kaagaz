package gounits

// Review of the per-side index (toolcomments.go, sideIndex): attack tests.
// revOracleUnit is Analysis.Unit as it was at 2c597739 (a scan of Decls
// per key, the whole side tokenised per unit), so every field of a Unit,
// not only the tool-comment evidence, is held to the old code.

import (
	"fmt"
	"go/ast"
	"math/rand/v2"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

func revOracleUnit(a *Analysis, hunks []diffcore.Hunk, test bool) Unit {
	var u Unit
	if a == nil || a.Problem != "" {
		return u
	}
	var keys []string
	add := func(s *Side, r func(diffcore.Hunk) (int, int)) {
		if s == nil {
			return
		}
		for _, h := range hunks {
			st, en := r(h)
			for _, sg := range s.segs(bytetext.LineRange{Start: st, End: en}) {
				if !slices.Contains(keys, sg.key) {
					keys = append(keys, sg.key)
				}
			}
		}
	}
	add(a.Old, func(h diffcore.Hunk) (int, int) { return h.Base.Start, h.Base.End })
	add(a.New, func(h diffcore.Hunk) (int, int) { return h.Target.Start, h.Target.End })
	u.Decls = keys
	byKey := func(s *Side, k string) *Decl {
		if s == nil {
			return nil
		}
		for i := range s.Decls {
			if s.Decls[i].Key == k {
				return &s.Decls[i]
			}
		}
		return nil
	}
	var oldNodes, newNodes []ast.Node
	for _, k := range keys {
		od, nd := byKey(a.Old, k), byKey(a.New, k)
		for _, d := range []*Decl{od, nd} {
			if d != nil {
				for _, n := range d.Names {
					if !slices.Contains(u.Names, n) {
						u.Names = append(u.Names, n)
					}
				}
			}
		}
		if od != nil && od.node != nil {
			oldNodes = append(oldNodes, od.node)
		}
		if nd != nil && nd.node != nil {
			newNodes = append(newNodes, nd.node)
		}
		switch {
		case od != nil && nd != nil:
			if od.Sig == nd.Sig || od.Kind == "import" || od.Kind == "package" {
				break
			}
			if (od.Exported || nd.Exported) && !test {
				u.Signals = append(u.Signals, Signal{SigAPI, true, 80, k + ": its interface changed"})
			} else {
				u.Signals = append(u.Signals, Signal{SigUnexported, false, 30, k})
			}
		case od != nil && od.Kind != "import" && od.Kind != "package":
			u.Signals = append(u.Signals, Signal{SigRemoved, true, 60, k})
			if od.Exported && !test {
				u.Signals = append(u.Signals, Signal{SigAPI, true, 80, k + " removed"})
			}
		case nd != nil && nd.Exported && !test && nd.Kind != "import" && nd.Kind != "package":
			u.Signals = append(u.Signals, Signal{SigNewExported, true, 40, k})
		}
	}
	oc, nc := countNodes(oldNodes), countNodes(newNodes)
	// Error handling, as a class (ruling R36): the tokens of the error
	// paths of each declaration the unit changes, both sides (errpath.go).
	var errSig Signal
	for _, k := range keys {
		od, nd := byKey(a.Old, k), byKey(a.New, k)
		if od == nil || nd == nil || od.node == nil || nd.node == nil || od.Kind == "import" {
			continue // new or removed code: read whole, or said by SigRemoved
		}
		if sig, suspect, ev := errChange(a.Old.region(od), a.New.region(nd)); suspect {
			errSig = Signal{sig, true, 80, k + ": " + ev}
			break
		} else if sig != "" && errSig.Signal == "" {
			errSig = Signal{sig, false, 20, k + ": " + ev}
		}
	}
	if errSig.Signal != "" {
		u.Signals = append(u.Signals, errSig)
	}
	if oc.panics != nc.panics {
		u.Signals = append(u.Signals, Signal{SigPanic, false, 30, fmt.Sprintf("%d → %d calls", oc.panics, nc.panics)})
	}
	if d := diffCounts(oc.control, nc.control); d != "" {
		u.Signals = append(u.Signals, Signal{SigControl, false, 30, d})
	}
	if oc.conc != nc.conc {
		u.Signals = append(u.Signals, Signal{SigConcurrency, false, 40, fmt.Sprintf("%d → %d goroutine, channel, select or sync/atomic uses", oc.conc, nc.conc)})
	}
	if test && oc.asserts > nc.asserts {
		u.Signals = append(u.Signals, Signal{SigTestWeakened, true, 80, fmt.Sprintf("%d → %d calls of Error, Errorf, Fatal, Fatalf, Fail, FailNow on a testing.T, B, F or TB parameter", oc.asserts, nc.asserts)})
	}
	// Comments a tool is known to read, on either side (toolcomments.go): a
	// change to one is a suspicion. The list is coarse and only promotes; no
	// demotion rests on it (see below).
	if tool := oracleToolCommentChange(a, keys); tool != "" {
		u.Signals = append(u.Signals, Signal{SigToolComment, true, 70, tool})
	}
	return u
}

// revCases are inputs the builder's cases do not hold: a BOM, generic and
// same-named methods, directives with odd spacing, tool comments in a run
// between declarations, a block comment that crosses into the next
// declaration's region, two declarations on one line, parse errors at the
// start, middle and end, one side empty.
func revCases() [][2]string {
	two := "package p\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n"
	gen := "package p\n\ntype T[K comparable] struct{}\ntype U[K, V any] struct{}\ntype S struct{}\n\nfunc (T[K]) M() int { return 1 }\nfunc (*U[K, V]) M() int { return 1 }\nfunc (S) M() int { return 1 }\nfunc (s *S) N() {}\n"
	cases := [][2]string{
		{"\uFEFF" + two, "\uFEFF" + strings.Replace(two, "func A", "//go:noinline\nfunc A", 1)},
		{"\uFEFF//go:build x\n\n" + two, "//go:build x\n\n" + two},
		{gen, strings.Replace(strings.Replace(gen, "func (*U[K, V]) M() int { return 1 }", "//go:noinline\nfunc (*U[K, V]) M() int { return 2 }", 1), "func (S) M() int { return 1 }", "func (S) M() int { return 3 } //nolint", 1)},
		{gen, strings.Replace(gen, "func (T[K]) M() int { return 1 }", "func (T[K]) M(x int) int { return x }", 1)},
		{two, strings.Replace(two, "func B", "//line   b.go:10\nfunc B", 1)},
		{two, strings.Replace(two, "func B", "//go:generate\tx  y\nfunc B", 1)},
		{two, strings.Replace(two, "func B", "// go:generate x\nfunc B", 1)},
		{two, strings.Replace(two, "func B", "//go:build linux && !cgo\n// +build linux,!cgo\nfunc B", 1)},
		{two, strings.Replace(two, "\treturn 2", "\treturn /*line y.go:3:4*/ 2", 1)},
		// A run of comments between declarations, a tool comment inside it.
		{"package p\n\nfunc A() {}\n\n// one\n// two\n//nolint\n// three\nfunc B() {}\n", "package p\n\nfunc A() { a() }\n\n// one\n//nolint\n// two\n// three\nfunc B() {}\n"},
		{"package p\n\nfunc A() {}\n// x\n//go:noinline\n\n// y\nfunc B() {}\n", "package p\n\nfunc A() {}\n// x\n//go:noinline\n// y\nfunc B() {}\n"},
		// A block comment starting on A's last line and ending in B's region.
		{"package p\n\nfunc A() {} /*line a.go:1\n*/\nfunc B() {}\n", "package p\n\nfunc A() { a() } /*line a.go:2\n*/\nfunc B() { b() }\n"},
		{"package p\n\nfunc A() {}\n\n/*line a.go:1\nstill\n*/ func B() {}\n", "package p\n\nfunc A() {}\n\n/*line a.go:2\nstill\n*/ func B() {}\n"},
		// Two declarations on one line; a tool comment after both.
		{"package p\n\nfunc A() {}; func B() {} //nolint\n\nfunc C() {}\n", "package p\n\nfunc A() { a() }; func B() {} //nolint:x\n\nfunc C() {}\n"},
		{"package p\n\nvar a = 1; var b = 2 //go:x\n", "package p\n\nvar a = 1; var b = 3 //go:y\n"},
		// Parse errors at the start, middle, end, on either side.
		{two, "pakage p\n" + two[9:]},
		{two, strings.Replace(two, "return 1", "return 1 +", 1)},
		{two, two + "func ("},
		{"package p\n\nfunc A( {\n", two},
		{"", two},
		{two, ""},
		{"package p\n", "package p\n\n//go:generate x\n"},
		// cgo preambles: a tool comment and a blank line before the block,
		// several comment groups in an import block before "C".
		{"package p\n\n//go:build cgo\n\n// #include <a.h>\nimport \"C\"\n", "package p\n\n//go:build cgo\n// #include <a.h>\nimport \"C\"\n"},
		{"package p\n\nimport (\n\t\"fmt\"\n\t// a\n\n\t// #include <b.h>\n\t\"C\"\n)\n\nvar _ = fmt.Sprint\n", "package p\n\nimport (\n\t\"fmt\"\n\t// a\n\t// #include <b.h>\n\t\"C\"\n)\n\nvar _ = fmt.Sprint\n"},
		// Repeated keys whose tool comments move between the repeats.
		{"package p\n\n//go:x\nvar _ = f(1)\nvar _ = f(2)\n\nfunc init() {}\n//nolint\nfunc init() {}\n", "package p\n\nvar _ = f(1)\n//go:x\nvar _ = f(2)\n\n//nolint\nfunc init() {}\nfunc init() {}\n"},
		// Non-ASCII in names and in a directive's argument.
		{"package p\n\n//export Ünï\nfunc Ünï() {}\n", "package p\n\n//export Ünï2\nfunc Ünï() {}\n"},
	}
	var out [][2]string
	for _, c := range cases {
		crlf := [2]string{strings.ReplaceAll(c[0], "\n", "\r\n"), strings.ReplaceAll(c[1], "\n", "\r\n")}
		out = append(out, c, crlf, [2]string{strings.TrimRight(c[0], "\n"), strings.TrimRight(c[1], "\n")})
	}
	return out
}

// revUnitsOf is the hunks of every unit of nf, then of unions: two
// neighbouring units together (overlapping keys), all units, and none.
func revUnitsOf(nf *changeset.FileChange) [][]diffcore.Hunk {
	var out [][]diffcore.Hunk
	for _, idxs := range nf.Units {
		var hs []diffcore.Hunk
		for _, i := range idxs {
			if nf.Changes[i].Kind == changeset.KindHunk {
				hs = append(hs, nf.Changes[i].Hunks...)
			}
		}
		out = append(out, hs)
	}
	n := len(out)
	for i := 0; i+1 < n; i++ {
		out = append(out, append(slices.Clone(out[i+1]), out[i]...))
	}
	var all []diffcore.Hunk
	for i := n - 1; i >= 0; i-- {
		all = append(all, out[i]...)
	}
	return append(out, all, nil)
}

// revCheckUnits holds every Unit of nf, studied in order on one Analysis
// (so the index is built by the first and reused), to the old code.
func revCheckUnits(t *testing.T, name string, f *changeset.FileChange) int {
	t.Helper()
	nf := splitFile(f)
	a, ref := Analyze(nf), Analyze(nf)
	if a == nil {
		return 0
	}
	test := strings.HasSuffix(nf.Path(), "_test.go")
	n := 0
	for k, hs := range revUnitsOf(nf) {
		got, want := a.Unit(hs, test), revOracleUnit(ref, hs, test)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: unit %d differs from the old code\n got %+v\nwant %+v", name, k, got, want)
		}
		n++
	}
	return n
}

func TestRevIndexUnitEqualsOldCode(t *testing.T) {
	cases := append(revCases(), indexCases()...)
	units := 0
	for i, c := range cases {
		if c[0] == c[1] {
			continue
		}
		for _, p := range []string{"p/x.go", "p/x_test.go"} {
			units += revCheckUnits(t, fmt.Sprintf("case %d %s %q", i, p, firstLine(c[1])), fileChange(t, p, c[0], c[1]))
		}
	}
	if units < 300 {
		t.Errorf("only %d units compared", units)
	}
}

// revRandomFile is a Go file of random declarations, tool comments, plain
// comments and blank lines: material for the random edits below.
func revRandomFile(r *rand.Rand) []string {
	frags := []string{
		"func A() int { return 1 }", "func B() error { if err := f(); err != nil { return err }; return nil }",
		"func (T) M() { go f() }", "func (*T) M() { panic(1) }", "func (U[K]) M() {}", "func init() { a() }", "func init() {}",
		"var _ = f(1)", "var _ = f(2)", "var X = 1", "const c = 2", "type T struct{}", "type U[K any] struct{}",
		"//go:noinline", "//nolint:errcheck", "// +build x", "//go:generate y", "//line z.go:1", "// plain", "/* block */",
		"/*line a.go:1\n*/", "", "", "func Long() {\n\tx := 1\n\t_ = x\n\tfor { break }\n}",
	}
	n := 3 + r.IntN(15)
	out := []string{"package p", ""}
	for range n {
		out = append(out, frags[r.IntN(len(frags))])
	}
	return out
}

// TestRevIndexUnitEqualsOldCodeRandom: random files of tool comments and
// repeated keys, random edits; every unit and union of units vs the old code.
func TestRevIndexUnitEqualsOldCodeRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	trials := 1500
	if testing.Short() {
		trials = 500
	}
	units := 0
	for trial := range trials {
		o := revRandomFile(r)
		n := slices.Clone(o)
		ex := revRandomFile(r)
		for range 1 + r.IntN(4) {
			i := 2 + r.IntN(len(n)-1)
			switch r.IntN(4) {
			case 0:
				if i < len(n) {
					n = slices.Delete(n, i, i+1)
				}
			case 1:
				n = slices.Insert(n, i, ex[r.IntN(len(ex))])
			case 2:
				if i < len(n) {
					n[i] += " //nolint"
				}
			case 3:
				if i < len(n) {
					n[i] = ex[r.IntN(len(ex))]
				}
			}
		}
		os, ns := strings.Join(o, "\n")+"\n", strings.Join(n, "\n")+"\n"
		if r.IntN(5) == 0 {
			ns = strings.ReplaceAll(ns, "\n", "\r\n")
		}
		if os == ns {
			continue
		}
		units += revCheckUnits(t, fmt.Sprintf("trial %d\n--- old\n%s--- new\n%s", trial, os, ns), fileChange(t, "p/x.go", os, ns))
	}
	t.Logf("%d units compared", units)
}

// TestRevIndexConcurrentUnits: every unit of one Analysis studied at once
// from many goroutines, none first; each equals the old code. Run -race.
func TestRevIndexConcurrentUnits(t *testing.T) {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range 40 {
		fmt.Fprintf(&b, "//go:noinline\nfunc F%d() int { return %d }\n\nvar _ = f(%d)\n\n", i, i, i)
	}
	old := b.String()
	new := strings.ReplaceAll(strings.ReplaceAll(old, "return 1", "return 9"), "//go:noinline\nfunc F3(", "//nolint\nfunc F3(")
	new = strings.Replace(new, "var _ = f(7)", "var _ = g(7)", 1)
	nf := splitFile(fileChange(t, "p/x.go", old, new))
	us := revUnitsOf(nf)
	ref := Analyze(nf)
	want := make([]Unit, len(us))
	for i, hs := range us {
		want[i] = revOracleUnit(ref, hs, false)
	}
	for round := range 20 {
		a := Analyze(nf)
		got := make([]Unit, len(us))
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range us {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got[i] = a.Unit(us[i], false)
			}()
		}
		close(start)
		wg.Wait()
		for i := range us {
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Fatalf("round %d unit %d: concurrent %+v, old code %+v", round, i, got[i], want[i])
			}
		}
	}
}

// revRotated is n one-line functions; rotated moves the first to the end
// and changes every body: one hunk whose pieces cannot be paired in
// order, so Split keeps it whole and its unit holds all n keys.
func revRotated(n int, rotated bool) string {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range n {
		j, v := i, 0
		if rotated {
			j, v = (i+1)%n, 1
		}
		fmt.Fprintf(&b, "func A%d() int { return %d }\n", j, v)
	}
	return b.String()
}

// TestRevGrowthWholeUnitKeys: the unit of one file of n functions whose
// change Split keeps whole (a rotation). Unit dedups its keys and names
// with slices.Contains per key: n² comparisons. Measured: 4000 → 8000
// functions, 0.28 s → 2.4 s (×8.4).
func TestRevGrowthWholeUnitKeys(t *testing.T) {
	// Manager (2026-11-26): no garbage collection while timing; a collection scanning the
	// whole live parse once per call swung the ratio by ±1 at these sizes.
	if testing.Short() {
		t.Skip("wall-clock growth ratio: flakes under a loaded machine at these sizes; scripts/check full tier (manager, 2026-11-26)")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	prep := func(n int) func() {
		nf := splitFile(fileChange(t, "p/x.go", revRotated(n, false), revRotated(n, true)))
		if len(nf.Units) != 1 {
			t.Fatalf("%d units, want the one whole unit", len(nf.Units))
		}
		hs := revUnitsOf(nf)[0]
		a := Analyze(nf)
		a.Unit(hs, false) // the index, built once, is not what is measured
		return func() { a.Unit(hs, false) }
	}
	small, big := revPair(prep(3000), prep(6000))
	r := float64(big) / float64(max(small, 1))
	t.Logf("Unit of one whole unit, 3000 → 6000 keys: %v → %v, ratio %.2f", small, big, r)
	if r > 3 {
		t.Errorf("Unit of a unit of n keys grows %.2f× when n doubles: superlinear (keys and names deduped by a scan per key)", r)
	}
}

// revPair times small and big in turn, seven times, and keeps the least
// of each: load that comes and goes hits both alike.
func revPair(small, big func()) (time.Duration, time.Duration) {
	bs, bb := time.Hour, time.Hour
	for range 7 {
		for i, f := range []func(){small, big} {
			runtime.GC()
			st := time.Now()
			f()
			d := time.Since(st)
			if i == 0 {
				bs = min(bs, d)
			} else {
				bb = min(bb, d)
			}
		}
	}
	return bs, bb
}

// TestRevGrowthSplitRenamed: one hunk renaming n one-line functions (every
// line differs). cut asks has(ns[j:], key) per piece: n² comparisons.
// Measured: 4000 → 8000 functions, 0.29 s → 1.2 s (×4.3).
func TestRevGrowthSplitRenamed(t *testing.T) {
	// Manager (2026-11-26): no garbage collection while timing; a collection scanning the
	// whole live parse once per call swung the ratio by ±1 at these sizes.
	if testing.Short() {
		t.Skip("wall-clock growth ratio: flakes under a loaded machine at these sizes; scripts/check full tier (manager, 2026-11-26)")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	src := func(n int, p string, v int) string {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for i := range n {
			fmt.Fprintf(&b, "func %s%d() int { return %d }\n", p, i, v)
		}
		return b.String()
	}
	prep := func(n int) func() {
		f := fileChange(t, "p/x.go", src(n, "A", 0), src(n, "B", 1))
		if len(f.Changes) != 1 {
			t.Fatalf("%d hunks, want one", len(f.Changes))
		}
		a := Analyze(f)
		h := f.Changes[0].Hunks[0]
		return func() { a.cut(h) }
	}
	small, big := revPair(prep(2000), prep(4000))
	r := float64(big) / float64(max(small, 1))
	t.Logf("cut, one hunk renaming 2000 → 4000 functions: %v → %v, ratio %.2f", small, big, r)
	if r > 3 {
		t.Errorf("Split of one hunk over n declarations grows %.2f× when n doubles: superlinear (cut scans the rest of the pieces per piece)", r)
	}
}

// TestRevCommentRunAllocsMissTheBug: would an allocation count catch the
// k² next-token walk the builder's wall-clock test guards? The old code's
// allocations grow linearly with the run although its time is k²: no. So
// the wall-clock test cannot be replaced by an allocation one. This test
// holds that fact (it passes), so a reader does not try.
func TestRevCommentRunAllocsMissTheBug(t *testing.T) {
	src := func(k int) *Side {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for i := range k {
			fmt.Fprintf(&b, "// line %d\n", i)
		}
		b.WriteString("func A() int {\n\treturn 1\n}\n")
		s, err := parse([]byte(b.String()))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s1, s2 := src(2000), src(4000)
	a1 := testing.AllocsPerRun(3, func() { oracleToolComments(s1, []string{"func A"}) })
	a2 := testing.AllocsPerRun(3, func() { oracleToolComments(s2, []string{"func A"}) })
	t.Logf("old code, run of 2000 → 4000 comments: %.0f → %.0f allocations (ratio %.2f)", a1, a2, a2/a1)
	if a2/a1 > 2.3 {
		t.Errorf("the old code's allocations grow %.2f×: an allocation test would catch it after all", a2/a1)
	}
}
