package lookup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func openReviewRepo(t *testing.T, files map[string]string) (string, *workspace.Workspace) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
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
	return root, ws
}

// TestZZPkgReviewLineDirectivePanic reproduces a runtime panic in importOf
// (index/lookup/finish.go:256-258): fs.Position(at) returns the //line-adjusted
// line and column while pos.Offset is the raw byte offset. When a /*line :L:C*/
// directive sets pos.Column > pos.Offset+1 and gopls returns a matching
// unconverted hit at (L, C), src[pos.Offset-pos.Column+1:pos.Offset] slices
// with a negative low index and panics.
func TestZZPkgReviewLineDirectivePanic(t *testing.T) {
	src := "package p\n" +
		"import (\n" +
		"/*line :5:200*/\"example.com/p/real/types\"\n" +
		"//line :4:1\n" +
		"\t\"example.com/p/other/v2\"\n" +
		")\n"
	root, ws := openReviewRepo(t, map[string]string{"a.go": src})
	loc := Loc{Path: filepath.Join(root, "a.go"), Line: 5, Col: 200, Unconverted: true}
	svc := New(ws, specLS{loc}).(Fast)
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 5, Col: 2}, Name: "types", Budget: time.Minute}

	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if conf != nil || !res.Stale || len(res.Hits) != 1 || !res.Hits[0].Stale {
		t.Fatalf("line-directive hit took fast path or cleared Stale: conf=%v res.Stale=%v hits=%+v", conf != nil, res.Stale, res.Hits)
	}
}

// TestZZPkgReviewLineDirectiveFalseFresh reproduces importOf calling a
// non-matching unconverted hit fresh because fs.Position(at) uses //line-adjusted
// line numbers instead of physical line numbers (fs.PositionFor(at, false)).
// Here //line a.go:5:1 shifts import "example.com/p/real/types" (physical line 4)
// to adjusted line 5, colliding with physical line 5 ("example.com/p/other/v2").
// importOf returns true, clears h.Stale, and allFresh accepts the /v2 import on
// the fast path instead of walking.
func TestZZPkgReviewLineDirectiveFalseFresh(t *testing.T) {
	src := "package p\n" +
		"import (\n" +
		"//line a.go:5:1\n" +
		"\t\"example.com/p/real/types\"\n" +
		"\t\"example.com/p/other/v2\"\n" +
		")\n"
	root, ws := openReviewRepo(t, map[string]string{"a.go": src})
	// Physical line 5, col 2 is "example.com/p/other/v2" (a /v2 import that must walk and stay Stale).
	loc := Loc{Path: filepath.Join(root, "a.go"), Line: 5, Col: 2, Unconverted: true}
	svc := New(ws, specLS{loc}).(Fast)
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 5, Col: 2}, Name: "types", Budget: time.Minute}

	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if conf != nil || !res.Stale || len(res.Hits) != 1 || !res.Hits[0].Stale {
		t.Fatalf("physical /v2 line falsely proved fresh via //line directive: conf=%v res.Stale=%v hits=%+v",
			conf != nil, res.Stale, res.Hits)
	}
}

// TestZZPkgReviewLineDirectiveSelfEmbedFalseFresh reproduces a self-embedded
// file position (a.go:1:1, unconverted) being falsely marked fresh and accepted
// by allFresh when a //line a.go:1:1 directive precedes an import at column 1.
func TestZZPkgReviewLineDirectiveSelfEmbedFalseFresh(t *testing.T) {
	src := "package p\n" +
		"import (\n" +
		"_ \"embed\"\n" +
		"//line a.go:1:1\n" +
		"\"example.com/p/x/a\"\n" +
		")\n" +
		"//go:embed a.go\n" +
		"var self string\n"
	root, ws := openReviewRepo(t, map[string]string{"a.go": src})
	// gopls definition on a.go in //go:embed a.go returns a.go:1:1 unconverted.
	loc := Loc{Path: filepath.Join(root, "a.go"), Line: 1, Col: 1, Unconverted: true}
	svc := New(ws, specLS{loc}).(Fast)
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 7, Col: 12}, Name: "a", Budget: time.Minute}

	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if conf != nil || !res.Stale || len(res.Hits) != 1 || !res.Hits[0].Stale {
		t.Fatalf("embedded-file hit at a.go:1:1 falsely proved fresh via //line: conf=%v res.Stale=%v hits=%+v",
			conf != nil, res.Stale, res.Hits)
	}
}

// TestZZPkgReviewLineDirectiveSkipsNonASCIIPrefix reproduces importOf skipping
// non-ASCII bytes earlier on the same line when a /*line :L:1*/ directive
// resets pos.Column to 1: src[pos.Offset-pos.Column+1:pos.Offset] inspects only
// the bytes after the directive, missing /* é */ before it.
func TestZZPkgReviewLineDirectiveSkipsNonASCIIPrefix(t *testing.T) {
	src := "package p\n" +
		"import (\n" +
		"/* é *//*line :3:1*/ \"example.com/p/x/types\"\n" +
		")\n"
	root, ws := openReviewRepo(t, map[string]string{"a.go": src})
	loc := Loc{Path: filepath.Join(root, "a.go"), Line: 3, Col: 2, Unconverted: true}
	svc := New(ws, specLS{loc}).(Fast)
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 3, Col: 2}, Name: "types", Budget: time.Minute}

	res, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if conf != nil || !res.Stale || len(res.Hits) != 1 || !res.Hits[0].Stale {
		t.Fatalf("non-ASCII prefix bypassed via /*line*/ directive: conf=%v res.Stale=%v hits=%+v",
			conf != nil, res.Stale, res.Hits)
	}
}

// TestZZPkgReviewAllFreshLocalUnconvertedWalks attacks the allFresh
// generalisation (index/lookup/service.go:189) across every way a local
// non-External unconverted hit can arise when it is NOT a proven import spec:
// every single one must walk (confirm == nil) and stay Stale.
func TestZZPkgReviewAllFreshLocalUnconvertedWalks(t *testing.T) {
	cases := []struct {
		name      string
		files     map[string]string
		hitFile   string
		hitLine   int
		hitCol    int
		askedName string
		askLine   int
		askCol    int
	}{
		{
			name: "span not matching name on code line",
			files: map[string]string{
				"a.go": "package p\n\nimport \"x/types\"\n\nvar types = 1\n",
			},
			hitFile: "a.go", hitLine: 5, hitCol: 1, askedName: "types", askLine: 5, askCol: 5,
		},
		{
			name: "column conversion failure line past EOF",
			files: map[string]string{
				"a.go": "package p\n\nimport \"x/types\"\n",
			},
			hitFile: "a.go", hitLine: 99, hitCol: 1, askedName: "types", askLine: 3, askCol: 8,
		},
		{
			name: "column conversion failure col past line end",
			files: map[string]string{
				"a.go": "package p\n\nimport \"x/types\"\n",
			},
			hitFile: "a.go", hitLine: 3, hitCol: 99, askedName: "types", askLine: 3, askCol: 8,
		},
		{
			name: "column inside import path not at start",
			files: map[string]string{
				"a.go": "package p\n\nimport \"x/types\"\n",
			},
			hitFile: "a.go", hitLine: 3, hitCol: 11, askedName: "types", askLine: 3, askCol: 8,
		},
		{
			name: "non-ASCII 2-byte prefix before unaliased import",
			files: map[string]string{
				"a.go": "package p\n\nimport (\n\t/* é */ \"x/types\"\n)\n",
			},
			hitFile: "a.go", hitLine: 4, hitCol: 10, askedName: "types", askLine: 4, askCol: 1,
		},
		{
			name: "non-ASCII 4-byte surrogate prefix before unaliased import",
			files: map[string]string{
				"a.go": "package p\n\nimport (\n\t/* 😀 */ \"x/types\"\n)\n",
			},
			hitFile: "a.go", hitLine: 4, hitCol: 11, askedName: "types", askLine: 4, askCol: 1,
		},
		{
			name: "non-ASCII prefix before aliased import",
			files: map[string]string{
				"a.go": "package p\n\nimport (\n\t/* é */ v1 \"x/api/v1\"\n)\n",
			},
			hitFile: "a.go", hitLine: 4, hitCol: 10, askedName: "v1", askLine: 4, askCol: 1,
		},
		{
			name: "UTF-8 BOM on line 1 before import on line 1",
			files: map[string]string{
				"a.go": "\xef\xbb\xbfpackage p; import \"x/types\"\n",
			},
			hitFile: "a.go", hitLine: 1, hitCol: 20, askedName: "types", askLine: 1, askCol: 1,
		},
		{
			name: "UTF-8 BOM on line 1 byte-col match still rejected",
			files: map[string]string{
				"a.go": "\xef\xbb\xbfpackage p; import \"x/types\"\n",
			},
			hitFile: "a.go", hitLine: 1, hitCol: 22, askedName: "types", askLine: 1, askCol: 1,
		},
		{
			name: "import spec in a different file b.go",
			files: map[string]string{
				"a.go": "package p\n\nimport \"x/types\"\n\nvar _ types.UID\n",
				"b.go": "package p\n\nimport \"x/types\"\n",
			},
			hitFile: "b.go", hitLine: 3, hitCol: 8, askedName: "types", askLine: 5, askCol: 7,
		},
		{
			name: "embedded non-Go file position",
			files: map[string]string{
				"a.go":     "package p\n\nimport _ \"embed\"\n\n//go:embed data.txt\nvar data string\n",
				"data.txt": "hello\n",
			},
			hitFile: "data.txt", hitLine: 1, hitCol: 1, askedName: "data", askLine: 5, askCol: 12,
		},
		{
			name: "embedded self Go file position without line directive",
			files: map[string]string{
				"a.go": "package p\n\nimport _ \"embed\"\n\n//go:embed a.go\nvar self string\n",
			},
			hitFile: "a.go", hitLine: 1, hitCol: 1, askedName: "a", askLine: 5, askCol: 12,
		},
		{
			name: "keyword as last path segment",
			files: map[string]string{
				"a.go": "package p\n\nimport \"x/type\"\n",
			},
			hitFile: "a.go", hitLine: 3, hitCol: 8, askedName: "type", askLine: 3, askCol: 8,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, ws := openReviewRepo(t, c.files)
			loc := Loc{Path: filepath.Join(root, filepath.FromSlash(c.hitFile)), Line: c.hitLine, Col: c.hitCol, Unconverted: true}
			svc := New(ws, specLS{loc}).(Fast)
			req := Request{
				Kind:   KindDef,
				Pos:    &Pos{Path: "a.go", Line: c.askLine, Col: c.askCol},
				Name:   c.askedName,
				Budget: time.Minute,
			}
			res, conf, err := svc.LookupFast(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if conf != nil {
				t.Fatalf("took fast path (confirm != nil) for local unconverted non-import hit: %+v", res.Hits)
			}
			if !res.Stale || len(res.Hits) != 1 || !res.Hits[0].Stale || !res.Hits[0].Unconverted {
				t.Fatalf("want Stale+Unconverted hit; got res.Stale=%v hits=%+v notes=%q", res.Stale, res.Hits, res.Notes)
			}
		})
	}
}

type confirmUnconvertedLS struct {
	root string
	call int
}

func (g *confirmUnconvertedLS) Definition(_ context.Context, _ Loc, _ *workspace.Snapshot) (Answer, error) {
	g.call++
	if g.call == 1 {
		// Leg 1: proven import spec at a.go:3:8.
		return Answer{Locs: []Loc{{Path: filepath.Join(g.root, "a.go"), Line: 3, Col: 8, Unconverted: true}}}, nil
	}
	// Confirm leg 2: local unconverted non-import hit in b.go.
	return Answer{Locs: []Loc{{Path: filepath.Join(g.root, "b.go"), Line: 3, Col: 1, Unconverted: true}}}, nil
}

func (*confirmUnconvertedLS) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{}, ErrOff
}

// TestZZPkgReviewConfirmRejectsLocalUnconverted checks that the confirm closure
// (index/lookup/service.go:174) refuses a local unconverted non-import hit
// returned on re-ask after a Go file changes.
func TestZZPkgReviewConfirmRejectsLocalUnconverted(t *testing.T) {
	root, ws := openReviewRepo(t, map[string]string{
		"a.go": "package p\n\nimport \"x/types\"\n\nvar _ types.UID\n",
		"b.go": "package p\n\nvar x = 1\n",
	})
	ls := &confirmUnconvertedLS{root: root}
	svc := New(ws, ls).(Fast)
	req := Request{Kind: KindDef, Pos: &Pos{Path: "a.go", Line: 5, Col: 7}, Name: "types", Budget: time.Minute}
	_, conf, err := svc.LookupFast(context.Background(), req)
	if err != nil || conf == nil {
		t.Fatalf("leg 1: conf=%v err=%v", conf != nil, err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package p\n\nvar x = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, same, err := conf(context.Background())
	if err == nil {
		t.Fatalf("confirm accepted local unconverted non-import hit: same=%v hits=%+v", same, again.Hits)
	}
}

// TestZZPkgReviewRefsAndImplUnchanged verifies that KindRefs and KindImpl never
// clear Stale via importOf on an unconverted import-spec hit.
func TestZZPkgReviewRefsAndImplUnchanged(t *testing.T) {
	root, ws := openReviewRepo(t, map[string]string{
		"a.go": "package p\n\nimport \"x/types\"\n\nvar _ types.UID\n",
	})
	loc := Loc{Path: filepath.Join(root, "a.go"), Line: 3, Col: 8, Unconverted: true}
	ls := refsImplLS{loc: loc}
	svc := New(ws, ls)

	for _, k := range []Kind{KindRefs, KindImpl} {
		res, err := svc.Lookup(context.Background(), Request{
			Kind:   k,
			Pos:    &Pos{Path: "a.go", Line: 5, Col: 7},
			Name:   "types",
			Budget: time.Minute,
		})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Stale || len(res.Hits) != 1 || !res.Hits[0].Stale {
			t.Fatalf("%s cleared Stale on unconverted import hit: res.Stale=%v hits=%+v", k, res.Stale, res.Hits)
		}
	}
}

type refsImplLS struct{ loc Loc }

func (g refsImplLS) Definition(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{Locs: []Loc{g.loc}}, nil
}
func (g refsImplLS) References(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{Locs: []Loc{g.loc}}, nil
}
func (g refsImplLS) Implementations(context.Context, Loc, *workspace.Snapshot) (Answer, error) {
	return Answer{Locs: []Loc{g.loc}}, nil
}
