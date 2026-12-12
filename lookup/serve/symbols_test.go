package serve

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/ui"
)

func TestLookupsSymbolsWorktreeSubdirAndFolder(t *testing.T) {
	ctx := context.Background()

	// 1. Git worktree + subdirectory root.
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "top.go"), []byte("package top\nfunc TopSecret() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "sub", "inner.go"), []byte("package sub\nfunc InnerFunc() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, syms, _, h, err := lookupsAll(filepath.Join(repo, "sub"), "", nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()

	res, err := syms(ctx, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Symbols) != 1 || res.Symbols[0].Name != "InnerFunc" || res.Symbols[0].Path != "inner.go" {
		t.Fatalf("subdir symbols = %+v, want only inner.go:InnerFunc", res.Symbols)
	}

	// 2. Plain folder outside git.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plain.go"), []byte("package plain\nfunc PlainFunc() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, fsyms, _, fh, err := lookupsAll(dir, "", nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Release()

	fres, err := fsyms(ctx, "Plain", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(fres.Symbols) != 1 || fres.Symbols[0].Name != "PlainFunc" || fres.Symbols[0].Path != "plain.go" {
		t.Fatalf("folder symbols = %+v", fres.Symbols)
	}

	var _ ui.SymbolsFunc = fsyms
}
