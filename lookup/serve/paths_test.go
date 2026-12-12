package serve

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

// Quick open's file list: the root's files named from it, from the last
// snapshot; a fresh ask within 5 s of a walk gives nothing newer.
func TestQuickOpenPathsUseTheLastSnapshot(t *testing.T) {
	top := t.TempDir()
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	for _, p := range []string{"top.go", "sub/a.go", "sub/d/b.go"} {
		os.MkdirAll(filepath.Join(top, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(top, p), []byte("package x\n"), 0o644)
	}
	_, paths, h, err := lookups(filepath.Join(top, "sub"), "", nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	for i, fresh := range []bool{false, false, true} {
		ps, err := paths(context.Background(), fresh)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"a.go", "d/b.go"}; i < 2 && !slices.Equal(ps, want) || i == 2 && ps != nil {
			t.Fatalf("ask %d (fresh %v): %v", i, fresh, ps)
		}
	}
}
