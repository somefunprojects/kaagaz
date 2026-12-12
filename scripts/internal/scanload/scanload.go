// Package scanload type-checks every package of the Go modules under a directory, for the
// scans of scripts/ (dropcheck, clockscan): `go list -test -export -deps`, then go/types
// against the compiler's export data (the approach of embed/fyne
// TestDocProgramsBuildAndCheckClose). Packages are visited dependencies first, so a scan
// can build a summary of each function from the packages it imports.
//
// Test files are in the package they test (its "[p.test]" variant) or in its external
// test package; cgo's generated files are read from the build cache and positions point
// back at the original files (//line). Files that `go list` leaves out for the host's
// operating system are seen by a second run for each other OS (cgo off, only for packages
// that have such files); what that run cannot compile is counted, not hidden.
package scanload

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Pkg is one type-checked package as `go list` names it.
type Pkg struct {
	ImportPath string // as listed: "p", "p [p.test]", "p_test [p.test]"
	Path       string // ImportPath without the variant
	Dir        string
	GOOS       string
	IsTest     bool // a test variant or an external test package
	Fset       *token.FileSet
	Files      []*ast.File
	Info       *types.Info
	Types      *types.Package
	Errs       []string // type errors; Info is partial when there are some
}

// Loader scans modules. Fill Tests, then call Module for each one.
type Loader struct {
	Tests bool
	// Exports maps the import path of every non-variant package seen to its export data.
	Exports map[string]string
	// Problems are the things a scan could not look at: a package that does not load, type
	// errors, the files of another OS that do not compile with cgo off.
	Problems []string
	// CrossProblems counts, per other OS, the packages that could not be checked for it.
	CrossProblems map[string]int
	Packages      int
}

func New(tests bool) *Loader {
	return &Loader{Tests: tests, Exports: map[string]string{}, CrossProblems: map[string]int{}}
}

// SkipDir reports the directories no scan enters: other people's code (refs), test data
// (which holds copies of repositories), and hidden or vendored trees.
func SkipDir(name string) bool {
	return name == "refs" || name == "testdata" || name == "node_modules" || name == "vendor" ||
		strings.HasPrefix(name, ".") && name != "." || strings.HasPrefix(name, "_")
}

// Modules lists the directories under root that hold a go.mod.
func Modules(root string) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && SkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "go.mod" {
			out = append(out, filepath.Dir(p))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

type listPkg struct {
	ImportPath      string
	Dir             string
	ForTest         string
	DepOnly         bool
	Export          string
	CompiledGoFiles []string
	IgnoredGoFiles  []string
	ImportMap       map[string]string
	Error           *struct{ Err string }
}

func base(importPath string) string {
	if i := strings.Index(importPath, " ["); i >= 0 {
		return importPath[:i]
	}
	return importPath
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

var otherOS = []string{"linux", "darwin", "windows"}

// Module visits the packages of the module at dir: for the host's OS, then, for each other
// OS, the packages that have files the host run left out.
func (l *Loader) Module(dir string, visit func(*Pkg)) {
	ignored := l.run(dir, runtime.GOOS, []string{"./..."}, visit, true)
	if len(ignored) == 0 {
		return
	}
	for _, goos := range otherOS {
		if goos == runtime.GOOS {
			continue
		}
		l.run(dir, goos, ignored, visit, false)
	}
}

// run lists patterns for goos and visits the packages. It returns the import paths of the
// packages (not variants) that have files left out.
func (l *Loader) run(dir, goos string, patterns []string, visit func(*Pkg), host bool) []string {
	args := []string{"list", "-e", "-compiled", "-export", "-deps", "-json=ImportPath,Dir,ForTest,DepOnly,Export,CompiledGoFiles,IgnoredGoFiles,ImportMap,Error"}
	if l.Tests {
		args = append(args[:1:1], append([]string{"-test"}, args[1:]...)...)
	}
	cmd := exec.Command("go", append(args, patterns...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PWD="+dir) // cmd.Dir alone leaves a stale PWD, and go then names the real path
	if !host {
		cmd.Env = append(cmd.Env, "GOOS="+goos, "CGO_ENABLED=0")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		l.problem(host, goos, fmt.Sprintf("%s: go list failed: %v: %s", dir, err, firstLine(stderr.String())))
		return nil
	}
	var all []listPkg
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			l.problem(host, goos, fmt.Sprintf("%s: go list output: %v", dir, err))
			break
		}
		all = append(all, p)
		if host && p.ForTest == "" && p.Export != "" && !strings.Contains(p.ImportPath, " [") {
			l.Exports[p.ImportPath] = p.Export
		}
	}
	// a package with a test variant is visited as the variant (a superset of its files)
	hasVariant := map[string]bool{}
	for _, p := range all {
		if p.ForTest != "" && !strings.HasSuffix(p.ImportPath, "_test ["+p.ForTest+".test]") {
			hasVariant[p.ForTest] = true
		}
	}
	exportOf := map[string]string{}
	for _, p := range all {
		exportOf[p.ImportPath] = p.Export
	}
	var withIgnored []string
	seenIgnored := map[string]bool{}
	for _, p := range all {
		if p.DepOnly || strings.HasSuffix(base(p.ImportPath), ".test") {
			continue
		}
		if len(p.IgnoredGoFiles) > 0 && !seenIgnored[base(p.ImportPath)] && !strings.HasSuffix(base(p.ImportPath), "_test") {
			seenIgnored[base(p.ImportPath)] = true
			withIgnored = append(withIgnored, base(p.ImportPath))
		}
		if p.ForTest == "" && hasVariant[p.ImportPath] {
			continue
		}
		if p.Error != nil {
			l.problem(host, goos, fmt.Sprintf("%s: %s", p.ImportPath, firstLine(p.Error.Err)))
			continue
		}
		var files []string
		for _, f := range p.CompiledGoFiles {
			// cgo's output is a file of the build cache without a .go suffix; its //line
			// directives put positions back in the original file
			if !filepath.IsAbs(f) {
				f = filepath.Join(p.Dir, f)
			}
			files = append(files, f)
		}
		fset := token.NewFileSet()
		var parsed []*ast.File
		for _, f := range files {
			af, err := parser.ParseFile(fset, f, nil, parser.ParseComments)
			if err != nil {
				l.problem(host, goos, fmt.Sprintf("%s: parse: %v", p.ImportPath, err))
				continue
			}
			parsed = append(parsed, af)
		}
		imp := &ExportImporter{Fset: fset, Lookup: func(path string) (string, bool) {
			if m, ok := p.ImportMap[path]; ok {
				path = m
			}
			e, ok := exportOf[path]
			return e, ok && e != ""
		}}
		pk := &Pkg{ImportPath: p.ImportPath, Path: base(p.ImportPath), Dir: p.Dir, GOOS: goos,
			IsTest: p.ForTest != "" || strings.HasSuffix(base(p.ImportPath), "_test"),
			Fset:   fset, Files: parsed}
		pk.Info, pk.Types, pk.Errs = Check(pk.Path, fset, parsed, imp)
		if len(pk.Errs) > 0 {
			l.problem(host, goos, fmt.Sprintf("%s: %d type error(s), first: %s", p.ImportPath, len(pk.Errs), pk.Errs[0]))
		}
		l.Packages++
		visit(pk)
	}
	if !host {
		// nothing to return
		return nil
	}
	return withIgnored
}

func (l *Loader) problem(host bool, goos, msg string) {
	if host {
		l.Problems = append(l.Problems, msg)
		return
	}
	l.CrossProblems[goos]++
}

// Check type-checks files as package path, collecting the errors and going on.
func Check(path string, fset *token.FileSet, files []*ast.File, imp types.Importer) (*types.Info, *types.Package, []string) {
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Instances:  map[*ast.Ident]types.Instance{},
	}
	var errs []string
	conf := &types.Config{Importer: imp, Error: func(err error) { errs = append(errs, err.Error()) }}
	pkg, _ := conf.Check(path, fset, files, info)
	return info, pkg, errs
}

// ExportImporter reads compiler export data named by Lookup.
type ExportImporter struct {
	Fset   *token.FileSet
	Lookup func(path string) (string, bool)
	gc     types.Importer
}

func (e *ExportImporter) Import(path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if e.gc == nil {
		e.gc = importer.ForCompiler(e.Fset, "gc", func(path string) (io.ReadCloser, error) {
			f, ok := e.Lookup(path)
			if !ok {
				return nil, fmt.Errorf("no export data for %s", path)
			}
			return os.Open(f)
		})
	}
	return e.gc.Import(path)
}

// FuncKey names a function or method by package path, receiver type and name, the same
// from every package's own type-checking (objects are not shared between them).
func FuncKey(fn *types.Func) string {
	if fn == nil {
		return ""
	}
	fn = fn.Origin()
	pkg := ""
	if fn.Pkg() != nil {
		pkg = fn.Pkg().Path()
	}
	if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil {
		t := sig.Recv().Type()
		if p, ok := t.(*types.Pointer); ok {
			t = p.Elem()
		}
		if n, ok := t.(*types.Named); ok {
			return pkg + "." + n.Obj().Name() + "." + fn.Name()
		}
		return pkg + ".(" + types.TypeString(t, nil) + ")." + fn.Name()
	}
	return pkg + "." + fn.Name()
}
