package lookup_test

// A cold definition click (gopls loading) on pkg.Name where an import of
// the clicked file that may bind pkg is a standard-library path (cgo's "C"
// too) is not answered by name: the index never holds it. It walks first, waits for gopls and
// lands where gopls says, its walk word the as-is check's reason; gopls
// never ready ends as any walk's wait does ("gopls not ready within ...").
// Every other import stays by name (a dependency, vendored, replaced, a
// nested module, a repo package), as ruled, and so do an unqualified name, a
// value's selector, a local shadowing the import, and a dot or blank import.

import (
	"context"
	"strings"
	"testing"
	"time"

	. "github.com/somefunprojects/kaagaz/index/lookup"
)

var coFiles = map[string]string{
	"go.mod":                        "module example.com/m\n\ngo 1.22\n\nreplace example.com/rep v1.0.0 => ./third/rep\n",
	"third/rep/go.mod":              "module example.com/rep\n",
	"third/rep/r.go":                "package rep\n\nfunc Marshal() {}\n",
	"vendor/github.com/x/vend/v.go": "package vend\n\nfunc Marshal() {}\n",
	"vendor/modules.txt":            "# github.com/x/vend v1.0.0\n## explicit\ngithub.com/x/vend\n",
	"json/j.go":                     "package json\n\nfunc Marshal() {}\n", // a repo package named json
	"tools/go.mod":                  "module example.com/m/tools\n",        // a nested module
	"tools/t.go":                    "package tools\n\nfunc Marshal() {}\n",
	"other/o.go":                    "package other\n\ntype T struct{}\n\nfunc (T) Marshal() {}\n\ntype U struct{}\n\nfunc (U) Marshal() {}\n",
	"a.go": `package m

import (
	"encoding/json"
	j "encoding/json"
	"example.com/rep"
	"github.com/x/vend"
	"github.com/y/go-yaml.v3"
	"example.com/m/other"
	"example.com/m/tools"
)

func f(v other.T) {
	json.Marshal(nil)
	j.Marshal(nil)
	rep.Marshal()
	vend.Marshal()
	v.Marshal()
	yaml.Marshal()
	tools.Marshal()
}

func g() {
	json := other.T{}
	json.Marshal()
}
`,
	"b.go": "package m\n\nimport \"example.com/m/json\"\n\nfunc h() { json.Marshal() }\n",
	"c.go": "package m\n\n// int Marshal(void) { return 0; }\nimport \"C\"\n\nfunc k() { C.Marshal() }\n",
	"d.go": "package m\n\nimport . \"encoding/json\"\n\nfunc d() { Marshal(nil) }\n",
	"e.go": "package m\n\nimport _ \"encoding/json\"\n\nfunc e() { json.Marshal(nil) }\n",
	"f.go": "package m\n\nimport (\n\tjson \"example.com/m/json\"\n\t\"github.com/y/json-iter\"\n)\n\nfunc i() { json.Marshal(); jsoniter.X() }\n",
}

const coAll = "json/j.go other/o.go other/o.go third/rep/r.go tools/t.go vendor/github.com/x/vend/v.go"

// Inside, or no qualifier bound beyond: by name, the whole list, as ruled.
func TestZZColdOutsideByName(t *testing.T) {
	nrRun(t, coFiles, []nrCase{
		{name: "a nested module's path", file: "a.go", needle: "tools.Marshal()", word: "Marshal", want: coAll},
		{name: "a local replace", file: "a.go", needle: "rep.Marshal()", word: "Marshal", want: coAll},
		{name: "vendored", file: "a.go", needle: "vend.Marshal()", word: "Marshal", want: coAll},
		{name: "an unaliased dependency", file: "a.go", needle: "yaml.Marshal()", word: "Marshal", want: coAll},
		{name: "a value's selector (admitted residual)", file: "a.go", needle: "v.Marshal()", word: "Marshal", want: coAll},
		{name: "a local shadowing the import", file: "a.go", needle: "json.Marshal()", word: "Marshal", want: coAll},
		{name: "a repo package named json", file: "b.go", needle: "json.Marshal()", word: "Marshal", want: coAll},
		{name: "a dot import, unqualified", file: "d.go", needle: "Marshal(nil)", word: "Marshal", want: coAll},
		{name: "a blank import binds nothing", file: "e.go", needle: "json.Marshal(nil)", word: "Marshal", want: coAll},
		{name: "an alias inside binds only its own import (json-iter cannot be json too)", file: "f.go", needle: "json.Marshal()", word: "Marshal", want: coAll},
	})
}

// A sibling module of go.work is inside: by name.
func TestZZColdOutsideWorkSibling(t *testing.T) {
	files := map[string]string{
		"go.work":       "go 1.22\n\nuse (\n\t.\n\t./lib\n)\n",
		"go.mod":        "module example.com/w\n\ngo 1.22\n",
		"lib/go.mod":    "module example.com/lib\n",
		"lib/json/j.go": "package json\n\nfunc Marshal() {}\n",
		"other/o.go":    "package other\n\ntype T struct{}\n\nfunc (T) Marshal() {}\n",
		"cmd/main.go":   "package main\n\nimport \"example.com/lib/json\"\n\nfunc main() { json.Marshal() }\n",
	}
	nrRun(t, files, []nrCase{{name: "go.work sibling", file: "cmd/main.go", needle: "json.Marshal()", word: "Marshal", want: "lib/json/j.go other/o.go"}})
}

// coWalk clicks word in the first needle of file: the answer, walked first.
func coWalk(t *testing.T, files map[string]string, file, needle, word string, ready bool, budget time.Duration, dirty bool) (*Result, *loadingLS) {
	t.Helper()
	g, fast := nrRepo(t, files)
	if ready {
		close(g.ready)
	}
	g.set("other/o.go:3:6", nil) // gopls's place (a stand-in for GOROOT's)
	src := files[file]
	off := strings.Index(src, needle) + strings.Index(needle, word)
	line, col := 1+strings.Count(src[:off], "\n"), off-strings.LastIndex(src[:off], "\n")
	r := Request{Kind: KindDef, Pos: &Pos{Path: file, Line: line, Col: col}, Name: word, Budget: budget}
	if dirty {
		r.Dirty = map[string]int64{file: 1}
	}
	res, _, err := fast.LookupFast(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(res.Fallback, ByName) || g.asked() == 0 {
		t.Fatalf("answered by name, or gopls not asked (%d): %+v", g.asked(), res)
	}
	return res, g
}

// A standard-library import: walks first and lands where gopls says, never
// a list.
func TestZZColdOutsideWaitsForGopls(t *testing.T) {
	for _, c := range []struct{ name, file, needle string }{
		{"stdlib", "a.go", "json.Marshal(nil)"},
		{"an alias of stdlib", "a.go", "j.Marshal(nil)"},
		{"cgo", "c.go", "C.Marshal()"},
	} {
		res, _ := coWalk(t, coFiles, c.file, c.needle, "Marshal", true, 5*time.Second, false)
		if places(res) != "other/o.go:3:6" || walkedWord(res) != "" { // gopls answered: no gopls word
			t.Errorf("%s: %q %q, want gopls's place, no walk word", c.name, places(res), res.Notes)
		}
	}
}

// gopls never ready: the walk's wait ends at the budget, saying so, as any
// walk's does (a timed-out answer has no layer, so no walk word).
func TestZZColdOutsideNeverReady(t *testing.T) {
	start := time.Now()
	res, _ := coWalk(t, coFiles, "a.go", "json.Marshal(nil)", "Marshal", false, 300*time.Millisecond, false)
	if !res.TimedOut || len(res.Hits) != 0 || res.Fallback != NotReady(300*time.Millisecond) || len(res.Notes) != 1 {
		t.Fatalf("%+v", res)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
}

// An unsaved clicked file never reaches the by-name answer: gopls reads its
// buffer, so the buffer's import block decides.
func TestZZColdOutsideUnsavedAsksGopls(t *testing.T) {
	res, _ := coWalk(t, coFiles, "b.go", "json.Marshal()", "Marshal", true, 5*time.Second, true)
	if places(res) != "other/o.go:3:6" || !strings.Contains(strings.Join(res.Notes, "|"), NoteWalked+"unsaved buffer") {
		t.Fatalf("%q %q", places(res), res.Notes)
	}
}

// The narrow fixture's cgo click now waits for gopls (it was a row of
// TestZZByNameNarrowKeepsTheList).
func TestZZColdOutsideNarrowFixture(t *testing.T) {
	for _, needle := range []string{"C.New()"} {
		res, _ := coWalk(t, nrModule, "pkg/own/a.go", needle, "New", true, 5*time.Second, false)
		if places(res) != "other/o.go:3:6" || walkedWord(res) != "" {
			t.Errorf("%s: %q %q", needle, places(res), res.Notes)
		}
	}
}
