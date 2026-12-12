package changeset

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Refresh refuses what it cannot read alone; the caller loads in full.
func TestRefreshRefuses(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.write(".gitignore", "*.log\n")
	r.write("link", "x")
	base := r.commit()
	r.write("a.go", "package a // changed\n")
	ctx := context.Background()
	cs, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	no := func(what string, paths ...string) {
		t.Helper()
		if _, err := cs.Refresh(ctx, paths, nil, nil); !errors.Is(err, ErrNoRefresh) {
			t.Fatalf("%s: refresh %v, want ErrNoRefresh", what, err)
		}
	}
	no("no paths")
	r.write(".gitignore", "*.log\n*.go\n")
	no("an ignore file", ".gitignore")
	no("inside .git", ".git/config")
	no("a path the load did not see", "nothing.go")
	no("not clean", "./a.go")
	no("outside", "../a.go")
	os.Remove(filepath.Join(r.dir, "link"))
	os.Symlink("a.go", filepath.Join(r.dir, "link"))
	no("a file now a symlink", "link")
	os.Remove(filepath.Join(r.dir, "a.go"))
	no("a file deleted since", "a.go")
	r.write("a.go", "package a // again\n")

	// written while it is read: the first read and the recheck disagree
	full := filepath.Join(r.dir, "a.go")
	n := 0
	testHookAfterOpen = func(p string) {
		if p == full && n == 0 {
			n++
			os.WriteFile(full, []byte("package a // written while read\n"), 0o644)
		}
	}
	_, err = cs.Refresh(ctx, []string{"a.go"}, nil, nil)
	testHookAfterOpen = nil
	if !errors.Is(err, ErrNoRefresh) || n != 1 {
		t.Fatalf("a write while it was read: refresh %v (writes %d), want ErrNoRefresh", err, n)
	}

	// a torn change set is loaded again in full, never refreshed
	torn := *cs
	torn.Torn = true
	if _, err := torn.Refresh(ctx, []string{"a.go"}, nil, nil); !errors.Is(err, ErrNoRefresh) {
		t.Fatalf("torn: %v", err)
	}
}

// A base named by a ref that names another commit now (a commit, a
// switch): refused, a load diffs against the new one.
func TestRefreshRefusesAMovedBase(t *testing.T) {
	r := newRepoT(t)
	r.write("a.go", "package a\n")
	r.write("b.go", "package a\n")
	r.commit()
	r.write("a.go", "package a // changed\n")
	ctx := context.Background()
	cs, err := Load(ctx, r.dir, "HEAD", "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Refresh(ctx, []string{"a.go"}, nil, nil); err != nil {
		t.Fatalf("HEAD unmoved: %v", err)
	}
	r.write("b.go", "package a // committed\n")
	r.commit()
	if _, err := cs.Refresh(ctx, []string{"a.go"}, nil, nil); !errors.Is(err, ErrNoRefresh) {
		t.Fatalf("HEAD moved: refresh %v, want ErrNoRefresh", err)
	}
}

// A file renamed to another case: on a volume that folds case it still
// opens under its old spelling, which the walk would not list. Refused.
func TestRefreshRefusesACaseRename(t *testing.T) {
	r := newRepoT(t)
	r.write("d/a.go", "package a\n")
	base := r.commit()
	r.write("d/a.go", "package a // changed\n")
	ctx := context.Background()
	cs, err := Load(ctx, r.dir, base, "", Options{Git: testGit})
	if err != nil {
		t.Fatal(err)
	}
	os.Rename(filepath.Join(r.dir, "d/a.go"), filepath.Join(r.dir, "d/A.go"))
	if _, err := cs.Refresh(ctx, []string{"d/a.go"}, nil, nil); !errors.Is(err, ErrNoRefresh) {
		t.Fatalf("a file renamed to another case: %v, want ErrNoRefresh", err)
	}
	os.Rename(filepath.Join(r.dir, "d/A.go"), filepath.Join(r.dir, "d/a.go"))
	os.Rename(filepath.Join(r.dir, "d"), filepath.Join(r.dir, "D"))
	if _, err := cs.Refresh(ctx, []string{"d/a.go"}, nil, nil); !errors.Is(err, ErrNoRefresh) {
		t.Fatalf("its directory renamed to another case: %v, want ErrNoRefresh", err)
	}
}
