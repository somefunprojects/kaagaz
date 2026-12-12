package testrig

// Rig review (2026-11-20). HOLE: scripts/check fast is "go test -short",
// and -short skips 184 tests without a word in the table or CHECK.md. In
// cmd/dtreview 34 of 47 tests skip ("builds git repositories"), in
// review/changeset 57 of 83: the package line still says "ok". Proved by a
// mutation: cmd/dtreview's exit status for "something could not be
// examined" changed from 1 to 0 (ruling R16) and the fast tier stayed green
// in cmd/dtreview.
//
// The test reads the test sources: a package where more than half of the
// top-level tests leave at once under -short is not covered by the fast
// tier, whatever its "ok" says. It fails until such packages keep a fast
// core (or scripts/check prints the skip count per package and stops
// calling them ok).

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// mentionsShortSkip reports whether n holds both testing.Short() and a
// Skip call: "if testing.Short() { t.Skip(...) }" in any spelling.
func mentionsShortSkip(n ast.Node) bool {
	short, skip := false, false
	ast.Inspect(n, func(x ast.Node) bool {
		c, ok := x.(*ast.CallExpr)
		if !ok {
			return true
		}
		if s, ok := c.Fun.(*ast.SelectorExpr); ok {
			if id, ok := s.X.(*ast.Ident); ok && id.Name == "testing" && s.Sel.Name == "Short" {
				short = true
			}
			if strings.HasPrefix(s.Sel.Name, "Skip") {
				skip = true
			}
		}
		return true
	})
	return short && skip
}

func TestZZRigReviewShortDoesNotSkipMostOfAPackage(t *testing.T) {
	root := ".."
	type count struct{ tests, skipped int }
	pkgs := map[string]*count{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if p != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "refs") {
			return filepath.SkipDir
		}
		if p != root {
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir // a module of its own: go test ./... does not go there at all
			}
		}
		files, _ := filepath.Glob(filepath.Join(p, "*_test.go"))
		if len(files) == 0 {
			return nil
		}
		fset := token.NewFileSet()
		var decls []*ast.FuncDecl
		for _, f := range files {
			af, err := parser.ParseFile(fset, f, nil, parser.SkipObjectResolution)
			if err != nil {
				continue
			}
			for _, dcl := range af.Decls {
				if fd, ok := dcl.(*ast.FuncDecl); ok && fd.Body != nil {
					decls = append(decls, fd)
				}
			}
		}
		// helpers that skip under -short (needGit(t) and the like)
		skippers := map[string]bool{}
		for _, fd := range decls {
			if fd.Recv == nil && !strings.HasPrefix(fd.Name.Name, "Test") && mentionsShortSkip(fd.Body) {
				skippers[fd.Name.Name] = true
			}
		}
		c := &count{}
		for _, fd := range decls {
			if fd.Recv != nil || !strings.HasPrefix(fd.Name.Name, "Test") || fd.Name.Name == "TestMain" {
				continue
			}
			c.tests++
			// only statements of the body itself: a skip inside a subtest
			// or a loop is not the whole test leaving
			for _, st := range fd.Body.List {
				gone := false
				switch s := st.(type) {
				case *ast.IfStmt:
					gone = mentionsShortSkip(s)
				case *ast.ExprStmt:
					if call, ok := s.X.(*ast.CallExpr); ok {
						if id, ok := call.Fun.(*ast.Ident); ok && skippers[id.Name] {
							gone = true
						}
					}
				case *ast.AssignStmt:
					for _, rhs := range s.Rhs {
						if call, ok := rhs.(*ast.CallExpr); ok {
							if id, ok := call.Fun.(*ast.Ident); ok && skippers[id.Name] {
								gone = true
							}
						}
					}
				}
				if gone {
					c.skipped++
					break
				}
			}
		}
		rel, _ := filepath.Rel(root, p)
		pkgs[rel] = c
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	total := 0
	for n, c := range pkgs {
		names = append(names, n)
		total += c.skipped
	}
	sort.Strings(names)
	for _, n := range names {
		c := pkgs[n]
		if c.tests >= 8 && c.skipped*2 > c.tests {
			t.Errorf("%s: %d of %d tests leave at once under -short: scripts/check fast says ok and has run less than half of it", n, c.skipped, c.tests)
		}
	}
	t.Logf("%d top-level tests leave at once under -short, in %d packages", total, len(names))
}
