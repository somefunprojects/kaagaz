package testgit

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Review gitenv3: the Go backstop (scanRepo) looks for exec calls only in
// *_test.go files (and three helper dirs). A test that reaches `go` through a
// non-test package of this module is not seen. scripts/internal/scanload runs
// `go list -e -compiled -export -deps` and scripts/clockscan
// (TestRepoHasNoNewWallClockTests) and scripts/dropcheck (TestRepoHasNoNewDrops)
// run it on this repository. In a checkout whose .git is a directory (the main
// checkout, any clone; Go does not stamp from a worktree's .git file) go list
// stamps VCS for the repo's main packages by running `git status --porcelain`,
// `git log -1` and `git config` under the inherited environment: shown in a
// scratch clone with GIT_DIR pointing at another repository, every call went to
// that repository. Neither package has a TestMain calling ClearInherited.
//
// The promise: every package whose tests import (directly or transitively) a
// non-test package of this module that execs the `go` binary calls
// testgit.ClearInherited() in its TestMain.
func TestZZGitenvRev3TestsReachingGoThroughHelpersClearGitEnv(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	const mod = "github.com/somefunprojects/kaagaz"

	// 1. Non-test packages of the root module that exec the go binary.
	helpers := map[string]bool{}
	clears := map[string]bool{} // import path -> some _test.go has TestMain calling ClearInherited
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if p != root && (n == "refs" || n == "notes" || n == "testdata" || n == "vendor" || n == "node_modules" ||
				strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_")) {
				return filepath.SkipDir
			}
			if p != root {
				if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
					return filepath.SkipDir // another module (cmd/miniharness)
				}
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(p))
		ip := mod
		if rel != "." {
			ip = mod + "/" + filepath.ToSlash(rel)
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			return err
		}
		if strings.HasSuffix(d.Name(), "_test.go") {
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Recv != nil || fd.Name.Name != "TestMain" {
					continue
				}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "ClearInherited" {
						clears[ip] = true
					}
					return true
				})
			}
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Command" && sel.Sel.Name != "CommandContext") {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "exec" {
				return true
			}
			i := 0
			if sel.Sel.Name == "CommandContext" {
				i = 1
			}
			if len(call.Args) <= i {
				return true
			}
			if bl, ok := call.Args[i].(*ast.BasicLit); ok && bl.Kind == token.STRING {
				if s, err := strconv.Unquote(bl.Value); err == nil && s == "go" {
					helpers[ip] = true
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !helpers[mod+"/scripts/internal/scanload"] {
		t.Fatalf("scan found no go-exec helper in scripts/internal/scanload (found %v); the test's own scan is broken", helpers)
	}

	// 2. Test variants of every package and their dependencies.
	cmd := exec.Command("go", "list", "-buildvcs=false", "-test", "-deps=false",
		"-f", `{{if .ForTest}}{{.ForTest}} {{join .Deps " "}}{{end}}`, "./...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	var bad []string
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pkg := fields[0]
		for _, dep := range fields[1:] {
			if helpers[dep] && !clears[pkg] {
				bad = append(bad, pkg+" (tests reach "+strings.TrimPrefix(dep, mod+"/")+", which execs go)")
				break
			}
		}
	}
	slices.Sort(bad)
	bad = slices.Compact(bad)
	if len(bad) > 0 {
		t.Fatalf("packages whose tests run `go` through a helper package, without testgit.ClearInherited() in TestMain "+
			"(go list/build stamps VCS with git under the inherited GIT_DIR):\n%s", strings.Join(bad, "\n"))
	}
}
