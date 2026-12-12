package lookup_test

// A cold definition click by name (gopls loading) keeps the index's whole
// list and puts first the entries the clicked file's own bytes point to,
// saying how many after the Fallback's reason ("by name · gopls loading ·
// N first: imported here" / "this package"; else the Fallback as today): pkg.Name, the
// dirs of the import specs that may bind pkg under a module of the build; a
// plain name, the file's own package. Nothing else changes: one place stays
// a jump, several stay a list. Each "first" case fails on editor (no note);
// each "as today" case guards the order.

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

var nrModule = map[string]string{
	"go.mod":                          "module example.com/m\n\ngo 1.22\n\nreplace (\n\texample.com/rep => ./third/rep\n\texample.com/dup => ./third/dup // vendored too\n)\n",
	"vendor/modules.txt":              "# example.com/dup v0.0.0-00010101000000-000000000000 => ./third/dup\n## explicit\nexample.com/dup\n",
	"api/core/v1/types.go":            "package v1\n\ntype Pod struct{}\n\nfunc New() *Pod { return nil }\n",
	"api/meta/v1/meta.go":             "package v1\n\ntype ObjectMeta struct{}\n\nfunc New() int { return 0 }\n",
	"api/tagged/x_linux.go":           "package tagged\n\nfunc New() {}\n",
	"api/tagged/x_darwin.go":          "package tagged\n\nfunc New() {}\n",
	"api/tagged/gen.go":               "//go:build ignore\n\npackage main\n\nfunc New() {}\n",
	"vendor/gopkg.in/yaml.v3/y.go":    "package yaml\n\nfunc New() {}\n",
	"vendor/github.com/x/go-foo/f.go": "package foo\n\nfunc New() {}\n",
	"vendor/k8s.io/klog/v2/k.go":      "package klog\n\nfunc New() {}\n",
	"vendor/example.com/dup/d.go":     "package dup\n\nfunc New() {}\n",
	"third/rep/go.mod":                "module example.com/rep\n",
	"third/rep/r.go":                  "package rep\n\nfunc New() {}\n",
	"third/dup/go.mod":                "module example.com/dup\n",
	"third/dup/d.go":                  "package dup\n\nfunc New() {}\n",
	"tools/go.mod":                    "module example.com/m/tools\n", // a nested module outside the build
	"tools/t.go":                      "package tools\n\nfunc New() {}\n",
	"other/o.go":                      "package other\n\nfunc New() {}\n\nvar Shared = 2\n\nfunc Here() {}\n\nfunc ExtHelper() {}\n\nfunc TestHelper() {}\n",
	"pkg/own/b.go":                    "package own\n\nfunc New() {}\n\nvar Shared = 1\n\nfunc ExtHelper() {}\n\ntype T struct{ New int }\n\nfunc (T) Shared() {}\n",
	"pkg/own/b_test.go":               "package own\n\nfunc TestHelper() {}\n",
	"pkg/own/ext_test.go":             "package own_test\n\nfunc ExtHelper() {}\n\nfunc New() {}\n",
	"pkg/own/a.go": `package own

import (
	"fmt"

	corev1 "example.com/m/api/core/v1"
	metav1 "example.com/m/api/meta/v1"
	"example.com/m/api/meta/v1"
	"gopkg.in/yaml.v3"
	"github.com/x/go-foo"
	"k8s.io/klog/v2"
	"example.com/rep"
	"example.com/dup"
	"example.com/m/tools"
	"example.com/m/api/tagged"
	"example.com/m/other"
	ext "github.com/ext/lib"
	"C"
)

func use() {
	_ = corev1.New()
	_ = metav1.New()
	_ = v1.New()
	yaml.New()
	foo.New()
	klog.New()
	rep.New()
	dup.New()
	tools.New()
	tagged.New()
	other.New()
	C.New()
	ext.New()
	New()
	_ = Shared
	_ = Here
	fmt.Println("corev1.New other.New")
	// corev1.New in a comment
	_ = T{New: 1}
	TestHelper()
}

func Here() {}

func aliasLocal(corev1 T) { _ = corev1.New }

func shadowed(other T) {
	New := func() {}
	New()
	_ = other.New
	_ = other.Shared
}
`,
	"pkg/own/x_test.go": `package own_test

import "example.com/m/pkg/own"

func use() {
	own.New()
	own.TestHelper()
	ExtHelper()
	New()
}
`,
	"pkg/own/line.go": `package own

import metav1 "example.com/m/api/meta/v1"

//line other.go:1
func lined() {
/*line other.go:9:9*/ _ = metav1.New()
}
`,
	"pkg/own/twice.go": `package own

import (
	"example.com/m/api/core/v1"
	"example.com/m/api/meta/v1"
)

func twice() { _ = v1.New() }
`,
	"pkg/own/dot.go": `package own

import . "example.com/m/other"

func dotted() { New(); _ = Shared }
`,
}

var nrWork = map[string]string{
	"go.work":               "go 1.22\n\nuse (\n\t.\n\t./staging/api // the api module\n\t./staging/two\n)\n",
	"staging/two/go.mod":    "module example.com/api/two\n", // and example.com/api has a two/ too
	"staging/two/t.go":      "package two\n\nfunc Two() {}\n",
	"staging/api/two/t.go":  "package two\n\nfunc Two() {}\n",
	"go.mod":                "module example.com/w\n\ngo 1.22\n",
	"staging/api/go.mod":    "module example.com/api\n",
	"staging/api/core/t.go": "package core\n\nfunc New() {}\n",
	"tools/go.mod":          "module example.com/w/tools\n",
	"tools/t.go":            "package tools\n\nfunc New() {}\n",
	"other/o.go":            "package core\n\nfunc New() {}\n",
	"cmd/main.go": `package main

import (
	"example.com/api/core"
	"example.com/w/tools"
	"example.com/api/two"
)

func main() {
	core.New()
	tools.New()
	two.Two()
}
`,
}

func nrRepo(t *testing.T, files map[string]string) (*loadingLS, Fast) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for n, s := range files {
		p := filepath.Join(top, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	g := &loadingLS{root: top, asIs: &NotAsIs{Why: "gopls loading"}, ready: make(chan struct{})}
	return g, New(ws, g).(Fast)
}

// nrAsk clicks word inside the nth (1-based) occurrence of needle in file:
// the answer, after byName's checks.
func nrAsk(t *testing.T, g *loadingLS, fast Fast, files map[string]string, file, needle, word string, nth int) *Result {
	t.Helper()
	src, off := files[file], -1
	for i := 0; i < nth; i++ {
		j := strings.Index(src[off+1:], needle)
		if j < 0 {
			t.Fatalf("%s: no %q", file, needle)
		}
		off += 1 + j
	}
	off += strings.Index(needle, word)
	line := 1 + strings.Count(src[:off], "\n")
	col := off - strings.LastIndex(src[:off], "\n")
	res, conf, err := fast.LookupFast(context.Background(), Request{Kind: KindDef, Pos: &Pos{Path: file, Line: line, Col: col}, Name: word, Budget: 5 * time.Second})
	byName(t, g, res, conf, err, places(res))
	if res.Fallback != NoteByName && !strings.HasPrefix(res.Fallback, NoteByName+" · ") {
		t.Fatalf("word %q", res.Fallback)
	}
	return res
}

func nrPaths(res *Result) []string {
	var ps []string
	for _, h := range res.Hits {
		ps = append(ps, h.Path)
	}
	return ps
}

// nrClick is nrAsk's paths, sorted: the set, whatever the order.
func nrClick(t *testing.T, g *loadingLS, fast Fast, files map[string]string, file, needle, word string, nth int) string {
	t.Helper()
	return strings.Join(slices.Sorted(slices.Values(nrPaths(nrAsk(t, g, fast, files, file, needle, word, nth)))), " ")
}

const nrAllNew = "api/core/v1/types.go api/meta/v1/meta.go api/tagged/gen.go api/tagged/x_darwin.go api/tagged/x_linux.go other/o.go pkg/own/b.go pkg/own/b.go pkg/own/ext_test.go third/dup/d.go third/rep/r.go tools/t.go vendor/example.com/dup/d.go vendor/github.com/x/go-foo/f.go vendor/gopkg.in/yaml.v3/y.go vendor/k8s.io/klog/v2/k.go"

type nrCase struct {
	name, file, needle, word string
	nth                      int
	want                     string
}

// nrRun: each case's answer holds want's paths (sorted), in any order.
func nrRun(t *testing.T, files map[string]string, cases []nrCase) {
	g, fast := nrRepo(t, files)
	for _, c := range cases {
		if got := nrClick(t, g, fast, files, c.file, c.needle, c.word, max(c.nth, 1)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

type nrFirst struct {
	name, file, needle, word string
	nth                      int
	all                      string // the whole list, sorted
	first, why               string // the paths first, in order, and the note's why ("": as today, no note)
}

// nrOrder: each case's answer is its whole list, first's paths first with
// the note "N first: why", or as today (index order) with no such note.
func nrOrder(t *testing.T, files map[string]string, cases []nrFirst) {
	g, fast := nrRepo(t, files)
	for _, c := range cases {
		res := nrAsk(t, g, fast, files, c.file, c.needle, c.word, max(c.nth, 1))
		ps := nrPaths(res)
		sorted := slices.Sorted(slices.Values(ps))
		note := strings.TrimPrefix(strings.TrimPrefix(res.Fallback, NoteByName), " · ")
		if slices.ContainsFunc(res.Notes[1:], func(n string) bool { return strings.Contains(n, " first: ") }) {
			t.Errorf("%s: a note besides the Fallback: %q", c.name, res.Notes)
		}
		first := strings.Fields(c.first)
		switch {
		case strings.Join(sorted, " ") != c.all:
			t.Errorf("%s: the list %v, want %s", c.name, sorted, c.all)
		case c.first == "" && (note != "" || !slices.IsSortedFunc(res.Hits, func(a, b Hit) int { return cmp.Or(cmp.Compare(a.Group, b.Group), strings.Compare(a.Path, b.Path)) })):
			t.Errorf("%s: reordered %v, note %q; want as today", c.name, ps, note)
		case c.first != "" && (len(ps) < len(first) || !slices.Equal(ps[:len(first)], first) || note != fmt.Sprintf("%d first: %s", len(first), c.why)):
			t.Errorf("%s: %v, note %q; want %s first, %q", c.name, ps, note, c.first, c.why)
		}
	}
}

// pkg.Name: the import's package first.
func TestZZByNameNarrowQualified(t *testing.T) {
	const imp = "imported here"
	nrOrder(t, nrModule, []nrFirst{
		{"aliased, already first in the index's order: as today", "pkg/own/a.go", "corev1.New()", "New", 1, nrAllNew, "", ""},
		{"two v1 packages, the other aliased", "pkg/own/a.go", "metav1.New()", "New", 1, nrAllNew, "api/meta/v1/meta.go", imp},
		{"unaliased: the dir's package clause", "pkg/own/a.go", "_ = v1.New()", "New", 1, nrAllNew, "api/meta/v1/meta.go", imp},
		{"build tags: both files, the other package clause not", "pkg/own/a.go", "tagged.New()", "New", 1, nrAllNew, "api/tagged/x_darwin.go api/tagged/x_linux.go", imp},
		{"a //line directive", "pkg/own/line.go", "_ = metav1.New()", "New", 1, nrAllNew, "api/meta/v1/meta.go", imp},
		{"external test: the package's New, not the test package's", "pkg/own/x_test.go", "own.New()", "New", 1, nrAllNew, "pkg/own/b.go", imp},
		{"external test: the package's test file, shown after code: as today", "pkg/own/x_test.go", "own.TestHelper()", "TestHelper", 1, "other/o.go pkg/own/b_test.go", "", ""},
	})
}

// A plain name: the clicked file's own package first.
func TestZZByNameNarrowPlain(t *testing.T) {
	const own = "this package"
	nrOrder(t, nrModule, []nrFirst{
		{"own package and elsewhere", "pkg/own/a.go", "\tNew()", "New", 1, nrAllNew, "pkg/own/b.go", own},
		{"a var, not the method", "pkg/own/a.go", "_ = Shared", "Shared", 1, "other/o.go pkg/own/b.go pkg/own/b.go", "pkg/own/b.go", own},
		{"declared in the clicked file", "pkg/own/a.go", "_ = Here", "Here", 1, "other/o.go pkg/own/a.go", "pkg/own/a.go", own},
		{"external test package: its own, shown after code: as today", "pkg/own/x_test.go", "\tExtHelper()", "ExtHelper", 1, "other/o.go pkg/own/b.go pkg/own/ext_test.go", "", ""},
		{"external test package: New of its own, shown after code: as today", "pkg/own/x_test.go", "\tNew()", "New", 1, nrAllNew, "", ""},
		{"a dot import: the own package still first", "pkg/own/dot.go", "New()", "New", 1, nrAllNew, "pkg/own/b.go", own},
	})
}

// Nothing pointed to: the list as today, no note. (cgo's C, a standard
// library path, waits for gopls: zz_coldoutside_test.go.)
func TestZZByNameNarrowKeepsTheList(t *testing.T) {
	nrOrder(t, nrModule, []nrFirst{
		{"vendored", "pkg/own/a.go", "yaml.New()", "New", 1, nrAllNew, "", ""},
		{"vendored duplicate", "pkg/own/a.go", "dup.New()", "New", 1, nrAllNew, "", ""},
		{"a local replace (not read)", "pkg/own/a.go", "rep.New()", "New", 1, nrAllNew, "", ""},
		{"aliased import not in the tree", "pkg/own/a.go", "ext.New()", "New", 1, nrAllNew, "", ""},
		{"an import alias shadowed by a parameter", "pkg/own/a.go", "corev1.New }", "New", 1, nrAllNew, "", ""},
		{"nested module outside the build", "pkg/own/a.go", "tools.New()", "New", 1, nrAllNew, "", ""},
		{"in a string", "pkg/own/a.go", `"corev1.New`, "New", 1, nrAllNew, "", ""},
		{"in a comment", "pkg/own/a.go", "// corev1.New", "New", 1, nrAllNew, "", ""},
		{"plain name shadowed by a local", "pkg/own/a.go", "\tNew()", "New", 2, nrAllNew, "", ""},
		{"selector on a local named like an import", "pkg/own/a.go", "other.New\n", "New", 1, nrAllNew, "", ""},
		{"method by receiver", "pkg/own/a.go", "other.Shared", "Shared", 1, "other/o.go pkg/own/b.go pkg/own/b.go", "", ""},
		{"a test-only name from a non-test file", "pkg/own/a.go", "TestHelper()", "TestHelper", 1, "other/o.go pkg/own/b_test.go", "", ""},
	})
}

// go.work: a module it uses is first; a module it does not is not.
func TestZZByNameNarrowWork(t *testing.T) {
	nrOrder(t, nrWork, []nrFirst{
		{"used module", "cmd/main.go", "core.New()", "New", 1, "other/o.go staging/api/core/t.go tools/t.go", "staging/api/core/t.go", "imported here"},
	})
	nrOrder(t, nrWork, []nrFirst{
		{"one path, two dirs: both pointed to, nothing moves", "cmd/main.go", "two.Two()", "Two", 1, "staging/api/two/t.go staging/two/t.go", "", ""},
		{"module outside go.work", "cmd/main.go", "tools.New()", "New", 1, "other/o.go staging/api/core/t.go tools/t.go", "", ""},
	})
}

// One place stays a jump: nothing to order, no note.
func TestZZByNameNarrowOneStaysOne(t *testing.T) {
	files := map[string]string{"go.mod": "module example.com/m\n", "a.go": "package m\n\nimport \"example.com/m/p\"\n\nvar _ = p.Only\n", "p/p.go": "package p\n\nvar Only = 1\n"}
	g, fast := nrRepo(t, files)
	res := nrAsk(t, g, fast, files, "a.go", "p.Only", "Only", 1)
	if places(res) != "p/p.go:3:5" || res.Fallback != NoteByName {
		t.Fatalf("%s %q", places(res), res.Notes)
	}
}

// An unsaved clicked file walks first, as before.
func TestZZByNameNarrowUnsavedWalks(t *testing.T) {
	g, fast := nrRepo(t, nrModule)
	close(g.ready)
	g.set("api/core/v1/types.go:5:6", nil)
	res, _, err := fast.LookupFast(context.Background(), Request{Kind: KindDef, Pos: &Pos{Path: "pkg/own/a.go", Line: 23, Col: 13}, Name: "New",
		Budget: 5 * time.Second, Dirty: map[string]int64{"pkg/own/a.go": 1}})
	if err != nil || res.Fallback == NoteByName || !slices.Contains(res.Notes, NoteWalked+"unsaved buffer") {
		t.Fatalf("%v %+v", err, res)
	}
}
