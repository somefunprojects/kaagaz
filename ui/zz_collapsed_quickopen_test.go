package ui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Promise 2 in quick open: a collapsed folder is one row "gen/ (N files,
// untracked)"; enter on it opens it (ListShort.Open, off the UI
// goroutine), quick open stays with "gen/" in the box, and its files are
// listed from the next list; a file row still opens its file.
func TestZZQuickOpenCollapsedFolderRow(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "x\n", "gen/keep.txt": "k\n"})
	var mu sync.Mutex
	var opened []string
	open := false
	why := "untracked gen/ (2100 files) not listed or searched until opened (over 2000 files each)"
	w.SetPaths(func(context.Context, bool) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		if open {
			return []string{"a.go", "gen/d0/f0.txt", "gen/keep.txt"}, nil
		}
		return []string{"a.go", "gen/", "gen/keep.txt"}, &ListShort{Why: why, Folders: map[string]int{"gen": 2100},
			Open: func(_ context.Context, dir string) error {
				mu.Lock()
				defer mu.Unlock()
				opened, open = append(opened, dir), true
				return nil
			}}
	})
	s.quickOpen()
	s.typ("gen")
	s.frame()
	if got := strings.Join(s.c.texts, "|"); !strings.Contains(got, "gen/ (2100 files, untracked)") {
		t.Fatalf("rows %v, painted %q", rows(w), got)
	}
	for selRow(w) != "gen/" {
		if i := slices.Index(rows(w), "gen/"); i < 0 {
			t.Fatalf("no folder row: %v", rows(w))
		}
		s.press(port.KeyDown, 0)
	}
	s.press(port.KeyEnter, 0)
	w.loaders.Wait()
	s.settle()
	w.loaders.Wait()
	s.settle()
	mu.Lock()
	got := slices.Clone(opened)
	mu.Unlock()
	if !slices.Equal(got, []string{"gen"}) || w.inp == nil || w.inp.open == nil || w.inp.ed.Text() != "gen/" {
		t.Fatalf("opened %v, box open %v", got, w.inp != nil && w.inp.open != nil)
	}
	if r := rows(w); !slices.Contains(r, "gen/d0/f0.txt") || slices.Contains(r, "gen/") {
		t.Fatalf("after opening: rows %v", r)
	}
	for selRow(w) != "gen/d0/f0.txt" {
		s.press(port.KeyDown, 0)
	}
	s.press(port.KeyEnter, 0)
	if w.inp != nil && w.inp.open != nil {
		t.Fatal("enter on a file row left quick open open")
	}
}
