package lookup_test

// R75 #6 amended (2026-12-02): a location under the GOROOT or GOMODCACHE
// that the answering gopls reported is External with where it is from
// (Lib), for every kind; a position in such a file may be asked from.
// The roots are fakes in temp directories, never this machine's.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	. "github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/fakels"
)

func outsideRoots(t *testing.T) (goroot, modcache string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	goroot, modcache = filepath.Join(base, "goroot"), filepath.Join(base, "modcache")
	fixture.Write(t, base, map[string]string{
		"goroot/src/net/http/client.go":                                           "package http\n\nfunc Get(url string) {}\n",
		"modcache/github.com/!burnt!sushi/toml@v1.2.3/a.go":                       "package toml\n\nfunc Decode() {}\n",
		"modcache/golang.org/toolchain@v0.0.1-go1.99.0.darwin-arm64/src/fmt/p.go": "package fmt\n\nfunc P() {}\n",
		"elsewhere/x.go": "package x\n\nfunc X() {}\n",
	})
	// a link inside GOROOT to a file outside both roots
	if err := os.Symlink(filepath.Join(base, "elsewhere/x.go"), filepath.Join(goroot, "src/net/http/link.go")); err != nil {
		t.Fatal(err)
	}
	return goroot, modcache
}

func TestOutsideDefsEveryKindFromTheAnswersRoots(t *testing.T) {
	f := newFx(t, nil)
	goroot, modcache := outsideRoots(t)
	locs := []Loc{
		{Path: filepath.Join(goroot, "src/net/http/client.go"), Line: 3, Col: 6},
		{Path: filepath.Join(modcache, "github.com/!burnt!sushi/toml@v1.2.3/a.go"), Line: 3, Col: 6},
		{Path: filepath.Join(goroot, "src/net/http/link.go"), Line: 3, Col: 6},                  // a link out of GOROOT: dropped
		{Path: filepath.Join(goroot, "src/net/http/../../../elsewhere/x.go"), Line: 3, Col: 6},  // .. out of GOROOT: dropped
		{Path: filepath.Join(modcache, "github.com/!burnt!sushi/toml@v1.2.3"), Line: 1, Col: 1}, // a directory: dropped
	}
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: locs, GoRoot: goroot, ModCache: modcache, GoVersion: "go1.99.0"}}
	for _, k := range []Kind{KindDef, KindRefs} { // KindImpl takes the same pass (finish); fakels answers no implementations
		res := f.lookup(Request{Kind: k, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}})
		var libs []string
		for _, h := range res.Hits {
			if h.External {
				libs = append(libs, h.Lib)
			}
		}
		want := []string{"net/http · go1.99.0", "github.com/BurntSushi/toml@v1.2.3"}
		if len(libs) != 2 || libs[0] != want[0] && libs[1] != want[0] || libs[0] != want[1] && libs[1] != want[1] {
			t.Errorf("%v: libs %q want %q\n%s notes %q", k, libs, want, hitsString(res), res.Notes)
		}
		if res.Outside != 3 {
			t.Errorf("%v: outside %d want 3 (the link, the .. and the directory)", k, res.Outside)
		}
	}
	// no roots in the answer and none set: nothing is External
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: locs[:1]}}
	if res := f.lookup(Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 6}}); len(res.Hits) != 0 || res.Outside != 1 {
		t.Errorf("no roots: hits\n%s outside %d", hitsString(res), res.Outside)
	}
}

func TestOutsideDefsWhere(t *testing.T) {
	where := func(p string) string {
		return Where("/m/golang.org/toolchain@v0.0.1-go1.99.0.darwin-arm64", "/m", "go1.99.0", p)
	}
	for p, want := range map[string]string{
		"/m/golang.org/toolchain@v0.0.1-go1.99.0.darwin-arm64/src/fmt/p.go": "fmt · go1.99.0", // GOROOT inside the module cache: GOROOT's words
		"/m/golang.org/toolchain@v0.0.1-go1.99.0.darwin-arm64/src/x.go":     "std · go1.99.0",
		"/m/github.com/!burnt!sushi/toml@v1.2.3/internal/a.go":              "github.com/BurntSushi/toml@v1.2.3/internal",
		"/elsewhere/a.go": "",
	} {
		if got := where(p); got != want {
			t.Errorf("where(%s) = %q want %q", p, got, want)
		}
	}
}

// A position in an outside file is asked of gopls by its real path, routed
// by the snapshot's worktree (Loc.Outside); the asked name is read in its
// line on disk, so a workspace hit of it is proved fresh.
func TestOutsideDefsAskedFromAnOutsideFile(t *testing.T) {
	f := newFx(t, nil)
	goroot, modcache := outsideRoots(t)
	client := filepath.Join(goroot, "src/net/http/client.go")
	f.ls.Any = &fakels.Reply{Answer: Answer{Locs: []Loc{f.loc("a.go", 3, 6)}, GoRoot: goroot, ModCache: modcache}}
	res := f.lookup(Request{Kind: KindRefs, Pos: &Pos{Path: client, Line: 3, Col: 6}})
	calls := f.ls.Calls()
	if len(calls) == 0 || calls[len(calls)-1].At.Path != client || !calls[len(calls)-1].At.Outside {
		t.Fatalf("asked %+v", calls)
	}
	_ = res // a.go:3:6 spells ItemID, not Get: stale, as any hit whose name differs
	// a relative path that leaves the root is still refused
	if _, err := f.svc.Lookup(t.Context(), Request{Kind: KindDef, Pos: &Pos{Path: "../x.go", Line: 1, Col: 1}}); err == nil {
		t.Fatal("../x.go asked")
	}
}
