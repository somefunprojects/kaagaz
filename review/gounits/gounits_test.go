package gounits

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

// fileChange builds the change of one file the way the loader does: a
// line diff, one KindHunk change per hunk.
func fileChange(t testing.TB, path, old, new string) *changeset.FileChange {
	t.Helper()
	f := &changeset.FileChange{Content: changeset.Text, Status: changeset.Modified, OldPath: path, NewPath: path,
		Old: changeset.Entry{Mode: changeset.ModeFile, Data: []byte(old)}, New: changeset.Entry{Mode: changeset.ModeFile, Data: []byte(new)}}
	switch {
	case old == "":
		f.Status, f.OldPath, f.Old = changeset.Added, "", changeset.Entry{}
		f.Changes = []changeset.Change{{Kind: changeset.KindAdd, Path: path, NewMode: changeset.ModeFile, Content: changeset.Text}}
	case new == "":
		f.Status, f.NewPath, f.New = changeset.Deleted, "", changeset.Entry{}
		f.Changes = []changeset.Change{{Kind: changeset.KindDelete, Path: path, OldMode: changeset.ModeFile, Content: changeset.Text}}
	}
	r, err := diffcore.Diff(context.Background(), bytetext.New([]byte(old)), bytetext.New([]byte(new)), diffcore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range r.Hunks {
		f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindHunk, Path: path, Hunks: []diffcore.Hunk{h}})
	}
	return f
}

// checkSplit holds the split's promise: the pieces apply to the old bytes
// to give the new ones, joined they are the original hunks, every piece
// lies in one declaration on each side, and the units partition the
// changes.
func checkSplit(t *testing.T, f *changeset.FileChange) *changeset.FileChange {
	t.Helper()
	nf := splitFile(f)
	var orig, pieces []diffcore.Hunk
	for _, c := range f.Changes {
		orig = append(orig, c.Hunks...)
	}
	for _, c := range nf.Changes {
		pieces = append(pieces, c.Hunks...)
	}
	got, err := diffcore.Apply(f.Old.Data, pieces)
	if err != nil || !bytes.Equal(got, f.New.Data) {
		t.Fatalf("the pieces do not give the new side: %v", err)
	}
	if err := diffcore.Verify(bytetext.New(f.Old.Data), bytetext.New(f.New.Data), diffcore.Result{Hunks: changeset.Coalesce(pieces)}); err != nil {
		t.Fatalf("joined pieces are not a valid diff: %v", err)
	}
	if j := changeset.Coalesce(pieces); len(j) != len(orig) {
		t.Fatalf("%d pieces join into %d hunks, want %d", len(pieces), len(j), len(orig))
	}
	if nf != f {
		a := Analyze(nf)
		for _, p := range pieces {
			for _, s := range []struct {
				side *Side
				r    bytetext.LineRange
			}{{a.Old, p.Base}, {a.New, p.Target}} {
				if s.side != nil && len(s.side.segs(s.r)) > 1 {
					t.Errorf("piece %v/%v crosses a declaration boundary", p.Base, p.Target)
				}
			}
		}
		seen := make([]int, len(nf.Changes))
		for _, u := range nf.Units {
			for _, i := range u {
				seen[i]++
			}
		}
		for i, n := range seen {
			if n != 1 {
				t.Errorf("change %d is in %d units", i, n)
			}
		}
	}
	return nf
}

const twoFuncs = `package p

// A does a.
func A() int {
	return 1
}

// B does b.
func B() int {
	return 2
}
`

func TestSplitAtDeclarationBoundary(t *testing.T) {
	// One hunk: the end of A and the start of B change together.
	old := "package p\n\nfunc A() int { return 1 }\nfunc B() int { return 2 }\n"
	new := "package p\n\nfunc A() int { return 10 }\nfunc B() int64 { return 2 }\n"
	f := fileChange(t, "p.go", old, new)
	if n := len(f.Changes); n != 1 {
		t.Fatalf("premise: %d hunks", n)
	}
	nf := checkSplit(t, f)
	if len(nf.Changes) != 2 || len(nf.Units) != 2 {
		t.Fatalf("got %d changes in %d units, want 2 and 2", len(nf.Changes), len(nf.Units))
	}
	a := Analyze(nf)
	u0 := a.Unit(nf.Changes[0].Hunks, false)
	u1 := a.Unit(nf.Changes[1].Hunks, false)
	if !slices.Equal(u0.Decls, []string{"func A"}) || !slices.Equal(u1.Decls, []string{"func B"}) {
		t.Fatalf("decls %v %v", u0.Decls, u1.Decls)
	}
	if !hasSig(u1, SigAPI) || hasSig(u0, SigAPI) {
		t.Errorf("signature change of B not seen, or A blamed: %v / %v", u0.Signals, u1.Signals)
	}
}

func TestHunksOfOneDeclarationAreOneUnit(t *testing.T) {
	old := "package p\n\nfunc A() {\n\ta()\n\tb()\n\tc()\n\td()\n\te()\n\tf()\n\tg()\n}\n"
	new := strings.Replace(strings.Replace(old, "a()", "a2()", 1), "g()", "g2()", 1)
	nf := checkSplit(t, fileChange(t, "p.go", old, new))
	if len(nf.Changes) != 2 || len(nf.Units) != 1 {
		t.Fatalf("%d changes in %d units, want 2 in 1", len(nf.Changes), len(nf.Units))
	}
}

func TestFilesThatDoNotParseStayHunks(t *testing.T) {
	f := fileChange(t, "p.go", twoFuncs, strings.Replace(twoFuncs, "return 2", "return 2 +", 1))
	if nf := splitFile(f); nf != f {
		t.Fatal("a file that does not parse was split")
	}
	a := Analyze(f)
	if a.Problem == "" || !a.NewProblem {
		t.Fatalf("no visible reason: %+v", a)
	}
}

func hasSig(u Unit, name string) bool {
	return slices.ContainsFunc(u.Signals, func(s Signal) bool { return s.Signal == name })
}

func unitOf(t *testing.T, old, new string, test bool) Unit {
	t.Helper()
	f := fileChange(t, "p.go", old, new)
	nf := checkSplit(t, f)
	var hs []diffcore.Hunk
	for _, c := range nf.Changes {
		hs = append(hs, c.Hunks...)
	}
	return Analyze(nf).Unit(hs, test)
}

func TestSignals(t *testing.T) {
	base := "package p\n\nimport \"errors\"\n\n// F is f.\nfunc F(x int) error {\n\tif x > 0 {\n\t\treturn errors.New(\"x\")\n\t}\n\terr := g()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n\nfunc g() error { return nil }\n\ntype T struct{ A int }\n"
	cases := []struct {
		name, new string
		want      []string
		not       []string
	}{
		{"exported signature", strings.Replace(base, "func F(x int) error", "func F(x int, y int) error", 1), []string{SigAPI}, []string{SigErrRemoved}},
		{"unexported signature", strings.Replace(base, "func g() error", "func g(int) error", 1), []string{SigUnexported}, []string{SigAPI}},
		{"err check removed", strings.Replace(base, "\tif err != nil {\n\t\treturn err\n\t}\n", "\t_ = err\n", 1), []string{SigErrRemoved, SigControl}, []string{SigAPI}},
		{"err check added", strings.Replace(base, "\treturn nil\n}\n\nfunc g", "\tif err == nil {\n\t\treturn nil\n\t}\n\treturn nil\n}\n\nfunc g", 1), []string{SigErrAdded, SigControl}, []string{SigErrRemoved}},
		{"exported type", strings.Replace(base, "struct{ A int }", "struct{ A, B int }", 1), []string{SigAPI}, nil},
		{"new exported", base + "\nfunc H() {}\n", []string{SigNewExported}, nil},
		{"removed", strings.Replace(base, "\nfunc g() error { return nil }\n", "", 1), []string{SigRemoved}, []string{SigAPI}},
		{"removed exported", strings.Replace(base, "\ntype T struct{ A int }\n", "", 1), []string{SigRemoved, SigAPI}, nil},
		{"concurrency", strings.Replace(base, "\terr := g()\n", "\terr := g()\n\tgo g()\n", 1), []string{SigConcurrency}, nil},
		{"panic", strings.Replace(base, "\treturn nil\n}\n\nfunc g", "\tpanic(1)\n}\n\nfunc g", 1), []string{SigPanic, SigControl}, nil},
		{"format only", strings.Replace(base, "if x > 0 {", "if x>0 {", 1), nil, []string{SigAPI, SigControl}},
		{"comments only", strings.Replace(base, "// F is f.", "// F is f, really.", 1), nil, nil},
		{"string literal is not format", strings.Replace(base, `errors.New("x")`, `errors.New("x ")`, 1), nil, nil},
	}
	for _, c := range cases {
		u := unitOf(t, base, c.new, false)
		for _, w := range c.want {
			if !hasSig(u, w) {
				t.Errorf("%s: no %q in %+v", c.name, w, u.Signals)
			}
		}
		for _, w := range c.not {
			if hasSig(u, w) {
				t.Errorf("%s: unexpected %q in %+v", c.name, w, u.Signals)
			}
		}
	}
	test := "package p\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {\n\tif f() != 1 {\n\t\tt.Errorf(\"bad\")\n\t}\n\tt.Log(1)\n}\n"
	u := unitOf(t, test, strings.Replace(test, "t.Errorf(\"bad\")", "t.Log(\"bad\")", 1), true)
	if !hasSig(u, SigTestWeakened) {
		t.Errorf("assertion removed not seen: %+v", u.Signals)
	}
}

func TestIsGenerated(t *testing.T) {
	for src, want := range map[string]bool{
		"// Code generated by stringer; DO NOT EDIT.\n\npackage p\n":  true,
		"// Code generated by x. DO NOT EDIT.\r\npackage p\n":         true,
		"package p\n// Code generated by x. DO NOT EDIT.\n":           true,
		"// Code generated by x. DO NOT EDIT. really\npackage p\n":    false,
		"//Code generated by x. DO NOT EDIT.\npackage p\n":            false,
		"package p // Code generated by x. DO NOT EDIT.\n":            false,
		"// code generated by x. DO NOT EDIT.\npackage p\n":           false,
		"/* Code generated by x. DO NOT EDIT. */\npackage p\n":        false,
		"// Code generated DO NOT EDIT.\npackage p\n":                 false,
		"// Code generated  DO NOT EDIT.\npackage p\n":                true,
		"x\n// Code generated by protoc-gen-go. DO NOT EDIT.\n":       true,
		"// Code generated by protoc-gen-go. DO NOT EDIT.":            true,
		"package p\n\nvar s = `\n// Code generated a DO NOT EDIT.\n`": true, // promote-only: wider than Go's rule
	} {
		if got := IsGenerated([]byte(src)); got != want {
			t.Errorf("IsGenerated(%q) = %v", src, got)
		}
	}
}

// TestSplitProperty splits random edits of random Go files and holds the
// split's promise each time.
func TestSplitProperty(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	decls := []string{
		"// %s is a function.\nfunc %s(x int) int {\n\tif x > 0 {\n\t\treturn x\n\t}\n\treturn -x\n}\n",
		"type %s%s struct {\n\tA int\n\tB string\n}\n",
		"var %s%s = 1\n",
		"const (\n\t%s%s = iota\n\tOther%[2]s\n)\n",
		"func (t *T) %s%s() error {\n\terr := do()\n\tif err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n",
	}
	gen := func(n int, seed int) []string {
		var out []string
		for i := range n {
			d := decls[(i+seed)%len(decls)]
			name := fmt.Sprintf("N%d", i)
			out = append(out, fmt.Sprintf(d, name, name))
		}
		return out
	}
	join := func(ds []string) string { return "package p\n\n" + strings.Join(ds, "\n") }
	split := 0
	for iter := range 300 {
		ds := gen(3+r.IntN(6), iter)
		old := join(ds)
		nd := slices.Clone(ds)
		for range 1 + r.IntN(4) {
			i := r.IntN(len(nd))
			switch r.IntN(5) {
			case 0:
				nd = slices.Delete(nd, i, i+1)
			case 1:
				nd = slices.Insert(nd, i, fmt.Sprintf("func New%d() {}\n", r.IntN(1000)))
			case 2:
				nd[i] = strings.Replace(nd[i], "\n", "\n\t// note\n", 2)
			case 3:
				nd[i] = strings.ReplaceAll(nd[i], "int", "int64")
			case 4:
				if i+1 < len(nd) {
					nd[i], nd[i+1] = nd[i+1], nd[i]
				}
			}
			if len(nd) == 0 {
				nd = []string{"var Z = 0\n"}
			}
		}
		new := join(nd)
		if old == new {
			continue
		}
		f := fileChange(t, "p.go", old, new)
		if Analyze(f).Problem != "" {
			continue // an edit made it not parse
		}
		if nf := checkSplit(t, f); len(nf.Changes) > len(f.Changes) {
			split++
		}
	}
	if split < 20 {
		t.Errorf("only %d of 300 edits crossed a declaration boundary: the test does not exercise the split", split)
	}
	t.Logf("%d edits were split", split)
}
