package index_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

func allocs(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// TestExcerptBoundedAndRechecked: a hit on a long line carries an excerpt
// (bounded, elided on the cut sides, holding the match) and its line's
// hash; Recheck says same, then moved, then gone by that hash.
func TestExcerptBoundedAndRechecked(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	long := strings.Repeat("é", 1000) + "NEEDLE" + strings.Repeat("y", 5000)
	fixture.Write(t, root, map[string]string{"a.txt": "short NEEDLE\n" + long + "\r\n"})
	s := snap(t, root)
	r, err := index.Text(context.Background(), s, index.Query{Pattern: "NEEDLE"})
	if err != nil || len(r.Hits) != 2 {
		t.Fatalf("%v %v", err, paths(r))
	}
	short, h := r.Hits[0], r.Hits[1]
	if short.Excerpt || short.Text != "short NEEDLE" {
		t.Errorf("short line: %+v", short)
	}
	if !h.Excerpt || h.Line != 2 || h.Col != 2001 || len(h.Text) > index.MaxExcerpt+2*len(index.Elision) ||
		!strings.Contains(h.Text, "NEEDLE") || !strings.HasPrefix(h.Text, index.Elision+"é") || !strings.HasSuffix(h.Text, "y"+index.Elision) {
		t.Errorf("long line hit: line %d col %d excerpt %v text %q", h.Line, h.Col, h.Excerpt, h.Text)
	}
	if c, n := index.Recheck(s, h); c != workspace.CheckSame || n != 2 {
		t.Errorf("recheck %q %d", c, n)
	}
	fixture.Write(t, root, map[string]string{"a.txt": "\n\n" + long + "\n"})
	if c, n := index.Recheck(s, h); c != workspace.CheckMoved || n != 3 {
		t.Errorf("recheck after move %q %d", c, n)
	}
	fixture.Write(t, root, map[string]string{"a.txt": long + "z\n"})
	if c, _ := index.Recheck(s, h); c != workspace.CheckGone {
		t.Errorf("recheck after edit %q", c)
	}
}

// TestLiteralBytes: a literal is matched as bytes; ignoring case on a
// non-UTF-8 literal folds ASCII letters only.
func TestLiteralBytes(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"l.txt": "CAF\xe9\nCAF\xc9\ncafe\n"})
	s := snap(t, root)
	r, err := index.Text(context.Background(), s, index.Query{Pattern: "caf\xe9", IgnoreCase: true})
	if err != nil || len(r.Hits) != 1 || r.Hits[0].Line != 1 {
		t.Fatalf("%v %v", err, paths(r))
	}
	if _, err := index.Text(context.Background(), s, index.Query{Pattern: "caf\xe9", Regexp: true}); err == nil {
		t.Error("a non-UTF-8 regular expression compiled")
	}
}

// TestWorkspaceChangedResult: when the root is replaced after the
// snapshot, every query answers "workspace changed" with no hits.
func TestWorkspaceChangedResult(t *testing.T) {
	tmp := t.TempDir()
	main, sib := filepath.Join(tmp, "main"), filepath.Join(tmp, "sib")
	fixture.MainRepo(t, main)
	fixture.LinkedWorktree(t, main, sib, "sib")
	fixture.Write(t, main, map[string]string{"a.go": "package a\n\nfunc Marker() {}\n"})
	s := snap(t, main)
	if err := os.Rename(main, main+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(sib, main); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, q := range map[string]func() (*index.Result, error){
		"text":        func() (*index.Result, error) { return index.Text(ctx, s, index.Query{Pattern: "Marker"}) },
		"definitions": func() (*index.Result, error) { return index.Definitions(ctx, s, "Marker") },
	} {
		r, err := q()
		if err != nil || !r.Changed || len(r.Hits) != 0 || r.Counts != [index.NumGroups]int{} || r.Notes[0] != index.NoteChanged {
			t.Errorf("%s: err %v result %+v", name, err, r)
		}
	}
	w, err := workspace.Open(ctx, main+".moved")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Refresh(ctx); err != nil {
		t.Fatalf("the moved worktree, opened again: %v", err)
	}
}
