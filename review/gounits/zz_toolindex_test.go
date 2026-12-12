package gounits

// The per-side index (toolcomments.go, sideIndex) must change nothing a
// unit says: Unit's signals and declarations, and the tool comments of any
// set of keys, equal what the code before the index gave. The oracle below
// is that code, kept verbatim (it re-reads the whole side per call).

import (
	"bytes"
	"fmt"
	"go/token"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// oracleToolComments is Side.toolComments before the index.
func oracleToolComments(s *Side, keys []string) []toolComment {
	type tok struct {
		off, end int
		t        token.Token
		lit      string
	}
	var all []tok
	eachToken(s.Src, true, func(off int, t token.Token, lit string) {
		if t == token.SEMICOLON && lit == "\n" {
			return
		}
		end := off + len(lit)
		if lit == "" {
			end = off + len(t.String())
		}
		all = append(all, tok{off, min(end, len(s.Src)), t, lit})
	})
	breaks := func(from, to int) int {
		if from > to {
			return 0
		}
		return min(2, bytes.Count(s.Src[from:to], []byte("\n")))
	}
	next := func(i int) int {
		for i++; i < len(all) && all[i].t == token.COMMENT; i++ {
		}
		return i
	}
	isC := func(i int) bool { return i < len(all) && all[i].t == token.STRING && all[i].lit == `"C"` }
	var out []toolComment
	for i, c := range all {
		if c.t != token.COMMENT {
			continue
		}
		if d := s.lineDecl[lineOf(s.Text, c.off)]; !slices.Contains(keys, s.Decls[d].Key) {
			continue
		}
		j := next(i)
		preamble := j < len(all) && (all[j].t == token.IMPORT && isC(j+1) || isC(j))
		if !preamble && !IsToolComment(c.lit) {
			continue
		}
		prevEnd, nextOff := 0, len(s.Src)
		if i > 0 {
			prevEnd = all[i-1].end
		}
		if i+1 < len(all) {
			nextOff = all[i+1].off
		}
		out = append(out, toolComment{strings.TrimSuffix(c.lit, "\r"), breaks(prevEnd, c.off), breaks(c.end, nextOff)})
	}
	return out
}

// oracleToolCommentChange is Analysis.toolCommentChange before the index.
func oracleToolCommentChange(a *Analysis, keys []string) string {
	var o, n []toolComment
	if a.Old != nil {
		o = oracleToolComments(a.Old, keys)
	}
	if a.New != nil {
		n = oracleToolComments(a.New, keys)
	}
	if slices.Equal(o, n) {
		return ""
	}
	for i := 0; i < max(len(o), len(n)); i++ {
		switch {
		case i >= len(o):
			return "added " + firstLine(n[i].text)
		case i >= len(n):
			return "removed " + firstLine(o[i].text)
		case o[i].text != n[i].text:
			return firstLine(o[i].text) + " → " + firstLine(n[i].text)
		case o[i] != n[i]:
			return fmt.Sprintf("%s moved (line breaks around it %d,%d → %d,%d)", firstLine(o[i].text), o[i].before, o[i].after, n[i].before, n[i].after)
		}
	}
	return ""
}

// oraclePairRepeated is pairRepeated before the queue by text.
func oraclePairRepeated(old, new *Side) {
	base := func(k string) string { b, _, _ := strings.Cut(k, "#"); return b }
	type group struct{ o, n []int }
	groups := map[string]*group{}
	var order []string
	for i, d := range old.Decls {
		b := base(d.Key)
		if groups[b] == nil {
			groups[b] = &group{}
			order = append(order, b)
		}
		groups[b].o = append(groups[b].o, i)
	}
	for i, d := range new.Decls {
		b := base(d.Key)
		if groups[b] == nil {
			groups[b] = &group{}
			order = append(order, b)
		}
		groups[b].n = append(groups[b].n, i)
	}
	text := func(s *Side, i int, comments bool) string {
		r := s.Decls[i].Region
		return tokens(s.Src[s.Text.LineStart(r.Start):s.Text.LineStart(r.End)], comments)
	}
	for _, b := range order {
		g := groups[b]
		if len(g.o) < 2 && len(g.n) < 2 {
			continue
		}
		pairOf := make(map[int]int)
		used := map[int]bool{}
		for _, comments := range []bool{true, false} {
			for _, oi := range g.o {
				if used[oi] {
					continue
				}
				ot := text(old, oi, comments)
				for _, ni := range g.n {
					if _, done := pairOf[ni]; !done && text(new, ni, comments) == ot {
						pairOf[ni], used[oi] = oi, true
						break
					}
				}
			}
		}
		var lo, ln []int
		for _, oi := range g.o {
			if !used[oi] {
				lo = append(lo, oi)
			}
		}
		for _, ni := range g.n {
			if _, done := pairOf[ni]; !done {
				ln = append(ln, ni)
			}
		}
		for k := 0; k < len(lo) && k < len(ln); k++ {
			pairOf[ln[k]] = lo[k]
		}
		extra := 0
		for _, ni := range g.n {
			if oi, ok := pairOf[ni]; ok {
				new.Decls[ni].Key = old.Decls[oi].Key
			} else {
				extra++
				new.Decls[ni].Key = fmt.Sprintf("%s#new%d", b, extra)
			}
		}
	}
}

func declKeys(s *Side) []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, d := range s.Decls {
		out = append(out, d.Key)
	}
	return out
}

// checkAgainstOracle checks one file change: the keys pairRepeated gives,
// every unit's Unit from one shared Analysis against a fresh Analysis per
// unit and against the oracle's tool comments, and the tool comments of
// single keys, random sets of keys and all keys.
func checkAgainstOracle(t *testing.T, name string, f *changeset.FileChange, r *rand.Rand) (units, toolSigs int) {
	t.Helper()
	nf := splitFile(f)
	a := Analyze(nf)
	if a == nil || a.Problem != "" {
		if a != nil {
			for _, c := range nf.Changes {
				if u := a.Unit(c.Hunks, false); !reflect.DeepEqual(u, Unit{}) {
					t.Errorf("%s: a file that does not parse gave a unit %+v", name, u)
				}
			}
		}
		return 0, 0
	}
	if a.Old != nil && a.New != nil {
		o, err1 := parse(nf.Old.Data)
		n, err2 := parse(nf.New.Data)
		if err1 != nil || err2 != nil {
			t.Fatalf("%s: reparse: %v %v", name, err1, err2)
		}
		oraclePairRepeated(o, n)
		if got, want := declKeys(a.New), declKeys(n); !slices.Equal(got, want) {
			t.Errorf("%s: pairRepeated keys\n got %q\nwant %q", name, got, want)
		}
	}
	if a.Old != nil && a.Old.idx != nil || a.New != nil && a.New.idx != nil {
		t.Errorf("%s: the index was built before any unit was studied", name)
	}
	test := strings.HasSuffix(nf.Path(), "_test.go")
	for _, idxs := range nf.Units {
		var hunks []diffcore.Hunk
		for _, i := range idxs {
			if nf.Changes[i].Kind == changeset.KindHunk {
				hunks = append(hunks, nf.Changes[i].Hunks...)
			}
		}
		u := a.Unit(hunks, test)
		fresh := Analyze(nf).Unit(hunks, test)
		if !reflect.DeepEqual(u, fresh) {
			t.Errorf("%s: a unit of a shared Analysis differs from a fresh one\n got %+v\nwant %+v", name, u, fresh)
		}
		want := oracleToolCommentChange(a, u.Decls)
		got := ""
		for _, s := range u.Signals {
			if s.Signal == SigToolComment {
				got = s.Evidence
			}
		}
		if got != want {
			t.Errorf("%s: unit %q tool comment %q, oracle %q", name, u.Decls, got, want)
		}
		units++
		if want != "" {
			toolSigs++
		}
	}
	all := append(declKeys(a.Old), declKeys(a.New)...)
	all = append(all, "no such key")
	sets := [][]string{all}
	for _, k := range all {
		sets = append(sets, []string{k})
	}
	for range 20 {
		var s []string
		for _, k := range all {
			if r.IntN(3) == 0 {
				s = append(s, k)
			}
		}
		if r.IntN(4) == 0 && len(s) > 0 {
			s = append(s, s[0]) // a key twice
		}
		sets = append(sets, s)
	}
	for _, keys := range sets {
		for _, side := range []*Side{a.Old, a.New} {
			if side == nil {
				continue
			}
			if got, want := side.toolComments(keys), oracleToolComments(side, keys); !slices.Equal(got, want) {
				t.Errorf("%s: toolComments(%q)\n got %+v\nwant %+v", name, keys, got, want)
			}
		}
		if got, want := a.toolCommentChange(keys), oracleToolCommentChange(a, keys); got != want {
			t.Errorf("%s: toolCommentChange(%q) = %q, oracle %q", name, keys, got, want)
		}
	}
	return units, toolSigs
}

var indexToolLines = []string{
	"//go:generate stringer -type=X", "//go:build linux", "// +build linux", "//nolint:errcheck", "//nolint",
	"//export F", "//lint:ignore SA1 x", "// #nosec G104", "/*line x.go:1*/", "//line x.go:3",
	"//go:noinline", "//go:linkname f runtime.f", "//go:embed x.txt", "//sys read(fd int) (n int)",
	"// Code generated by x. DO NOT EDIT.", "// just a comment", "// ünïcödé //nolint",
}

// indexCases are hand-made changes of tool comments: inside one unit and
// outside the next, one side only, file start and end, cgo preambles,
// CRLF, no newline at end, non-ASCII, generated, unparseable, empty.
func indexCases() [][2]string {
	two := "package p\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n"
	cases := [][2]string{
		{two, "package p\n\n//go:generate x\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 3\n}\n"},
		{"package p\n\n//go:generate x\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n", "package p\n\nfunc A() int {\n\treturn 1\n}\n\n//go:generate x\nfunc B() int {\n\treturn 2\n}\n"},
		{two, "//go:build linux\n\n" + two},
		{"//go:build linux\n\n" + two, "//go:build linux\n" + two},
		{two, two + "\n//go:generate tail"},
		{two + "//nolint\n", two},
		{"package p\n\n/*\n#include <stdio.h>\n*/\nimport \"C\"\n\nfunc A() {}\n", "package p\n\n/*\n#include <stdlib.h>\n*/\nimport \"C\"\n\nfunc A() {}\n"},
		{"package p\n\n// #include <stdio.h>\nimport \"C\"\n\nfunc A() {}\n", "package p\n\n// #include <stdio.h>\n\nimport \"C\"\n\nfunc A() {}\n"},
		{"package p\n\nimport (\n\t// #cgo LDFLAGS: -lm\n\t\"C\"\n\t\"fmt\"\n)\n\nvar _ = fmt.Sprint\n", "package p\n\nimport (\n\t// #cgo LDFLAGS: -lz\n\t\"C\"\n\t\"fmt\"\n)\n\nvar _ = fmt.Sprint\n"},
		{"package p\n\n//export A\nfunc A() {}\n\nfunc B() {}\n", "package p\n\nfunc A() {}\n\n//export B\nfunc B() {}\n"},
		{"package p\n\nfunc A() {\n\tx := 1 //nolint:ineffassign\n\t_ = x\n}\n", "package p\n\nfunc A() {\n\tx := 2 //nolint:ineffassign\n\t_ = x\n}\n"},
		{"package p\n\nfunc Ünï() int { return 1 } // ünï\n\n//nolint\nfunc Ä() {}\n", "package p\n\n// ünï //nolint\nfunc Ünï() int { return 2 }\n\nfunc Ä() {}\n"},
		{"// Code generated by x. DO NOT EDIT.\n\n" + two, "// Code generated by y. DO NOT EDIT.\n\n" + two},
		{two, "package p\n\nfunc A( {\n//go:generate x\n"},
		{"", "//go:build linux\n\npackage p\n"},
		{"//go:build linux\n\npackage p\n", ""},
		{"package p\n", "package p\n//nolint\n"},
		{"package p\n\nvar _ = f(1) //nolint\nvar _ = f(2)\nvar _ = f(3) //go:x\n", "package p\n\nvar _ = f(2)\nvar _ = f(3) //go:y\nvar _ = f(1) //nolint\n"},
		{"package p\n\nfunc init() {} //nolint\nfunc init() { a() }\n", "package p\n\nfunc init() { a() } //nolint\nfunc init() {}\nfunc init() {} //go:x\n"},
	}
	// A run of comments before import "C": every one of them is the
	// preamble (the next-token lookup of a long run).
	var run strings.Builder
	for i := range 300 {
		fmt.Fprintf(&run, "// #define X%d %d\n", i, i)
	}
	cases = append(cases, [2]string{"package p\n\n" + run.String() + "import \"C\"\n\nfunc A() {}\n", "package p\n\n" + run.String() + "// #define Y 1\nimport \"C\"\n\nfunc A() {}\n"})
	var out [][2]string
	for _, c := range cases {
		out = append(out, c)
		crlf := [2]string{strings.ReplaceAll(c[0], "\n", "\r\n"), strings.ReplaceAll(c[1], "\n", "\r\n")}
		out = append(out, crlf, [2]string{c[0], crlf[1]}, [2]string{strings.TrimRight(c[0], "\n"), strings.TrimRight(c[1], "\n")})
	}
	return out
}

func TestIndexMatchesOracleHandMade(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	units, sigs := 0, 0
	for i, c := range indexCases() {
		if c[0] == c[1] {
			continue
		}
		path := "p/x.go"
		if i%5 == 4 {
			path = "p/x_test.go"
		}
		u, s := checkAgainstOracle(t, fmt.Sprintf("case %d", i), fileChange(t, path, c[0], c[1]), r)
		units, sigs = units+u, sigs+s
	}
	if sigs < 20 {
		t.Errorf("only %d of %d units carry a tool-comment signal: the cases do not test it", sigs, units)
	}
}

// TestIndexNamesWhatTheOldCodeNamed holds some cases by hand too, so the
// oracle is not the only witness.
func TestIndexNamesWhatTheOldCodeNamed(t *testing.T) {
	two := "package p\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n"
	f := splitFile(fileChange(t, "p/x.go", two, "package p\n\n//go:generate x\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 3\n}\n"))
	a := Analyze(f)
	got := map[string]bool{}
	for _, idxs := range f.Units {
		var hs []diffcore.Hunk
		for _, i := range idxs {
			hs = append(hs, f.Changes[i].Hunks...)
		}
		u := a.Unit(hs, false)
		got[strings.Join(u.Decls, ",")] = hasSig(u, SigToolComment)
	}
	if !got["func A"] || got["func B"] {
		t.Errorf("tool comment signal by unit: %v, want func A only", got)
	}
}

// indexMutate changes random lines of src, often with a tool comment.
func indexMutate(src []byte, r *rand.Rand) []byte {
	lines := strings.SplitAfter(string(src), "\n")
	n := 1 + r.IntN(1+len(lines)/20)
	for range n {
		if len(lines) == 0 {
			break
		}
		i := r.IntN(len(lines))
		switch r.IntN(7) {
		case 0:
			lines = slices.Delete(lines, i, i+1)
		case 1, 2:
			lines = slices.Insert(lines, i, indexToolLines[r.IntN(len(indexToolLines))]+"\n")
		case 3:
			lines[i] = strings.TrimRight(lines[i], "\n") + " " + indexToolLines[r.IntN(len(indexToolLines))] + "\n"
		case 4:
			lines = slices.Insert(lines, i, "\n")
		case 5:
			if strings.HasPrefix(lines[i], "func ") {
				lines = slices.Insert(lines, i, "func init() {}\n\nvar _ = 1\n\n")
			}
		case 6:
			lines[i] = strings.Replace(lines[i], "return", "return /* x */", 1)
		}
	}
	out := strings.Join(lines, "")
	if r.IntN(10) == 0 {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return []byte(out)
}

// TestIndexMatchesOracleRealFiles: this repository's own review/ and ui/
// Go files with random lines changed.
func TestIndexMatchesOracleRealFiles(t *testing.T) {
	var paths []string
	for _, d := range []string{"../../review", "../../ui"} {
		filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() && strings.HasSuffix(p, ".go") {
				paths = append(paths, p)
			}
			return nil
		})
	}
	slices.Sort(paths)
	if len(paths) < 50 {
		t.Fatalf("only %d files found", len(paths))
	}
	r := rand.New(rand.NewPCG(3, 4))
	step := 1
	if testing.Short() {
		step = 3
	}
	units, sigs := 0, 0
	for i := 0; i < len(paths); i += step {
		src, err := os.ReadFile(paths[i])
		if err != nil {
			t.Fatal(err)
		}
		u, s := checkAgainstOracle(t, paths[i], fileChange(t, paths[i], string(src), string(indexMutate(src, r))), r)
		units, sigs = units+u, sigs+s
	}
	t.Logf("%d files, %d units, %d with a tool-comment signal", (len(paths)+step-1)/step, units, sigs)
	if units < 300 || sigs < 50 {
		t.Errorf("%d units, %d tool-comment signals: too few to test the index", units, sigs)
	}
}

// TestPairRepeatedMatchesOracle: random files of repeated keys (func init,
// var _, import blocks) with equal, comment-only and other changes.
func TestPairRepeatedMatchesOracle(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	decls := []string{"func init() { a() }", "func init() { b() }", "func init() { a() } // c", "var _ = f(1)", "var _ = f(2)", "var _ = f(1) // c", "var _ = f(/* c */ 1)", "import \"fmt\"", "import \"os\"", "func init() {}"}
	gen := func(n int) []string {
		var out []string
		for range n {
			out = append(out, decls[r.IntN(len(decls))])
		}
		return out
	}
	for trial := range 300 {
		o := gen(1 + r.IntN(12))
		n := slices.Clone(o)
		for range 1 + r.IntN(4) {
			switch r.IntN(3) {
			case 0:
				if len(n) > 0 {
					i := r.IntN(len(n))
					n = slices.Delete(n, i, i+1)
				}
			case 1:
				n = slices.Insert(n, r.IntN(len(n)+1), decls[r.IntN(len(decls))])
			case 2:
				r.Shuffle(len(n), func(i, j int) { n[i], n[j] = n[j], n[i] })
			}
		}
		file := func(ds []string) string {
			var imports, rest []string
			for _, d := range ds {
				if strings.HasPrefix(d, "import") {
					imports = append(imports, d)
				} else {
					rest = append(rest, d)
				}
			}
			return "package p\n\n" + strings.Join(imports, "\n") + "\n\n" + strings.Join(rest, "\n\n") + "\n"
		}
		osrc, nsrc := file(o), file(n)
		if osrc == nsrc {
			continue
		}
		checkAgainstOracle(t, fmt.Sprintf("trial %d", trial), fileChange(t, "p/x.go", osrc, nsrc), r)
	}
}

// TestIndexLifetime: the index begins with the first unit studied, belongs
// to its Analysis only (two files of equal text, a file changed between
// two builds), and is safe to build from several goroutines at once.
func TestIndexLifetime(t *testing.T) {
	old := "package p\n\nfunc A() int {\n\treturn 1\n}\n"
	tool := "package p\n\n//go:generate x\nfunc A() int {\n\treturn 2\n}\n"
	plain := "package p\n\nfunc A() int {\n\treturn 2\n}\n"
	unit := func(a *Analysis, f *changeset.FileChange) Unit {
		var hs []diffcore.Hunk
		for _, c := range f.Changes {
			hs = append(hs, c.Hunks...)
		}
		return a.Unit(hs, false)
	}
	f1 := splitFile(fileChange(t, "p/x.go", old, tool))
	a1, b1 := Analyze(f1), Analyze(f1)
	if a1.New.idx != nil {
		t.Fatal("index built by Analyze, before any unit")
	}
	if !hasSig(unit(a1, f1), SigToolComment) || !hasSig(unit(b1, f1), SigToolComment) {
		t.Error("two analyses of one file: both must see the tool comment")
	}
	if a1.New.idx == nil || a1.New.idx == b1.New.idx {
		t.Error("the index is not built on first use, or is shared between analyses")
	}
	// The file changes: the next build's Analysis must not see the first.
	f2 := splitFile(fileChange(t, "p/x.go", old, plain))
	if hasSig(unit(Analyze(f2), f2), SigToolComment) {
		t.Error("a later build sees an earlier build's tool comment")
	}
	// Concurrent first use.
	a3 := Analyze(f1)
	var wg sync.WaitGroup
	res := make([]Unit, 8)
	for i := range res {
		wg.Add(1)
		go func() { defer wg.Done(); res[i] = unit(a3, f1) }()
	}
	wg.Wait()
	for _, u := range res {
		if !reflect.DeepEqual(u, res[0]) || !hasSig(u, SigToolComment) {
			t.Fatalf("concurrent units differ: %+v vs %+v", u, res[0])
		}
	}
}

// TestIndexCommentRunLinear: a run of k comments costs about k, not k²
// (the next-token lookup was walked once per comment of the run). Wall
// time, the least of five runs; quadratic gives about 4 per doubling.
func TestIndexCommentRunLinear(t *testing.T) {
	// Manager (2026-11-26): no garbage collection while timing; a collection scanning the
	// whole live parse once per call swung the ratio by ±1 at these sizes.
	if testing.Short() {
		t.Skip("wall-clock growth ratio: flakes under a loaded machine at these sizes; scripts/check full tier (manager, 2026-11-26)")
	}
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	runtime.GC()
	src := func(k int) string {
		var b strings.Builder
		b.WriteString("package p\n\n")
		for i := range k {
			fmt.Fprintf(&b, "// line %d\n", i)
		}
		b.WriteString("func A() int {\n\treturn 1\n}\n")
		return b.String()
	}
	// The two sizes are timed in turn, round after round, and each keeps
	// its best: a burst of load on the machine falls on both alike, not on
	// the big one alone (a premise change, Review 2026-12-09: the full tier
	// beside sharded packages once timed 20000 calm and 40000 loaded).
	prep := func(k int) (func() *Analysis, []diffcore.Hunk) {
		old := src(k)
		f := splitFile(fileChange(t, "p/x.go", old, strings.Replace(old, "return 1", "return 2", 1)))
		var hs []diffcore.Hunk
		for _, c := range f.Changes {
			hs = append(hs, c.Hunks...)
		}
		return func() *Analysis { return Analyze(f) }, hs
	}
	time1 := func(an func() *Analysis, hs []diffcore.Hunk) time.Duration {
		a := an()
		st := time.Now()
		a.Unit(hs, false)
		return time.Since(st)
	}
	anS, hsS := prep(20000)
	anB, hsB := prep(40000)
	small, big := time.Hour, time.Hour
	for range 7 {
		small = min(small, time1(anS, hsS))
		big = min(big, time1(anB, hsB))
	}
	r := float64(big) / float64(max(small, 1))
	t.Logf("20000 → 40000 comments: %v → %v, ratio %.2f", small, big, r)
	if r > 3 {
		t.Errorf("a run of comments costs %.2f× when it doubles: superlinear", r)
	}
}
