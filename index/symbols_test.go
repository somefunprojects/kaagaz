package index_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

func TestSymbolsBasicAndRanking(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{
		"a.go": `package a

const MaxSize = 100
var ErrNotFound = "nope"

type Box struct {
	Width int
	Height int
}

type Sizer interface {
	Size() int
}

func (b *Box) Area() int { return b.Width * b.Height }
func NewBox() *Box { return &Box{} }
func boxHelper() {}
`,
		"a_test.go": `package a

func TestBox() {}
func Box() {}
`,
		"sub/s.go": `package sub

func SubOnly() {}
func Box() {}
`,
		"readme.md": "# Box\nfunc NotGo() {}\n",
		"bad.go":    "package bad\n\xff\xfe\xfd\nfunc Broken(\n",
	})

	s := snap(t, root)

	// Empty query lists all Go declarations, code before tests, never markdown.
	res, err := index.Symbols(ctx, s, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || res.Truncated {
		t.Fatalf("unexpected flags: %+v", res)
	}
	if res.Total != len(res.Symbols) || res.Total < 9 {
		t.Fatalf("total=%d len=%d", res.Total, len(res.Symbols))
	}
	seenKind := map[string]bool{}
	seenTest := false
	for _, sym := range res.Symbols {
		if sym.Path == "readme.md" {
			t.Fatalf("non-Go file included: %+v", sym)
		}
		if seenTest && !sym.Test {
			t.Fatalf("code symbol %+v appeared after test symbol", sym)
		}
		if sym.Test {
			seenTest = true
		}
		seenKind[sym.Kind] = true
	}
	for _, k := range []string{"func", "method", "type", "field", "const", "var"} {
		if !seenKind[k] {
			t.Errorf("missing kind %q in %+v", k, res.Symbols)
		}
	}

	// Ranking: exact > prefix > substring/subseq; code before tests.
	res, err = index.Symbols(ctx, s, "box", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) < 4 {
		t.Fatalf("expected >=4 matches for box, got %+v", res.Symbols)
	}
	// Exact code matches ("Box" in a.go and sub/s.go) come before test "Box" and before prefix "boxHelper".
	if res.Symbols[0].Name != "Box" || res.Symbols[0].Test {
		t.Fatalf("first match = %+v, want non-test exact Box", res.Symbols[0])
	}
	if res.Symbols[1].Name != "Box" || res.Symbols[1].Test {
		t.Fatalf("second match = %+v, want non-test exact Box", res.Symbols[1])
	}
	if res.Symbols[2].Name != "Box" || !res.Symbols[2].Test {
		t.Fatalf("third match = %+v, want test exact Box", res.Symbols[2])
	}

	// Smart-case: uppercase query is case-sensitive.
	res, err = index.Symbols(ctx, s, "Box", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, sym := range res.Symbols {
		if sym.Name == "boxHelper" {
			t.Fatalf("smart-case matched lowercase boxHelper for query Box")
		}
	}

	// Container.Name matching.
	res, err = index.Symbols(ctx, s, "Box.Area", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) != 1 || res.Symbols[0].Name != "Area" || res.Symbols[0].Container != "Box" {
		t.Fatalf("Box.Area = %+v", res.Symbols)
	}

	// Limit & Truncated.
	res, err = index.Symbols(ctx, s, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) != 3 || !res.Truncated || res.Total <= 3 {
		t.Fatalf("limit=3: len=%d truncated=%v total=%d", len(res.Symbols), res.Truncated, res.Total)
	}

	// SymbolsUnder restricts to sub/ and strips prefix.
	res, err = index.SymbolsUnder(ctx, s, "sub/", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) != 2 || res.Total != 2 {
		t.Fatalf("SymbolsUnder(sub/) = %+v", res.Symbols)
	}
	for _, sym := range res.Symbols {
		if sym.Path != "s.go" {
			t.Fatalf("expected stripped path s.go, got %q", sym.Path)
		}
	}
}

func TestSymbolsIsolationAndChanged(t *testing.T) {
	ctx := context.Background()
	main, x, _, _ := isolationTree(t)

	sMain := snap(t, main)
	res, err := index.Symbols(ctx, sMain, "Marker", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) != 1 || res.Symbols[0].Path != "m.go" || res.Symbols[0].Line != 4 {
		t.Fatalf("main Marker = %+v", res.Symbols)
	}

	sX := snap(t, x)
	res, err = index.Symbols(ctx, sX, "Marker", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) != 1 || res.Symbols[0].Path != "m.go" || res.Symbols[0].Line != 7 {
		t.Fatalf("x Marker = %+v", res.Symbols)
	}

	// Moving/removing root triggers Changed with no symbols.
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(main, moved); err != nil {
		t.Fatal(err)
	}
	res, err = index.Symbols(ctx, sMain, "Marker", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || len(res.Symbols) != 0 || len(res.Notes) == 0 {
		t.Fatalf("expected Changed with no symbols after rename, got %+v", res)
	}
}

func TestSymbolsFolderTruncated(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	fixture.Write(t, dir, map[string]string{
		"a.go": "package p\nfunc Alpha() {}\n",
		"b.go": "package p\nfunc Beta() {}\n",
		"c.go": "package p\nfunc Gamma() {}\n",
	})
	lim := workspace.FolderLimits
	lim.Files = 2
	ws, err := workspace.OpenFolder(dir, lim)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ws.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res, err := index.Symbols(ctx, s, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) == 0 {
		t.Fatalf("expected symbols from folder, got %+v", res)
	}
	if short := res.Skipped.Short(); short == "" || len(res.Notes) == 0 || !strings.Contains(res.Notes[0], short) {
		t.Fatalf("expected folder short note, got Skipped=%+v Notes=%v", res.Skipped, res.Notes)
	}
}
