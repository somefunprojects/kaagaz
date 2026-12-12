package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Class: honest delivery state per route / no dead end. After a batch is
// handed over on the text route, textsink holds the session's next batch
// until a human calls textsink.Port.Taken ("waiting for you to say the
// previous batch was taken"). Nothing in the editor's UI or commands calls
// Taken, so the human is told to do something there is no way to do, and
// every later batch to that terminal or the clipboard waits forever (only a
// restart, which loses the hold, releases it).
func TestZZReviewRoutesSomethingCallsTaken(t *testing.T) {
	found := ""
	for _, dir := range []string{".", "../cmd"} {
		_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return nil
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Taken" {
						found = path
					}
				}
				return true
			})
			return nil
		})
	}
	if found == "" {
		t.Fatal("no code in ui/ or cmd/ calls Taken: a text-route session stays 'waiting for you to say the previous batch was taken' with no way to say it")
	}
}
