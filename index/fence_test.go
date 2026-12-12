package index_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/internal/fixture"
)

// TestTextAllocBoundedAllModes: every search mode streams its matches and
// keeps at most Limit hits per group. 256 Ki matches with Limit 10: the
// literal modes allocate a constant (no allocation per match; the
// non-UTF-8 literal ignoring case lowers the file into one reused buffer);
// a regular expression allocates regexp's 16-byte result per match, freed
// at once (a Doubt in DECISIONS.md), bounded here at 48 bytes per match.
func TestTextAllocBoundedAllModes(t *testing.T) {
	const n = 256 << 10
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"a.txt": strings.Repeat(strings.Repeat("a", 99)+"\n", n/100)})
	s := snap(t, root)
	want := (n / 100) * 99
	for _, c := range []struct {
		q     index.Query
		bound uint64
	}{
		{index.Query{Pattern: "a", Limit: 10}, 1 << 20},
		{index.Query{Pattern: "A", IgnoreCase: true, Limit: 10}, 1 << 20},
		{index.Query{Pattern: "K", IgnoreCase: true, Limit: 10}, 1 << 20},
		{index.Query{Pattern: "A\xff", IgnoreCase: true, Limit: 10}, 2 << 20},
		{index.Query{Pattern: "a", Regexp: true, Limit: 10}, 1<<20 + 48*uint64(want)},
		{index.Query{Pattern: `\ba|a`, Regexp: true, IgnoreCase: true, Limit: 10}, 1<<20 + 48*uint64(want)},
	} {
		var r *index.Result
		a := allocs(func() {
			var err error
			if r, err = index.Text(context.Background(), s, c.q); err != nil {
				t.Fatal(err)
			}
		})
		wantN := want
		if c.q.Pattern == "K" || c.q.Pattern == "A\xff" {
			wantN = 0
		}
		if r.Counts[index.GroupCode] != wantN || len(r.Hits) != min(10, wantN) {
			t.Errorf("%+v: counts %v hits %d, want %d", c.q, r.Counts, len(r.Hits), wantN)
		}
		if c.q.Regexp && raceEnabled {
			continue
		}
		if a > c.bound {
			t.Errorf("%+v: allocated %d bytes, bound %d", c.q, a, c.bound)
		}
	}
}

// TestBoundaryMovedSaysChanged: the fence's three outcomes. A query whose
// hits lie in a directory that gained a .git after the snapshot answers
// Changed, no hits, a note naming the directory; a nested root that lost
// its .git answers Changed too (its files are this worktree's now, and
// unsearched until a refresh); an untouched tree answers normally, and a
// refresh answers from the new boundary.
func TestBoundaryMovedSaysChanged(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	main := filepath.Join(tmp, "main")
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{
		"a.go":           "package a\n\nfunc Marker() {}\n",
		"x/y/b.go":       "package y\n\nfunc Marker() {}\n",
		"nest/.git/HEAD": "ref: refs/heads/main\n",
		"nest/c.go":      "package c\n\nfunc Marker() {}\n",
		"other/d.txt":    "Marker\n",
	})
	fixture.Age(t, main)
	s := snap(t, main)
	r, err := index.Text(ctx, s, index.Query{Pattern: "Marker"})
	if err != nil || r.Changed || len(r.Hits) != 3 {
		t.Fatalf("before: err %v changed %v hits %v", err, r.Changed, paths(r))
	}

	// x/ (an ancestor of a hit) gains a .git file.
	fixture.Write(t, main, map[string]string{"x/.git": "gitdir: /nowhere\n"})
	for name, q := range map[string]func() (*index.Result, error){
		"Text":        func() (*index.Result, error) { return index.Text(ctx, s, index.Query{Pattern: "Marker"}) },
		"Definitions": func() (*index.Result, error) { return index.Definitions(ctx, s, "Marker") },
	} {
		r, err := q()
		if err != nil {
			t.Fatal(err)
		}
		if !r.Changed || len(r.Hits) != 0 || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "x now holds a .git") {
			t.Errorf("%s: changed %v hits %v notes %q", name, r.Changed, paths(r), r.Notes)
		}
	}
	if err := os.Remove(filepath.Join(main, "x", ".git")); err != nil {
		t.Fatal(err)
	}
	if r, _ := index.Text(ctx, s, index.Query{Pattern: "Marker"}); r.Changed || len(r.Hits) != 3 {
		t.Errorf("after removing x/.git: changed %v hits %v", r.Changed, paths(r))
	}

	// nest/ loses its .git.
	if err := os.RemoveAll(filepath.Join(main, "nest", ".git")); err != nil {
		t.Fatal(err)
	}
	r, _ = index.Text(ctx, s, index.Query{Pattern: "Marker"})
	if !r.Changed || len(r.Hits) != 0 || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "nest no longer holds a .git") {
		t.Errorf("nest lost .git: changed %v hits %v notes %q", r.Changed, paths(r), r.Notes)
	}
	s2 := snap(t, main)
	if r, _ := index.Text(ctx, s2, index.Query{Pattern: "Marker"}); r.Changed || len(r.Hits) != 4 {
		t.Errorf("after refresh: changed %v hits %v", r.Changed, paths(r))
	}
}

// TestFenceRegistry (ruling B-c): a directory the repository's worktree
// registry names under the root is another worktree, .git or not. The
// fence answers Changed when the registry gains an entry over a directory
// with hits, and when a directory the walk stopped at for its registry
// entry alone is no longer registered.
func TestFenceRegistry(t *testing.T) {
	ctx := context.Background()
	main := filepath.Join(t.TempDir(), "main")
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{"a.go": "// Marker\n", "w/b.go": "// Marker\n"})
	fixture.Age(t, main)
	reg := func(name, wt string) {
		fixture.Write(t, filepath.Join(main, ".git", "worktrees", name), map[string]string{
			"commondir": "../..\n", "gitdir": filepath.Join(main, wt, ".git") + "\n"})
	}
	s := snap(t, main)
	reg("w", "w") // registered, no .git: a worktree add midway, or a removal
	r, _ := index.Text(ctx, s, index.Query{Pattern: "Marker"})
	if !r.Changed || len(r.Hits) != 0 || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "w now holds a .git or is a registered worktree") {
		t.Errorf("registry gained w: changed %v hits %v notes %q", r.Changed, paths(r), r.Notes)
	}
	reg("self", "") // the root itself is ours
	s = snap(t, main)
	if r, _ := index.Text(ctx, s, index.Query{Pattern: "Marker"}); r.Changed || len(r.Hits) != 1 || r.Hits[0].Path != "a.go" {
		t.Errorf("w registered: changed %v hits %v", r.Changed, paths(r))
	}
	if err := os.RemoveAll(filepath.Join(main, ".git", "worktrees", "w")); err != nil {
		t.Fatal(err)
	}
	r, _ = index.Text(ctx, s, index.Query{Pattern: "Marker"})
	if !r.Changed || len(r.Hits) != 0 || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "w no longer holds a .git and is not a registered worktree") {
		t.Errorf("registry lost w: changed %v hits %v notes %q", r.Changed, paths(r), r.Notes)
	}
}
