package serve

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// Reviewer (rev-h12): a folder's lookups, attacked.

func revh12Paths(res wire.LookupResult) []string {
	var got []string
	for _, g := range res.Groups {
		for _, x := range g.Hits {
			got = append(got, x.Path)
		}
	}
	slices.Sort(got)
	return got
}

// A symlinked root (with a space in its name) lists and searches its
// target's files, named from the root; two editors on overlapping folders
// each list their own.
func TestZZRevH12SymlinkAndOverlap(t *testing.T) {
	root, ran := notesFolder(t, map[string]string{
		"a.md":         "needle a\n",
		"sub dir/b.md": "needle b\n",
	})
	link := filepath.Join(t.TempDir(), "my notes")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, c := range []struct {
		root  string
		paths []string
		hits  []string
	}{
		{link, []string{"a.md", "sub dir/b.md"}, []string{"a.md", "sub dir/b.md"}},
		{root, []string{"a.md", "sub dir/b.md"}, []string{"a.md", "sub dir/b.md"}},
		{filepath.Join(root, "sub dir"), []string{"b.md"}, []string{"b.md"}},
	} {
		l, paths, h, err := lookups(c.root, "", nil, Options{Mode: front.ModeGopls})
		if err != nil {
			t.Fatalf("%s: %v", c.root, err)
		}
		ps, err := paths(ctx, false)
		if err != nil || !slices.Equal(ps, c.paths) {
			t.Errorf("%s: paths %q %v", c.root, ps, err)
		}
		res, err := l.Search(ctx, wire.SearchRequest{Pattern: "needle"})
		if got := revh12Paths(res); err != nil || !slices.Equal(got, c.hits) {
			t.Errorf("%s: search hits %q %v", c.root, got, err)
		}
		h.Release()
	}
	if r := ran(); len(r) != 0 {
		t.Fatalf("ran %v", r)
	}
}

// Release while a walk and a search are under way: both return (no hang,
// no panic), and nothing of gopls runs.
func TestZZRevH12ReleaseDuringWalk(t *testing.T) {
	files := map[string]string{}
	for i := range 3000 {
		files[fmt.Sprintf("d%02d/f%04d.md", i%40, i)] = "needle line\n"
	}
	root, ran := notesFolder(t, files)
	l, paths, h, err := lookups(root, "", func() []ui.Unsaved { return nil }, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); paths(context.Background(), true) }()
	go func() { defer wg.Done(); l.Search(context.Background(), wire.SearchRequest{Pattern: "needle"}) }()
	time.Sleep(time.Millisecond)
	h.Release()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("a walk or a search did not return after Release")
	}
	if r := ran(); len(r) != 0 {
		t.Fatalf("ran %v", r)
	}
}
