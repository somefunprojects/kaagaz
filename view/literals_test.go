package view

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Ruling R32: every colour the editor paints is a role of the theme, so
// that a host's theme reaches all of it. The one file that may write a
// colour down is theme.go (the defaults of the roles). This test reads the
// source of view/ and ui/ (their subpackages too, tests left out) and fails
// on a colour literal anywhere else:
//
//   - an integer written in hex with six digits or more (0xRRGGBB,
//     0xRRGGBBAA), wherever it stands;
//   - any number literal converted to port.Color, or given as the value of
//     a constant, variable or field declared port.Color;
//   - a composite literal of an image/color type (color.NRGBA{...});
//   - a string that is a hex colour ("#1e1f22").
//
// What it cannot see (a colour computed while painting, a view that was
// not handed the new theme) the scenario rig checks on every frame:
// testrig/theme.go, checkRoles.
//
// A literal that is not a colour goes in literalAllowed, by file and
// text, with the reason. Keep the list short: if the reason is "this one
// colour is special", it is a role.
var literalAllowed = map[string]string{
	"view/layout.go: 0x9E3779B1":       "multiplier of the segment hash that picks where a long run is cut",
	"view/layout.go: 0x85EBCA6B":       "finalizer of the same hash",
	"view/cuts.go: 0x9E3779B97F4A7C15": "multiplier of the hash of the glue table",
}

// themeFile is the one file that defines colours.
const themeFile = "view/theme.go"

var (
	hexInt    = regexp.MustCompile(`^0[xX][0-9a-fA-F_]{6,}$`)
	hexString = regexp.MustCompile(`^#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
)

// colourLiterals lists the colour literals of one parsed file, as
// "line N: text (why)".
func colourLiterals(fset *token.FileSet, f *ast.File) []string {
	var out []string
	seen := map[token.Pos]bool{}
	add := func(n ast.Node, text, why string) {
		if seen[n.Pos()] {
			return
		}
		seen[n.Pos()] = true
		out = append(out, fmt.Sprintf("line %d: %s (%s)", fset.Position(n.Pos()).Line, text, why))
	}
	isColorType := func(e ast.Expr) bool {
		s, ok := e.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		x, ok := s.X.(*ast.Ident)
		return ok && x.Name == "port" && s.Sel.Name == "Color"
	}
	// numbers reports every number literal inside e.
	numbers := func(e ast.Expr, why string) {
		ast.Inspect(e, func(n ast.Node) bool {
			if b, ok := n.(*ast.BasicLit); ok && (b.Kind == token.INT || b.Kind == token.FLOAT) && b.Value != "0" {
				add(b, b.Value, why)
			}
			return true
		})
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.BasicLit:
			switch {
			case v.Kind == token.INT && hexInt.MatchString(v.Value):
				add(v, v.Value, "a hex number of six digits or more")
			case v.Kind == token.STRING:
				if s, err := strconv.Unquote(v.Value); err == nil && hexString.MatchString(s) {
					add(v, v.Value, "a hex colour in a string")
				}
			}
		case *ast.CallExpr:
			if isColorType(v.Fun) && len(v.Args) == 1 {
				if b, ok := v.Args[0].(*ast.BasicLit); ok && b.Value != "0" {
					add(b, "port.Color("+b.Value+")", "a number converted to a colour")
				}
			}
		case *ast.ValueSpec:
			if v.Type != nil && isColorType(v.Type) {
				for _, e := range v.Values {
					numbers(e, "the value of a port.Color")
				}
			}
		case *ast.CompositeLit:
			if s, ok := v.Type.(*ast.SelectorExpr); ok {
				if x, ok := s.X.(*ast.Ident); ok && x.Name == "color" {
					add(v, "color."+s.Sel.Name+"{...}", "an image/color literal")
				}
			}
		}
		return true
	})
	return out
}

func TestNoColourLiteralOutsideTheTheme(t *testing.T) {
	used := map[string]bool{}
	files := 0
	for _, dir := range []string{".", "../ui"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			// name the file from the repository's root: view/x.go, ui/y.go
			name := filepath.ToSlash(abs)
			if i := strings.LastIndex(name, "/view/"); dir == "." && i >= 0 {
				name = name[i+1:]
			} else if i := strings.LastIndex(name, "/ui/"); i >= 0 {
				name = name[i+1:]
			}
			if name == themeFile {
				return nil
			}
			files++
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, l := range colourLiterals(fset, f) {
				text := l[strings.Index(l, ": ")+2 : strings.LastIndex(l, " (")]
				key := name + ": " + text
				if _, ok := literalAllowed[key]; ok {
					used[key] = true
					continue
				}
				t.Errorf("%s: %s\n\ta colour is a role of view.Theme (R32): read it from the theme, or add the role in theme.go", name, l)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 40 {
		t.Fatalf("read %d files of view/ and ui/: the walk is broken, and a test that reads nothing passes", files)
	}
	for k, why := range literalAllowed {
		if !used[k] {
			t.Errorf("literalAllowed[%q] (%s) matches nothing any more: remove it", k, why)
		}
	}
}

// The test above is only as good as what it recognises: every form of a
// colour literal is found in a sample, and what is not a colour is left
// alone.
func TestColourLiteralsAreRecognised(t *testing.T) {
	const src = `package p

import (
	"image/color"

	"github.com/somefunprojects/kaagaz/port"
)

var a port.Color = 0x1e1f22ff
var b = port.Color(4278190335)
var c = color.NRGBA{R: 1, G: 2, B: 3, A: 255}
var d = "#1e1f22"
var e port.Color = 255 << 24
const f = 0xABCDEF

func ok(th struct{ You port.Color }, x port.Color) (port.Color, int, string, port.Color) {
	var unset port.Color = 0
	_ = unset
	return th.You, 0x80 + 26, "#fff is not six digits", x & 0xff
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(colourLiterals(fset, f), "\n")
	for _, want := range []string{"line 9: 0x1e1f22ff", "line 10: port.Color(4278190335)", "line 11: color.NRGBA{...}",
		`line 12: "#1e1f22"`, "line 13: 255", "line 13: 24", "line 14: 0xABCDEF"} {
		if !strings.Contains(got, want) {
			t.Errorf("not found: %s\ngot:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n") + 1; n != 7 {
		t.Errorf("%d literals found, want 7 (lines 16 to 20 hold none):\n%s", n, got)
	}
}
