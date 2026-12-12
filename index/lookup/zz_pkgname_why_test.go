package lookup

// "walked: package name": a definition click that walked first only because
// gopls's one place is an unaliased import spec importSpec could not prove
// (its package may be named otherwise, or behind a line directive or a
// non-ASCII prefix). Any other walk keeps its word; a fast answer adds none.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// whyLS answers with locs (rel paths made absolute); asIs, if set, is
// DefinitionAsIs's refusal; during, if set, runs while it answers.
type whyLS struct {
	root   string
	locs   []Loc
	asIs   error
	during func()
}

func (g whyLS) answer() Answer {
	ls := make([]Loc, len(g.locs))
	for i, l := range g.locs {
		l.Path = filepath.Join(g.root, l.Path)
		ls[i] = l
	}
	if g.during != nil {
		g.during()
	}
	return Answer{Locs: ls}
}

func (g whyLS) Definition(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return g.answer(), nil
}

func (g whyLS) DefinitionAsIs(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	if g.asIs != nil {
		return Answer{}, g.asIs
	}
	return g.answer(), nil
}

func (whyLS) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrOff
}

type whyCase struct {
	name, src string
	locs      []Loc // gopls's answer; Unconverted is set on a.go's
	asked     string
	dirty     bool
	asIs      error
	during    bool // a.go changes on disk while gopls answers
	want      string
}

func whyOf(t *testing.T, c whyCase) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(n, s string) {
		if err := os.WriteFile(filepath.Join(root, n), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("a.go", c.src)
	put("b.go", "package p\n\nfunc Helper() {}\n")
	put(".gitignore", "ignored.go\n")
	put("ignored.go", "package p\n\nfunc Helper() {}\n")
	if out, err := testgit.Command("", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	g := whyLS{root: root, locs: c.locs, asIs: c.asIs}
	if c.during {
		g.during = func() { put("a.go", c.src+"\n// changed\n") }
	}
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 1}, Name: c.asked, Budget: time.Minute}
	if c.dirty {
		req.Dirty = map[string]int64{"a.go": 1}
	}
	res, conf, err := New(ws, g).(Fast).LookupFast(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	var walked []string
	for _, n := range res.Notes {
		if strings.HasPrefix(n, NoteWalked) {
			walked = append(walked, n)
		}
	}
	got := strings.Join(walked, " | ")
	if c.want == "" && (conf == nil || got != "") || c.want != "" && (conf != nil || got != c.want) {
		t.Fatalf("answered first %v, walked note %q; want %q (notes %q)", conf != nil, got, c.want, res.Notes)
	}
}

func specAt(line, col int) Loc { return Loc{Path: "a.go", Line: line, Col: col, Unconverted: true} }

func TestPkgNameWhy(t *testing.T) {
	const pkg, other = NoteWalked + "package name", NoteWalkedOther
	b := Loc{Path: "b.go", Line: 3, Col: 6}
	for _, c := range []whyCase{
		// the name not provable from the spec
		{name: "yaml.v3", src: specHead + "import \"gopkg.in/yaml.v3\"\n", locs: []Loc{specAt(3, 8)}, asked: "yaml", want: pkg},
		{name: "go-foo", src: specHead + "import \"x/go-foo\"\n", locs: []Loc{specAt(3, 8)}, asked: "foo", want: pkg},
		{name: "v2", src: specHead + "import \"x/foo/v2\"\n", locs: []Loc{specAt(3, 8)}, asked: "foo", want: pkg},
		{name: "v2 as v2", src: specHead + "import \"x/foo/v2\"\n", locs: []Loc{specAt(3, 8)}, asked: "v2", want: pkg},
		{name: "path named otherwise", src: specHead + "import \"x/bar\"\n", locs: []Loc{specAt(3, 8)}, asked: "foo", want: pkg},
		{name: "dot", src: specHead + "import . \"x/foo\"\n", locs: []Loc{specAt(3, 8)}, asked: "foo", want: other},
		{name: "blank", src: specHead + "import _ \"x/foo\"\n", locs: []Loc{specAt(3, 8)}, asked: "_", want: other},
		{name: "line directive", src: specHead + "//line x.go:1\nimport \"x/types\"\n", locs: []Loc{specAt(4, 8)}, asked: "types", want: pkg},
		{name: "line directive, block form", src: specHead + "import (\n\t/*line x.go:9:1*/ \"x/types\"\n)\n", locs: []Loc{specAt(4, 20)}, asked: "types", want: pkg},
		{name: "non-ASCII prefix", src: specHead + "import (\n\t/* é */ \"x/types\"\n)\n", locs: []Loc{specAt(4, 10)}, asked: "types", want: pkg},
		{name: "the spec named twice", src: specHead + "import \"x/go-foo\"\n", locs: []Loc{specAt(3, 8), specAt(3, 8)}, asked: "foo", want: pkg},
		// proved: fast, no word
		{name: "proved", src: specHead + "import \"x/types\"\n", locs: []Loc{specAt(3, 8)}, asked: "types"},
		// not a package-name walk: its own word, or other
		{name: "another alias's spec", src: specHead + "import (\n\ta \"x/foo\"\n\tb \"y/foo\"\n)\n", locs: []Loc{specAt(5, 2)}, asked: "a", want: other},
		{name: "inside a spec", src: specHead + "import \"x/go-foo\"\n", locs: []Loc{specAt(3, 11)}, asked: "foo", want: other},
		{name: "not an import", src: specHead + "var foo = \"x/go-foo\"\n", locs: []Loc{specAt(3, 11)}, asked: "foo", want: other},
		{name: "a spec and a Stale hit elsewhere", src: specHead + "import \"x/go-foo\"\n", locs: []Loc{specAt(3, 8), {Path: "b.go", Line: 3, Col: 1, Unconverted: true}}, asked: "foo", want: other},
		{name: "a spec and a fresh hit elsewhere", src: specHead + "import \"x/go-foo\"\n", locs: []Loc{specAt(3, 8), b}, asked: "foo", want: other},
		{name: "a spec and a dropped hit", src: specHead + "import \"x/go-foo\"\n", locs: []Loc{specAt(3, 8), {Path: "ignored.go", Line: 3, Col: 6}}, asked: "foo", want: other},
		{name: "a.go changed while asked", src: specHead + "import \"x/go-foo\"\n", locs: []Loc{specAt(3, 8)}, asked: "foo", during: true, want: other},
		{name: "unsaved", src: specHead + "import \"x/go-foo\"\n", locs: []Loc{specAt(3, 8)}, asked: "foo", dirty: true, want: NoteWalked + "unsaved buffer"},
		// gopls loading or not running: gopls answers the walk-first, no gopls word (zz_walkword_small_test.go)
	} {
		t.Run(c.name, func(t *testing.T) { whyOf(t, c) })
	}
}
