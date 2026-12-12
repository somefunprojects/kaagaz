package index_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

func snap(t *testing.T, dir string) *workspace.Snapshot {
	t.Helper()
	w, err := workspace.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func paths(r *index.Result) []string {
	var out []string
	for _, h := range r.Hits {
		out = append(out, fmt.Sprintf("%s:%d", h.Path, h.Line))
	}
	return out
}

const shared = "package shared\n\n// Marker is shared, byte for byte.\nfunc Shared() { Marker() }\n"

// isolationTree: a main checkout, a linked worktree under
// .claude/worktrees/x (not ignored), a sibling worktree, a plain nested
// repository and a symlink from the main checkout to the sibling. Each
// holds Marker and a unique string; main and x share one identical file,
// and define Marker differently.
func isolationTree(t *testing.T) (main, x, sib, nested string) {
	tmp := t.TempDir()
	main = filepath.Join(tmp, "main")
	x = filepath.Join(main, ".claude", "worktrees", "x")
	sib = filepath.Join(tmp, "sib")
	nested = filepath.Join(main, "vendor", "nested")
	fixture.MainRepo(t, main)
	fixture.LinkedWorktree(t, main, x, "x")
	fixture.LinkedWorktree(t, main, sib, "sib")
	fixture.MainRepo(t, nested)
	marker := func(tag, body string) string {
		return "package m\n\nconst tag = \"unique-" + tag + "\"\n" + body + "\nfunc use() { Marker() }\n"
	}
	fixture.Write(t, main, map[string]string{
		"m.go":         marker("main", "func Marker() int { return 1 }"),
		"sh/shared.go": shared,
	})
	fixture.Write(t, x, map[string]string{
		"m.go":         marker("x", "\n\n// edited in x\nfunc Marker() int { return 2 }"),
		"sh/shared.go": shared,
	})
	fixture.Write(t, sib, map[string]string{"m.go": marker("sib", "func Marker() int { return 3 }")})
	fixture.Write(t, nested, map[string]string{"m.go": marker("nested", "func Marker() int { return 4 }")})
	if err := os.Symlink(sib, filepath.Join(main, "tosib")); err != nil {
		t.Fatal(err)
	}
	return
}

// TestR38WorktreeIsolation (note 11, proof obligation 1).
func TestR38WorktreeIsolation(t *testing.T) {
	ctx := context.Background()
	main, x, sib, nested := isolationTree(t)
	roots := map[string]string{"main": main, "x": x, "sib": sib, "nested": nested}
	wantDef := map[string]string{"main": "m.go:4", "x": "m.go:7", "sib": "m.go:4", "nested": "m.go:4"}
	wantBody := map[string]string{"main": "return 1", "x": "return 2", "sib": "return 3", "nested": "return 4"}
	for tag, root := range roots {
		s := snap(t, root)
		for p := range s.Files {
			full := filepath.Join(s.ID.Root, p)
			if rp, err := filepath.EvalSymlinks(full); err != nil || !strings.HasPrefix(rp, s.ID.Root+string(filepath.Separator)) {
				t.Errorf("%s: snapshot path %s resolves to %s", tag, p, rp)
			}
		}
		// Text: only this root's unique string.
		r, err := index.Text(ctx, s, index.Query{Pattern: "unique-"})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Hits) != 1 || !strings.Contains(r.Hits[0].Text, "unique-"+tag+"\"") || r.Layer != index.LayerIndex {
			t.Errorf("%s: text hits %+v", tag, r.Hits)
		}
		// Definitions: this root's Marker, with this root's body.
		d, err := index.Definitions(ctx, s, "Marker")
		if err != nil {
			t.Fatal(err)
		}
		if got := paths(d); !reflect.DeepEqual(got, []string{wantDef[tag]}) || !strings.Contains(d.Hits[0].Text, wantBody[tag]) {
			t.Errorf("%s: definitions %v %+v", tag, got, d.Hits)
		}
		if d, _ := index.Definitions(ctx, s, "m.Marker"); len(d.Hits) != 1 {
			t.Errorf("%s: pkg.Name form: %d hits", tag, len(d.Hits))
		}
		if tag == "main" {
			if want := []string{".claude/worktrees/x", "vendor/nested"}; !reflect.DeepEqual(s.Skipped.NestedRoots, want) {
				t.Errorf("main: nested roots %q, want %q", s.Skipped.NestedRoots, want)
			}
			if want := []string{"tosib"}; !reflect.DeepEqual(s.Skipped.Symlinks, want) {
				t.Errorf("main: symlinks %q", s.Skipped.Symlinks)
			}
		}
	}
	// main and x are one repository: the shared file is parsed once for
	// both; the sibling also shares main's store.
	ms, xs, ss := snap(t, main), snap(t, x), snap(t, sib)
	if ms.ID.Common != xs.ID.Common || ms.ID.Common != ss.ID.Common || index.StoreFor(ms.ID) != index.StoreFor(xs.ID) {
		t.Fatalf("one repository, different stores: %+v %+v", ms.ID, xs.ID)
	}
	if ms.Files["sh/shared.go"] != xs.Files["sh/shared.go"] {
		t.Fatal("shared file hashes differ")
	}
	// Blobs parsed: main m.go, x m.go, shared.go, sib m.go = 4.
	if st := index.StoreFor(ms.ID).Stats(); st.Parsed != 4 {
		t.Errorf("store work %+v, want 4 parsed (shared once)", st)
	}
}

// TestR38HitClasses (note 11, proof obligation 2).
func TestR38HitClasses(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture.MainRepo(t, root)
	dup := "package d\n\nvar v = MARK\n"
	fixture.Write(t, root, map[string]string{
		"code.go": "package p\n" + // 1
			"\n" + // 2
			"func f() { MARK() }\n" + // 3
			"var s = \"a MARK\"\n" + // 4
			"var r = `x\n" + // 5
			"MARK`\n" + // 6
			"// MARK line\n" + // 7
			"/* block\n" + // 8
			"   MARK */\n" + // 9
			"var c = 'M' // not MARK at code\n", // 10
		"p_test.go":     "package p\n\nfunc g() { MARK() }\n",
		"testdata/t.go": "package t\n\nvar MARK = 1\n",
		"d/dup.go":      dup,
		"d/dup_test.go": dup,
		"notes/x.xyz":   "MARK in an unknown language\n",
		"crlf.go":       "package p\r\n/* a\r\nMARK */\r\nvar MARK2 = `\r\nMARK`\r\n",
		"broken.go":     "package p\nfunc ( { \"MARK\n",
	})
	s := snap(t, root)
	r, err := index.Text(ctx, s, index.Query{Pattern: "MARK"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range r.Hits {
		got = append(got, fmt.Sprintf("%v %s:%d:%d %v test=%v classified=%v", h.Group, h.Path, h.Line, h.Col, h.Token, h.Test, h.Classified))
	}
	want := []string{
		"code code.go:3:12 code test=false classified=true",
		"code crlf.go:4:5 code test=false classified=true",
		"code d/dup.go:3:9 code test=false classified=true",
		"code notes/x.xyz:1:1 code test=false classified=false",
		"tests d/dup_test.go:3:9 code test=true classified=true",
		"tests p_test.go:3:12 code test=true classified=true",
		"tests testdata/t.go:3:5 code test=true classified=true",
		"strings and comments broken.go:2:11 string test=false classified=true",
		"strings and comments code.go:4:12 string test=false classified=true",
		"strings and comments code.go:6:1 string test=false classified=true",
		"strings and comments code.go:7:4 comment test=false classified=true",
		"strings and comments code.go:9:4 comment test=false classified=true",
		"strings and comments code.go:10:20 comment test=false classified=true",
		"strings and comments crlf.go:3:1 comment test=false classified=true",
		"strings and comments crlf.go:5:1 string test=false classified=true",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hits\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
	if r.Counts != [3]int{4, 3, 8} {
		t.Errorf("counts %v", r.Counts)
	}
	if !reflect.DeepEqual(r.Unclassified, []string{".xyz"}) {
		t.Errorf("unclassified %q", r.Unclassified)
	}
	if !strings.Contains(strings.Join(r.Notes, "\n"), "no classifier for .xyz") {
		t.Errorf("notes %q", r.Notes)
	}
	// The blob at a test and a non-test path was tokenized once; its two
	// classes come from the paths.
	if s.Files["d/dup.go"] != s.Files["d/dup_test.go"] {
		t.Fatal("dup blobs differ")
	}
	if st := index.StoreFor(s.ID).Stats(); st.Tokenized != 6 {
		t.Errorf("tokenized %d, want 6 Go blobs (dup once)", st.Tokenized)
	}
	// A cut keeps the counts of all hits.
	r2, _ := index.Text(ctx, s, index.Query{Pattern: "MARK", Limit: 2})
	if !r2.Truncated || len(r2.Hits) != 2 || r2.Counts != r.Counts {
		t.Errorf("limit: %v %d %v", r2.Truncated, len(r2.Hits), r2.Counts)
	}
}

// TestFreshness (note 11, proof obligation 4): a same-size write between
// queries is found; a hit whose line moved after the query says so.
func TestFreshness(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"a.go": "package a\n\nvar x = \"old1\"\n"})
	w, err := workspace.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	s1, _ := w.Refresh(ctx)
	r1, _ := index.Text(ctx, s1, index.Query{Pattern: "old1"})
	if len(r1.Hits) != 1 {
		t.Fatalf("first: %+v", r1.Hits)
	}
	fixture.Write(t, root, map[string]string{"a.go": "package a\n\nvar x = \"new1\"\n"})
	s2, _ := w.Refresh(ctx)
	if r, _ := index.Text(ctx, s2, index.Query{Pattern: "new1"}); len(r.Hits) != 1 {
		t.Errorf("same-size write not found: %+v", r.Hits)
	}
	if r, _ := index.Text(ctx, s2, index.Query{Pattern: "old1"}); len(r.Hits) != 0 {
		t.Errorf("old text still found: %+v", r.Hits)
	}
	h := mustOne(t, ctx, s2, "new1")
	fixture.Write(t, root, map[string]string{"a.go": "package a\n\n\nvar x = \"new1\"\n"})
	if c, n := index.Recheck(s2, h); c != workspace.CheckMoved || n != 4 {
		t.Errorf("recheck %v %d, want moved to 4", c, n)
	}
}

func mustOne(t *testing.T, ctx context.Context, s *workspace.Snapshot, pat string) index.Hit {
	t.Helper()
	r, err := index.Text(ctx, s, index.Query{Pattern: pat})
	if err != nil || len(r.Hits) != 1 {
		t.Fatalf("%s: %v %+v", pat, err, r)
	}
	return r.Hits[0]
}

// TestQueryForms: regexp, case, Type.Method, empty pattern.
func TestQueryForms(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{
		"a.go": "package a\n\ntype T struct{ Name string }\n\nfunc (t *T) Run() {}\n\nfunc Run() {}\n",
	})
	s := snap(t, root)
	if r, _ := index.Text(ctx, s, index.Query{Pattern: `R\w+\(`, Regexp: true}); len(r.Hits) != 2 {
		t.Errorf("regexp: %v", paths(r))
	}
	if r, _ := index.Text(ctx, s, index.Query{Pattern: "run", IgnoreCase: true}); len(r.Hits) != 2 {
		t.Errorf("ignore case: %v", paths(r))
	}
	if r, _ := index.Definitions(ctx, s, "T.Run"); !reflect.DeepEqual(paths(r), []string{"a.go:5"}) || r.Hits[0].Kind != "method" {
		t.Errorf("T.Run: %v", paths(r))
	}
	if r, _ := index.Definitions(ctx, s, "Run"); len(r.Hits) != 2 {
		t.Errorf("Run: %v", paths(r))
	}
	if r, _ := index.Definitions(ctx, s, "T.Name"); !reflect.DeepEqual(paths(r), []string{"a.go:3"}) {
		t.Errorf("field: %v", paths(r))
	}
	if _, err := index.Text(ctx, s, index.Query{}); err == nil {
		t.Error("empty pattern accepted")
	}
}

// TestThisRepository runs against this repository's own worktree: no hit
// comes from a nested worktree or clone, and the product's own Open is
// found by name.
func TestThisRepository(t *testing.T) {
	if testing.Short() {
		t.Skip("reads the whole worktree")
	}
	ctx := context.Background()
	s := snap(t, ".")
	if _, ok := s.Files["index/workspace/workspace.go"]; !ok {
		t.Fatalf("root %s does not hold index/workspace/workspace.go", s.ID.Root)
	}
	for p := range s.Files {
		for _, n := range s.Skipped.NestedRoots {
			if strings.HasPrefix(p, n+"/") {
				t.Errorf("%s is inside nested root %s", p, n)
			}
		}
	}
	d, err := index.Definitions(ctx, s, "workspace.Open")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths(d), []string{"index/workspace/workspace.go:" + fmt.Sprint(d.Hits[0].Line)}) {
		t.Errorf("workspace.Open: %v", paths(d))
	}
	r, err := index.Text(ctx, s, index.Query{Pattern: "TestThisRepository runs " + "against"})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Hits) != 1 || r.Hits[0].Path != "index/index_test.go" || r.Hits[0].Group != index.GroupStringsComments || !r.Hits[0].Test {
		t.Errorf("own comment: %+v", r.Hits)
	}
}
