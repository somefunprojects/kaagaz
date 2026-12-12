package view

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Note 14 step 1: every length the editor paints with is a length of the
// theme (Space), so that a host's face and density reach all of it, as
// R32 has it for colours (literals_test.go). The one file that may write
// a length down is theme.go. This test type-checks the drawing code (view
// and ui, their subpackages too, tests left out) and fails on a number
// written down as a length anywhere else:
//
//   - a number literal of a float32 type (float32, Px, the fields of a
//     port.Rect or a port.Point), 3 or more, wherever it stands;
//   - a constant of the package given 3 or more and used as such a number.
//
// Not lengths: the operands of * and / (two pads, half a row, 0.55 of the
// width) and the small numbers (0, 1, 2: an edge, a half, a pixel's
// rounding). Integers (rows, counts, columns) are not looked at.
//
// A length that has a reason to stay goes in lengthAllowed, by file,
// function and text, with the reason. Keep it short: if the reason is
// "this one length is special", it is a length of the theme.
var lengthAllowed = map[string]string{
	// pointer aims: a point inside a target, for the rig and the demo,
	// not a length that is painted
	"ui/boxes.go: (*Workspace).BoxPoint: 4":               "aim: a few px above a box's text's bottom",
	"ui/comments.go: (*Workspace).TrayRows: 40":           "aim: into a tray row, past its bar",
	"ui/mbview.go: (*Workspace).MultibufferHeadPoint: 44": "aim: onto an excerpt's head's words, clear of the divider's grip and the fold chevron in the margin",
	// a limit of use, not of the look
	"ui/frame.go: minPane": "too small a pane to paint at all, at any size of text: the divider's least and the one-pane width scale (doLayout)",
}

// The test above is only as good as what it recognises.
func TestLengthLiteralsAreRecognised(t *testing.T) {
	const src = `package p

type Px float32
type Point struct{ X, Y float32 }

const wide = 60
const few = 2

func f(x float32, p Px, n int) (float32, Px, Point, int, float32) {
	a := x + 14
	b := p - 6
	c := Point{X: 20, Y: x + 0.5}
	d := 2*x + x/4 + x*0.55 + 1
	_ = max(0, a)
	return a + wide, b, c, n + 30, d + few
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	pkg, info, err := checkFiles(fset, "p", []*ast.File{f}, importer.Default())
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(lengthLiterals(fset, pkg, info, f), "\n")
	want := "line 10: f: 14\nline 11: f: 6\nline 12: f: 20\nline 15: wide"
	if got != want {
		t.Errorf("found:\n%s\nwant:\n%s", got, want)
	}
}

func checkFiles(fset *token.FileSet, path string, files []*ast.File, imp types.Importer) (*types.Package, *types.Info, error) {
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	pkg, err := (&types.Config{Importer: imp}).Check(path, fset, files, info)
	return pkg, info, err
}

// lengthLiterals lists the lengths written down in f, as "line N: FUNC:
// TEXT" for a literal and "line N: NAME" for a constant of pkg.
func lengthLiterals(fset *token.FileSet, pkg *types.Package, info *types.Info, f *ast.File) []string {
	isLength := func(e ast.Expr) bool {
		tv, ok := info.Types[e]
		if !ok || tv.Type == nil || tv.Value == nil {
			return false
		}
		b, ok := tv.Type.Underlying().(*types.Basic)
		if !ok || b.Kind() != types.Float32 {
			return false
		}
		v, _ := constant.Float64Val(constant.ToFloat(tv.Value))
		return v >= 3 || v <= -3
	}
	var out []string
	var fn string
	var walk func(n ast.Node, factor bool)
	walk = func(n ast.Node, factor bool) {
		if n == nil {
			return
		}
		switch v := n.(type) {
		case *ast.FuncDecl:
			fn = v.Name.Name
			if v.Recv != nil && len(v.Recv.List) == 1 {
				fn = "(" + types.ExprString(v.Recv.List[0].Type) + ")." + fn
			}
		case *ast.BinaryExpr:
			if v.Op == token.MUL || v.Op == token.QUO {
				walk(v.X, true)
				walk(v.Y, true)
				return
			}
		case *ast.ParenExpr:
			walk(v.X, factor)
			return
		case *ast.BasicLit:
			if !factor && isLength(v) {
				out = append(out, fmt.Sprintf("line %d: %s: %s", fset.Position(v.Pos()).Line, fn, v.Value))
			}
			return
		case *ast.Ident:
			if c, ok := info.Uses[v].(*types.Const); ok && !factor && c.Pkg() == pkg && c.Parent() == pkg.Scope() && isLength(v) {
				out = append(out, fmt.Sprintf("line %d: %s", fset.Position(v.Pos()).Line, v.Name))
			}
			return
		}
		for _, c := range children(n) {
			walk(c, false)
		}
	}
	for _, d := range f.Decls {
		fn = "(top)"
		walk(d, false)
	}
	return out
}

// children are the direct children of n.
func children(n ast.Node) []ast.Node {
	var out []ast.Node
	ast.Inspect(n, func(c ast.Node) bool {
		if c == n {
			return true
		}
		if c != nil {
			out = append(out, c)
		}
		return false
	})
	return out
}

func TestNoLengthLiteralOutsideTheTheme(t *testing.T) {
	cmd := exec.Command("go", "list", "-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}\t{{.Dir}}\t{{join .GoFiles \",\"}}", "../view/...", "../ui/...")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	listed, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	const mod = "github.com/somefunprojects/kaagaz/"
	exports := map[string]string{}
	type pkgSrc struct {
		path, dir, name string
		files           []string
	}
	var mine []pkgSrc
	sc := bufio.NewScanner(bytes.NewReader(listed))
	for sc.Scan() {
		p := strings.Split(sc.Text(), "\t")
		if len(p) != 4 {
			continue
		}
		exports[p[0]] = p[1]
		rel := strings.TrimPrefix(p[0], mod)
		if rel != p[0] && (rel == "view" || rel == "ui" || strings.HasPrefix(rel, "view/") || strings.HasPrefix(rel, "ui/")) && p[3] != "" {
			mine = append(mine, pkgSrc{p[0], p[2], rel, strings.Split(p[3], ",")})
		}
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].path < mine[j].path })
	imp := importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
		if e := exports[path]; e != "" {
			return os.Open(e)
		}
		return nil, fmt.Errorf("no export data for %s", path)
	})
	used := map[string]bool{}
	files := 0
	for _, p := range mine {
		fset := token.NewFileSet()
		var asts []*ast.File
		for _, name := range p.files {
			f, err := parser.ParseFile(fset, filepath.Join(p.dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			asts = append(asts, f)
		}
		pkg, info, err := checkFiles(fset, p.path, asts, imp)
		if err != nil {
			t.Fatalf("type-checking %s: %v", p.path, err)
		}
		for i, f := range asts {
			name := p.name + "/" + p.files[i]
			if name == themeFile {
				continue
			}
			files++
			for _, l := range lengthLiterals(fset, pkg, info, f) {
				key := name + ": " + l[strings.Index(l, ": ")+2:]
				if _, ok := lengthAllowed[key]; ok {
					used[key] = true
					continue
				}
				t.Errorf("%s: %s\n\ta length is a length of view.Theme (Space; note 14 §2): read it from the theme, or add it in theme.go", name, l)
			}
		}
	}
	if files < 40 {
		t.Fatalf("read %d files of view/ and ui/: the walk is broken, and a test that reads nothing passes", files)
	}
	for k, why := range lengthAllowed {
		if !used[k] {
			t.Errorf("lengthAllowed[%q] (%s) matches nothing any more: remove it", k, why)
		}
	}
}
