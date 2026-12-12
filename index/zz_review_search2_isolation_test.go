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

// TestZZReviewSearch2NestedRootAfterSnapshot: sub/ was part of the worktree
// when the snapshot was taken (or when the walk listed it); then a .git
// file appears in it (git worktree add / git init over it, or the .git
// lands after the walk listed sub/ and before it read the files). sub/ is
// now another worktree. begin() checks only the root's identity, so the
// query still answers from sub/'s bytes: hits from another worktree, with
// no Changed and no note. R41: never.
func TestZZReviewSearch2NestedRootAfterSnapshot(t *testing.T) {
	tmp := t.TempDir()
	main := filepath.Join(tmp, "main")
	fixture.MainRepo(t, main)
	fixture.Write(t, main, map[string]string{
		"a.go":     "package a\n\nfunc Marker() {}\n",
		"sub/b.go": "package sub\n\nfunc Marker() {}\n",
	})
	fixture.Age(t, main)
	s := snap(t, main)
	// sub becomes a linked worktree of another repository.
	other := filepath.Join(tmp, "other")
	fixture.MainRepo(t, other)
	fixture.LinkedWorktree(t, other, filepath.Join(main, "sub"), "sub")

	check := func(name string, r *index.Result, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, h := range r.Hits {
			if strings.HasPrefix(h.Path, "sub/") {
				t.Errorf("%s: hit %s:%d from sub/, which now holds a .git (another worktree); changed=%v notes=%q", name, h.Path, h.Line, r.Changed, r.Notes)
			}
		}
	}
	r, err := index.Text(context.Background(), s, index.Query{Pattern: "Marker"})
	check("Text", r, err)
	r, err = index.Definitions(context.Background(), s, "Marker")
	check("Definitions", r, err)
	// Recheck already refuses it (guard).
	if c, _ := s.Recheck("sub/b.go", 3, "func Marker() {}"); c != workspace.CheckGone {
		t.Errorf("Recheck of sub/b.go = %q, want gone", c)
	}
}

// TestZZReviewSearch2GuardsHeld: guards for what held. Wrong-case .GIT on
// a case-insensitive volume stops the walk and Recheck; a hard link inside
// the root to a sibling worktree's file is this root's content (R41); a
// root opened through a symlink keeps its realpath when the link is
// repointed at a sibling; one blob at a .go and a .txt path gets each
// path's class; Definitions over two worktrees with the same package path
// name only the snapshot's own paths.
func TestZZReviewSearch2GuardsHeld(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	main := filepath.Join(tmp, "main")
	sib := filepath.Join(tmp, "sib")
	fixture.MainRepo(t, main)
	fixture.LinkedWorktree(t, main, sib, "sib")
	body := "package p\n\n// Marker here\nfunc Marker() {}\n"
	fixture.Write(t, main, map[string]string{"p/a.go": body, "p/a.txt": body, "up/x.go": "package up\n\nfunc Up() {}\n"})
	fixture.Write(t, sib, map[string]string{"p/a.go": body, "sibonly.go": "package p\n\nfunc Marker() {}\n"})
	if err := os.Link(filepath.Join(sib, "sibonly.go"), filepath.Join(main, "hard.go")); err != nil {
		t.Fatal(err)
	}
	fixture.Age(t, main)

	link := filepath.Join(tmp, "link")
	if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.Open(ctx, link)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sib, link); err != nil {
		t.Fatal(err)
	}
	s, err := w.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Files["sibonly.go"]; ok {
		t.Errorf("root opened through a repointed symlink walked the sibling")
	}
	if _, ok := s.Files["hard.go"]; !ok {
		t.Errorf("hard link inside the root missing: %v", s.Paths())
	}
	r, err := index.Definitions(ctx, s, "p.Marker")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range r.Hits {
		if h.Path != "p/a.go" && h.Path != "hard.go" {
			t.Errorf("definition at %s", h.Path)
		}
	}
	r, err = index.Text(ctx, s, index.Query{Pattern: "Marker"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range r.Hits {
		if h.Path == "p/a.txt" && h.Group != index.GroupCode {
			t.Errorf("a.txt hit in %v; same blob as a.go, but no classifier for .txt", h.Group)
		}
		if h.Path == "p/a.go" && h.Line == 3 && h.Group != index.GroupStringsComments {
			t.Errorf("a.go comment hit in %v", h.Group)
		}
	}
	// Wrong-case .GIT added to up/ after the snapshot.
	fixture.Write(t, main, map[string]string{"up/.GIT/HEAD": "ref: refs/heads/main\n"})
	if _, err := os.Stat(filepath.Join(main, "up", ".git")); err != nil {
		return // a disk that keeps case: .GIT is a plain folder, as git takes it
	}
	if c, _ := s.Recheck("up/x.go", 3, "func Up() {}"); c != workspace.CheckGone {
		t.Errorf("Recheck through a dir holding .GIT = %q", c)
	}
	s2, err := w.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Files["up/x.go"]; ok {
		t.Errorf("walk entered a dir holding .GIT")
	}
}
