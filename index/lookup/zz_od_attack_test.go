package lookup_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

// SMALL (macOS): index/lookup/ext.go:43 relies on EvalSymlinks without case
// canonicalization. A case-variant below GOROOT (e.g. SRC/net/http/Client.go)
// passes under(), keeps the wrong case as Path (creating a duplicate tab key),
// and fails CutPrefix("src/") in where().
func TestZZODCaseVariantBelowGoRoot(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("case-insensitive APFS check")
	}
	f := newFx(t, nil)
	goroot, modcache := outsideRoots(t)
	variant := filepath.Join(goroot, "SRC/net/http/Client.go")
	if _, err := os.Stat(variant); err != nil {
		t.Skip("volume is case-sensitive")
	}
	canon := filepath.Join(goroot, "src/net/http/client.go")
	f.ls.Any = &fakels.Reply{Answer: Answer{
		Locs:      []Loc{{Path: variant, Line: 3, Col: 6}},
		GoRoot:    goroot,
		ModCache:  modcache,
		GoVersion: "go1.99.0",
	}}
	res := f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
	if len(res.Hits) != 1 {
		t.Fatalf("hits %d, want 1", len(res.Hits))
	}
	h := res.Hits[0]
	if h.Path != canon || h.Lib != "net/http · go1.99.0" {
		t.Fatalf("case variant not canonicalized: path=%q (want %q), lib=%q (want %q)", h.Path, canon, h.Lib, "net/http · go1.99.0")
	}
}

// SMALL: When GOROOT lies under the workspace root and is gitignored (e.g. a
// repo-local toolchain), finish.go:87 sees s.name(l.Path) inside root and
// drops it at line 96 as gitignored instead of opening it read-only via
// env.external.
func TestZZODGitignoredGoRootUnderWorkspace(t *testing.T) {
	f := newFx(t, nil)
	fixture.Write(t, f.root, map[string]string{
		".gitignore":                      ".toolchains/\n",
		".toolchains/go/src/fmt/print.go": "package fmt\n\nfunc Println() {}\n",
	})
	gr := filepath.Join(f.root, ".toolchains/go")
	target := filepath.Join(gr, "src/fmt/print.go")
	f.ls.Any = &fakels.Reply{Answer: Answer{
		Locs:      []Loc{{Path: target, Line: 3, Col: 6}},
		GoRoot:    gr,
		GoVersion: "go1.99.0",
	}}
	res := f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
	if len(res.Hits) != 1 || !res.Hits[0].External || res.Hits[0].Lib != "fmt · go1.99.0" {
		t.Fatalf("gitignored GOROOT under workspace dropped: hits=%+v notes=%q", res.Hits, res.Notes)
	}
}
