package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspace(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"b.go", "a.go", "README.md", ".hidden"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, file, err := workspace(dir)
	if err != nil || root != dir || file != filepath.Join(dir, "README.md") {
		t.Fatalf("dir: %q %q %v", root, file, err)
	}
	root, file, err = workspace(filepath.Join(dir, "b.go"))
	if err != nil || root != dir || file != filepath.Join(dir, "b.go") {
		t.Fatalf("file: %q %q %v", root, file, err)
	}
	os.Remove(filepath.Join(dir, "README.md"))
	if f := firstFile(dir); f != filepath.Join(dir, "a.go") {
		t.Fatalf("first file %q", f)
	}
	if _, _, err := workspace(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a missing path was taken")
	}
}
