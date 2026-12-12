package giosurface

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// R100: a panic on a goroutine of the view never ends the host's process.
// Every goroutine this package starts goes through internal/safego (the
// view's goroutine records a panic as its Err, ErrPanic; the others log,
// or, for Main's own window and its quit, end dt as before). This fails on
// any bare `go` statement in the package's own files, whatever their build
// tags (every platform's file is parsed), as embed's
// TestZZHostCrashEmbedGoroutinesAreGuarded does for embed and embed/fyne.
// Files built only for tests (the giosurface_xtest tag) are left out.
func TestEveryGoroutineIsGuarded(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var bare []string
	parsed := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if testOnlyBuild(string(src)) {
			continue
		}
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed++
		ast.Inspect(af, func(n ast.Node) bool {
			if g, ok := n.(*ast.GoStmt); ok {
				bare = append(bare, fset.Position(g.Pos()).String())
			}
			return true
		})
	}
	if parsed < 10 {
		t.Fatalf("only %d files parsed: the test is not looking at the package", parsed)
	}
	if len(bare) > 0 {
		t.Errorf("%d goroutines started without safego (a panic on them ends the host):\n%s", len(bare), strings.Join(bare, "\n"))
	}
}

// testOnlyBuild reports whether the file's build constraint needs the
// giosurface_xtest tag (a helper of the X11 display tests).
func testOnlyBuild(src string) bool {
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "//go:build") {
			return strings.Contains(line, "giosurface_xtest") && !strings.Contains(line, "!giosurface_xtest")
		}
		if strings.HasPrefix(line, "package ") {
			return false
		}
	}
	return false
}
