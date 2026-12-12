package fyneembed

// The programs in embed/README.md and embed/INTEGRATE.md are what a host
// developer copies. This test takes every Go block there that is a whole
// file (it starts with "package", or with "import" and declares a func),
// builds and vets them in a module of their own against this checkout,
// offline (GOPROXY=off: the module cache this package's own build filled),
// and then type-checks them to hold them to R95: no call of Close or
// Sleep (Editor's or Pane's) may drop its error, since a refused Close
// (ErrUnsaved) closes nothing and a host that quits anyway loses the
// person's text.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// docProgram is one whole-file Go block of a doc.
type docProgram struct {
	name string // "README.md:58", the block's opening fence
	src  string
}

// docPrograms returns the whole-file Go blocks of the doc at path.
func docPrograms(t *testing.T, path string) []docProgram {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []docProgram
	var cur []string
	in, at := false, 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		switch {
		case !in && strings.TrimSpace(line) == "```go":
			in, at, cur = true, n, nil
		case in && strings.TrimSpace(line) == "```":
			in = false
			src := strings.Join(cur, "\n") + "\n"
			first := strings.TrimSpace(src)
			switch {
			case strings.HasPrefix(first, "package "):
			case strings.HasPrefix(first, "import") && regexp.MustCompile(`(?m)^func `).MatchString(src):
				src = "package snippet\n\n" + src
			default:
				continue // a fragment: statements, not a file
			}
			out = append(out, docProgram{name: fmt.Sprintf("%s:%d", filepath.Base(path), at), src: src})
		case in:
			cur = append(cur, line)
		}
	}
	return out
}

func TestDocProgramsBuildAndCheckClose(t *testing.T) {
	gocmd, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command on PATH")
	}
	here, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Dir(filepath.Dir(here)) // embed/fyne -> the checkout
	var progs []docProgram
	for _, doc := range []string{"README.md", "INTEGRATE.md"} {
		progs = append(progs, docPrograms(t, filepath.Join(repo, "embed", doc))...)
	}
	// The ones a host copies first must be found: a doc edit that hides
	// them from this test fails it rather than passing it empty.
	var readmeMain, integrateMain bool
	for _, p := range progs {
		main := strings.HasPrefix(p.src, "package main")
		readmeMain = readmeMain || main && strings.HasPrefix(p.name, "README.md:")
		integrateMain = integrateMain || main && strings.HasPrefix(p.name, "INTEGRATE.md:")
	}
	if !readmeMain || !integrateMain {
		t.Fatalf("whole programs found: %v; want README.md's quick start and INTEGRATE.md's smallest program", names(progs))
	}

	// One module: this package's go.mod (every requirement it needs) and
	// go.sum, both kaagaz modules replaced by this checkout.
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	gomod := regexp.MustCompile(`(?m)^module .*$`).ReplaceAllString(string(mod), "module example.com/docprograms")
	gomod = regexp.MustCompile(`(?m)^replace .*$`).ReplaceAllString(gomod, "")
	gomod += fmt.Sprintf("\nrequire github.com/somefunprojects/kaagaz/embed/fyne v0.0.0\n\nreplace (\n\tgithub.com/somefunprojects/kaagaz => %s\n\tgithub.com/somefunprojects/kaagaz/embed/fyne => %s\n)\n",
		strconvQuote(repo), strconvQuote(here))
	dir := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", gomod)
	write("go.sum", string(sum))
	pkgDir := map[string]docProgram{}
	for i, p := range progs {
		d := fmt.Sprintf("p%d", i)
		write(filepath.Join(d, "main.go"), p.src)
		pkgDir["example.com/docprograms/"+d] = p
	}

	run := func(args ...string) []byte {
		t.Helper()
		if runtime.GOOS == "linux" {
			args = append(args[:1:1], append([]string{"-tags", "nowayland"}, args[1:]...)...)
		}
		cmd := exec.Command(gocmd, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOFLAGS=-mod=mod")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go %s: %v\n%s\nthe programs: %v", strings.Join(args, " "), err, stderr.String(), names(progs))
		}
		return out
	}
	run("vet", "./...")
	t.Logf("built and vetted: %v", names(progs))

	// Export data for every package the programs import, for go/types.
	type listed struct {
		ImportPath string
		Export     string
	}
	exports := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(run("list", "-export", "-deps", "-json=ImportPath,Export", "./...")))
	for {
		var l listed
		if err := dec.Decode(&l); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		exports[l.ImportPath] = l.Export
	}

	for path, p := range pkgDir {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(dir, strings.TrimPrefix(path, "example.com/docprograms/"), "main.go"), p.src, 0)
		if err != nil {
			t.Fatalf("%s: %v", p.name, err)
		}
		imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
			e, ok := exports[path]
			if !ok || e == "" {
				return nil, fmt.Errorf("no export data for %s", path)
			}
			return os.Open(e)
		})
		info := &types.Info{Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
		if _, err := (&types.Config{Importer: imp}).Check(path, fset, []*ast.File{f}, info); err != nil {
			t.Fatalf("%s: type check: %v", p.name, err)
		}
		for _, bad := range droppedCloseErrors(fset, f, info) {
			t.Errorf("%s (block line %s): the error of %s is dropped. R95: Close and Sleep refuse (ErrUnsaved, ErrNotAsleep) and close nothing while a file is not clean; check it, never quit past it",
				p.name, bad.where, bad.call)
		}
	}
}

type droppedCall struct{ where, call string }

// droppedCloseErrors finds the calls of embed.Editor's or Pane's Close or
// Sleep whose error goes nowhere: a statement of its own (also go and
// defer), or assigned to _.
func droppedCloseErrors(fset *token.FileSet, f *ast.File, info *types.Info) []droppedCall {
	closer := func(e ast.Expr) (string, bool) {
		call, ok := ast.Unparen(e).(*ast.CallExpr)
		if !ok {
			return "", false
		}
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Close" && sel.Sel.Name != "Sleep" {
			return "", false
		}
		s := info.Selections[sel]
		if s == nil {
			return "", false
		}
		recv := types.TypeString(s.Recv(), nil)
		if recv != "*github.com/somefunprojects/kaagaz/embed.Editor" && recv != "*github.com/somefunprojects/kaagaz/embed/fyne.Pane" {
			return "", false
		}
		return recv[strings.LastIndex(recv, "/")+1:] + "." + sel.Sel.Name, true
	}
	var out []droppedCall
	add := func(e ast.Expr) {
		if name, ok := closer(e); ok {
			out = append(out, droppedCall{where: fmt.Sprint(fset.Position(e.Pos()).Line), call: name})
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ExprStmt:
			add(n.X)
		case *ast.GoStmt:
			add(n.Call)
		case *ast.DeferStmt:
			add(n.Call)
		case *ast.AssignStmt:
			if len(n.Lhs) == 1 && len(n.Rhs) == 1 {
				if id, ok := n.Lhs[0].(*ast.Ident); ok && id.Name == "_" {
					add(n.Rhs[0])
				}
			}
		}
		return true
	})
	return out
}

func names(ps []docProgram) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.name)
	}
	return out
}

// strconvQuote quotes a path for go.mod when it needs it.
func strconvQuote(p string) string {
	if strings.ContainsAny(p, " \t\"'`") {
		b, _ := json.Marshal(p)
		return string(b)
	}
	return p
}
