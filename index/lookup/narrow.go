package lookup

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/somefunprojects/kaagaz/index"
	"github.com/somefunprojects/kaagaz/index/workspace"
)

// proven puts first those of defs (the by-name definitions of name, clicked
// at at, from the walk at the click) the clicked file's bytes point to, and
// returns the words saying so for the Fallback ("" when the order is as
// before). Only within the group shown first (code, else tests): the wire
// shows groups in order. Package-level only; a test file only from a test
// file of its dir.
// A plain name not declared locally points to the file's own package;
// pkg.Name to the dirs of the import specs that may bind pkg (alias pkg and
// a package one may import, or no alias and package clause pkg) under a
// module of the build. Only the
// order changes, never the set: a wrong proof costs an order, never a jump.
func proven(snap *workspace.Snapshot, at Pos, name string, defs *index.Result) string {
	if len(defs.Hits) < 2 {
		return ""
	}
	src, off, ok := index.Offset(snap, at.Path, at.Line, at.Col)
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", src, 0) // resolves locals; offsets ignore //line
	if !ok || err != nil {
		return ""
	}
	id, parent := identAt(f, fs.File(f.Pos()).Pos(off))
	if id == nil || id.Name != name {
		return ""
	}
	dir, why := path.Dir(at.Path), "this package"
	in := func(h index.Hit) bool { return path.Dir(h.Path) == dir && clause(snap, h.Path) == f.Name.Name }
	switch sel, _ := parent.(*ast.SelectorExpr); {
	case sel != nil && sel.Sel == id:
		x, _ := sel.X.(*ast.Ident)
		if x == nil || x.Obj != nil { // a method or field of a value
			return ""
		}
		dirs := imports(snap, at.Path, f.Imports, x.Name)
		in, why = func(h index.Hit) bool { // by alias: any package one may import
			alias, ok := dirs[path.Dir(h.Path)]
			c := clause(snap, h.Path)
			return ok && (c == x.Name || alias && c != "main" && !strings.HasSuffix(c, "_test"))
		}, "imported here"
	case sel != nil, id.Obj != nil && f.Scope.Lookup(name) != id.Obj: // a qualifier; a local
		return ""
	}
	test := strings.HasSuffix(at.Path, "_test.go")
	var first, rest []index.Hit // within the group shown first (the wire shows groups in order)
	for _, h := range defs.Hits {
		if h.Group == defs.Hits[0].Group && h.Container == "" && h.Kind != "method" && h.Kind != "field" &&
			(!h.Test || test && path.Dir(h.Path) == dir) && in(h) {
			first = append(first, h)
		} else {
			rest = append(rest, h)
		}
	}
	if moved := append(first, rest...); !slices.Equal(moved, defs.Hits) {
		defs.Hits = moved
		return fmt.Sprintf("%d first: %s", len(first), why)
	}
	return ""
}

// identAt is the identifier at or ending at p, with its parent.
func identAt(f *ast.File, p token.Pos) (id *ast.Ident, parent ast.Node) {
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		if id != nil || n.Pos() > p || n.End() < p {
			return false
		}
		if x, ok := n.(*ast.Ident); ok && len(stack) > 0 {
			id, parent = x, stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})
	return id, parent
}

// imports: the dirs of rel's import specs that may bind q, under a module
// of its build (go.work's uses, else its own module), each with whether it
// binds q by its alias.
func imports(snap *workspace.Snapshot, rel string, imps []*ast.ImportSpec, q string) map[string]bool {
	mains := workUses(snap)
	if own, ok := module(snap, rel); ok && mains == nil {
		mains = map[string]bool{own: true}
	}
	out := map[string]bool{}
	for m := range mains {
		src, _ := snap.Content(path.Join(m, "go.mod"))
		mp := ""
		for _, l := range strings.Split(string(src), "\n") {
			if f := strings.Fields(l); len(f) >= 2 && f[0] == "module" && mp == "" {
				mp = strings.Trim(f[1], `"`)
			}
		}
		for _, s := range imps {
			p, _ := strconv.Unquote(s.Path.Value)
			d := path.Join(m, strings.TrimPrefix(p, mp))
			if md, _ := module(snap, d+"/x.go"); mp != "" && (p == mp || strings.HasPrefix(p, mp+"/")) && md == m && (s.Name == nil || s.Name.Name == q) {
				out[d] = out[d] || s.Name != nil
			}
		}
	}
	return out
}

// clause is p's package clause name.
func clause(snap *workspace.Snapshot, p string) string {
	src, _ := snap.Content(p)
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.PackageClauseOnly)
	if err != nil {
		return ""
	}
	return f.Name.Name
}

// beyond: the click at at is pkg.Name and an import spec of the clicked
// file (snap's bytes: byName runs with no unsaved buffer) that may bind pkg
// is a standard-library path (its first element has no dot; cgo's "C"
// too): the index never holds it, so the click waits for gopls (front
// 2026-12-11, the strict form). Every other import stays by name. A spec
// may bind pkg by its alias, else (no spec aliased pkg) by the name its path
// suggests (assumed). A local, a value's selector, a plain name, a dot or
// blank import: false (by name, as ruled).
func beyond(snap *workspace.Snapshot, at Pos) bool {
	src, off, ok := index.Offset(snap, at.Path, at.Line, at.Col)
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", src, 0)
	if !ok || err != nil {
		return false
	}
	id, parent := identAt(f, fs.File(f.Pos()).Pos(off))
	sel, _ := parent.(*ast.SelectorExpr)
	if sel == nil || sel.Sel != id {
		return false
	}
	x, _ := sel.X.(*ast.Ident)
	if x == nil || x.Obj != nil {
		return false
	}
	aliased := slices.ContainsFunc(f.Imports, func(s *ast.ImportSpec) bool { return s.Name != nil && s.Name.Name == x.Name })
	return slices.ContainsFunc(f.Imports, func(s *ast.ImportSpec) bool {
		p, _ := strconv.Unquote(s.Path.Value)
		first, _, _ := strings.Cut(p, "/")
		binds := s.Name != nil && s.Name.Name == x.Name || s.Name == nil && !aliased && assumed(p) == x.Name // an alias binds only its own import
		return binds && !strings.Contains(first, ".")
	})
}

// assumed is the package name import path p suggests: its last element
// (the one before a /vN), without a "go-" prefix, up to its first rune that
// is no identifier's (yaml.v3: yaml; go-foo: foo).
func assumed(p string) string {
	el := strings.Split(p, "/")
	last := el[len(el)-1]
	if v := strings.TrimPrefix(last, "v"); len(el) > 1 && v != last && strings.Trim(v, "0123456789") == "" && v != "" {
		last = el[len(el)-2]
	}
	last = strings.TrimPrefix(last, "go-")
	if i := strings.IndexFunc(last, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' }); i >= 0 {
		last = last[:i]
	}
	return last
}
