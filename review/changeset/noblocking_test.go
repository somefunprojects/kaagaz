package changeset

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type truthDir struct {
	short string
	dir   string
}

func scanBlockingOpens(dirs []truthDir, allowed map[string]bool) ([]string, error) {
	banned := map[string]bool{
		"ReadFile":   true,
		"Open":       true,
		"OpenFile":   true,
		"WriteFile":  true,
		"Create":     true,
		"ReadDir":    true,
		"CreateTemp": true,
		"OpenInRoot": true,
	}
	var violations []string
	for _, d := range dirs {
		names, err := filepath.Glob(filepath.Join(d.dir, "*.go"))
		if err != nil {
			return nil, fmt.Errorf("glob %s (%s): %w", d.short, d.dir, err)
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("glob %s (%s) matched 0 files", d.short, d.dir)
		}
		scanned := 0
		for _, n := range names {
			if strings.HasSuffix(n, "_test.go") {
				continue
			}
			scanned++
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, n, nil, 0)
			if err != nil {
				return nil, err
			}
			for _, decl := range f.Decls {
				key := d.short + "/" + filepath.Base(n) + ":<pkg>"
				if fd, ok := decl.(*ast.FuncDecl); ok {
					key = d.short + "/" + filepath.Base(n) + ":" + fd.Name.Name
				}
				ast.Inspect(decl, func(x ast.Node) bool {
					sel, ok := x.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					pkg, ok := sel.X.(*ast.Ident)
					if !ok || (pkg.Name != "os" && pkg.Name != "ioutil" && pkg.Name != "syscall" && pkg.Name != "unix") {
						return true
					}
					if banned[sel.Sel.Name] || pkg.Name == "ioutil" || (pkg.Name != "os" && sel.Sel.Name == "Open") {
						if !allowed[key] {
							violations = append(violations, fmt.Sprintf(
								"%s: %s.%s in %s: read through gitobj.ReadRegular (no FIFO, device or socket; non-blocking; bounded)",
								fset.Position(sel.Pos()), pkg.Name, sel.Sel.Name, key,
							))
						}
					}
					return true
				})
			}
		}
		if scanned == 0 {
			return nil, fmt.Errorf("%s (%s) had 0 non-test .go files", d.short, d.dir)
		}
	}
	return violations, nil
}

// TestNoBlockingOpenOnTheTruthPath: no package on the truth path opens a
// file except through gitobj.OpenRegular/OpenDir/ReadRegular or a create
// that cannot open an existing file (O_EXCL, CreateTemp). Each remaining
// os.OpenFile/CreateTemp is listed here with why it cannot block.
func TestNoBlockingOpenOnTheTruthPath(t *testing.T) {
	allowed := map[string]bool{
		"gitobj/dir.go:OpenRegular":             true, // O_NONBLOCK|O_NOFOLLOW, fstat
		"gitobj/dir.go:OpenDir":                 true, // O_NONBLOCK|O_NOFOLLOW, fstat
		"gitobj/dir.go:List":                    true, // O_NONBLOCK, fstat
		"changeset/snapshot.go:writeFileAtomic": true, // CreateTemp (snapshot manifest and blobs, in the state directory)
	}
	dirs := []truthDir{
		{short: "changeset", dir: "."},
		{short: "ledger", dir: filepath.Join("..", "ledger")},
		{short: "gitobj", dir: filepath.Join("..", "gitobj")},
	}
	violations, err := scanBlockingOpens(dirs, allowed)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

func TestNoBlockingOpenOnTheTruthPathCatchesViolation(t *testing.T) {
	tmp := t.TempDir()
	bad := filepath.Join(tmp, "bad.go")
	if err := os.WriteFile(bad, []byte("package bad\nimport \"os\"\nfunc f() { _, _ = os.Open(\"x\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	violations, err := scanBlockingOpens([]truthDir{{short: "bad", dir: tmp}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) != 1 || !strings.Contains(violations[0], "os.Open in bad/bad.go:f") {
		t.Fatalf("expected 1 os.Open violation, got %v", violations)
	}
}
