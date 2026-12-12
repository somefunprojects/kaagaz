package lookup

// A package qualifier's definition is answered first when its hit is proved
// an import spec of the asked name in the asked file's snapshot bytes
// (importOf); every other unconverted hit walks first, Stale, as before.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// specLS answers every definition with one location, as gopls gives an
// import spec's span: its start, columns unconverted (the span is no
// identifier).
type specLS struct{ loc Loc }

func (g specLS) Definition(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{Locs: []Loc{g.loc}}, nil
}

func (specLS) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrOff
}

type specCase struct {
	name      string
	src       string // a.go
	line, col int    // gopls's answer in a.go (col UTF-16, 1-based)
	asked     string
	askLine   int // the click: a.go line, col 1 (the fake ignores where)
	dirty     bool
	fast      bool
}

func runSpecCase(t *testing.T, c specCase) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(c.src), 0o644); err != nil {
		t.Fatal(err)
	}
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
	loc := Loc{Path: filepath.Join(root, "a.go"), Line: c.line, Col: c.col, Unconverted: true}
	svc := New(ws, specLS{loc}).(Fast)
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: c.askLine, Col: 1}, Name: c.asked, Budget: time.Minute}
	if c.dirty {
		req.Dirty = map[string]int64{"a.go": 1}
	}
	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("hits %+v, want 1", res.Hits)
	}
	h := res.Hits[0]
	// lands as the walk lands it: the spec's line, the column as gopls gave it, unconverted
	if h.Path != "a.go" || h.Line != c.line || h.Col != c.col || !h.Unconverted {
		t.Fatalf("hit %+v, want a.go:%d:%d unconverted", h, c.line, c.col)
	}
	switch {
	case c.fast && (conf == nil || h.Stale || res.Stale):
		t.Fatalf("walked (confirm %v, stale %v): want answered first, fresh (notes %q)", conf != nil, h.Stale, res.Notes)
	case !c.fast && (conf != nil || !h.Stale):
		t.Fatalf("answered first (confirm %v, stale %v): want the walk, Stale as before", conf != nil, h.Stale)
	}
	if c.fast {
		again, same, err := conf(context.Background())
		if err != nil || !same || len(again.Hits) != 1 || again.Hits[0] != h {
			t.Fatalf("the confirm: same %v err %v hits %+v", same, err, again.Hits)
		}
	}
}

const specHead = "package p\n\n"

func TestPkgNameFastImportSpecs(t *testing.T) {
	for _, c := range []specCase{
		// 8: an unaliased qualifier walks on editor, is answered first now
		{name: "unaliased", src: specHead + "import \"x/types\"\n\nvar _ types.UID\n", line: 3, col: 8, asked: "types", askLine: 5, fast: true},
		{name: "unaliased in a block", src: specHead + "import (\n\t\"fmt\"\n\t\"x/types\"\n)\n", line: 5, col: 2, asked: "types", askLine: 5, fast: true},
		// 1: an alias equal to the package name: gopls spans alias and path
		{name: "alias as the name", src: specHead + "import (\n\tv1 \"k8s.io/api/core/v1\"\n)\n", line: 4, col: 2, asked: "v1", askLine: 4, fast: true},
		// 2: two imports of one last element: only the asked alias's line
		{name: "a of a and b", src: specHead + "import (\n\ta \"x/foo\"\n\tb \"y/foo\"\n)\n", line: 4, col: 2, asked: "a", askLine: 4, fast: true},
		{name: "b's line for a", src: specHead + "import (\n\ta \"x/foo\"\n\tb \"y/foo\"\n)\n", line: 5, col: 2, asked: "a", askLine: 4},
		{name: "foo's path for alias a", src: specHead + "import (\n\ta \"x/foo\"\n)\n", line: 4, col: 4, asked: "foo", askLine: 4},
		// 3: comments in a block, and a spec spanning lines
		{name: "block with comments", src: specHead + "import (\n\t// the types\n\t\"x/types\" // trailing\n\t/* c */ \"fmt\"\n)\n", line: 5, col: 2, asked: "types", askLine: 5, fast: true},
		{name: "after a block comment", src: specHead + "import (\n\t/* c */ \"x/types\"\n)\n", line: 4, col: 10, asked: "types", askLine: 4, fast: true},
		// no spec spans lines: a comment holding a newline ends the alias's line (a syntax error)
		{name: "alias spanning lines", src: specHead + "import (\n\tfoo /*\n\t*/ \"x/bar\"\n)\n", line: 4, col: 2, asked: "foo", askLine: 4},
		// 6: CRLF endings
		{name: "CRLF", src: "package p\r\n\r\nimport (\r\n\t\"fmt\"\r\n\t\"x/types\"\r\n)\r\n", line: 5, col: 2, asked: "types", askLine: 5, fast: true},
		// 7: names that may not be the last element, dot and blank
		{name: "dot", src: specHead + "import . \"x/foo\"\n", line: 3, col: 8, asked: "foo", askLine: 3},
		{name: "blank", src: specHead + "import _ \"x/foo\"\n", line: 3, col: 8, asked: "_", askLine: 3},
		{name: "yaml.v3", src: specHead + "import \"gopkg.in/yaml.v3\"\n", line: 3, col: 8, asked: "yaml", askLine: 3},
		{name: "go-foo", src: specHead + "import \"x/go-foo\"\n", line: 3, col: 8, asked: "foo", askLine: 3},
		{name: "v2 as foo", src: specHead + "import \"x/foo/v2\"\n", line: 3, col: 8, asked: "foo", askLine: 3},
		{name: "v2 as v2", src: specHead + "import \"x/foo/v2\"\n", line: 3, col: 8, asked: "v2", askLine: 3},
		// not where a spec starts: a column inside it, the path for an alias, another line
		{name: "inside the path", src: specHead + "import \"x/types\"\n", line: 3, col: 11, asked: "types", askLine: 3},
		{name: "path of an aliased spec", src: specHead + "import t \"x/types\"\n", line: 3, col: 10, asked: "types", askLine: 3},
		{name: "not an import", src: specHead + "var types = \"x/types\"\n", line: 3, col: 13, asked: "types", askLine: 3},
		// a non-ASCII prefix: the UTF-16 column is not the byte one
		{name: "non-ASCII before", src: specHead + "import (\n\t/* é */ \"x/types\"\n)\n", line: 4, col: 10, asked: "types", askLine: 4},
		{name: "not Go", src: specHead + "import (\n\t\"x/types\"\n", line: 4, col: 2, asked: "types", askLine: 4},
		// 5: an unsaved buffer walks
		{name: "unsaved", src: specHead + "import \"x/types\"\n", line: 3, col: 8, asked: "types", askLine: 3, dirty: true},
	} {
		t.Run(c.name, func(t *testing.T) { runSpecCase(t, c) })
	}
}
