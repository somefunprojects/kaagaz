// Package guardscan reads a package's source for the two R100 rules a
// source test holds it to: every exported method (of the types named) and
// exported function starts with the guard (defer safego.Catch or
// safego.CatchHost), and every call into host code (a callback named by
// its field, called directly or through a local that holds it) is made
// through the host-call wrapper (inside safego.Host's function, or after a
// deferred safego.CatchHost in the same function). It is test support,
// imported only by _test files.
package guardscan

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// files parses dir's non-test Go files.
func files(dir string) (*token.FileSet, []*ast.File, []string, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, nil, nil, err
	}
	sort.Strings(names)
	fset := token.NewFileSet()
	var out []*ast.File
	var rels []string
	for _, n := range names {
		if strings.HasSuffix(n, "_test.go") {
			continue
		}
		src, err := os.ReadFile(n)
		if err != nil {
			return nil, nil, nil, err
		}
		f, err := parser.ParseFile(fset, n, src, 0)
		if err != nil {
			return nil, nil, nil, err
		}
		out = append(out, f)
		rels = append(rels, filepath.Base(n))
	}
	return fset, out, rels, nil
}

// isSafego reports whether c calls safego.<one of names>.
func isSafego(c *ast.CallExpr, names ...string) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "safego" {
		return false
	}
	for _, n := range names {
		if sel.Sel.Name == n {
			return true
		}
	}
	return false
}

// Unguarded lists the exported methods of the named types (pointer or
// value receivers) and the exported functions named whose first statement
// is not `defer safego.Catch(...)` or `defer safego.CatchHost(...)`, and
// says how many it looked at.
func Unguarded(dir string, types, funcs []string) (bad []string, seen int, err error) {
	fset, fs, _, err := files(dir)
	if err != nil {
		return nil, 0, err
	}
	want := map[string]bool{}
	for _, t := range types {
		want[t] = true
	}
	wantFn := map[string]bool{}
	for _, f := range funcs {
		wantFn[f] = true
	}
	for _, f := range fs {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || !fd.Name.IsExported() {
				continue
			}
			if fd.Recv == nil {
				if !wantFn[fd.Name.Name] {
					continue
				}
			} else if !want[recvName(fd.Recv)] {
				continue
			}
			seen++
			if !startsGuarded(fd.Body) {
				bad = append(bad, fset.Position(fd.Pos()).String()+": "+fd.Name.Name)
			}
		}
	}
	return bad, seen, nil
}

func recvName(fl *ast.FieldList) string {
	if len(fl.List) != 1 {
		return ""
	}
	t := fl.List[0].Type
	if st, ok := t.(*ast.StarExpr); ok {
		t = st.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func startsGuarded(b *ast.BlockStmt) bool {
	if b == nil || len(b.List) == 0 {
		return false
	}
	ds, ok := b.List[0].(*ast.DeferStmt)
	return ok && isSafego(ds.Call, "Catch", "CatchHost")
}

// HostCallsOutside lists the calls into host code made outside the
// host-call wrapper, and says how many host calls it found. A host call is
// a call of a selector whose name is in fields (e.opts.OnEvent(ev),
// c.opts.OnState(st), p.hostKey(k)), or of a local assigned from one (fn
// := e.opts.OnEvent; fn(ev)). It is wrapped when it is inside the function
// handed to safego.Host, or follows `defer safego.CatchHost(...)` in the
// same function body. An entry "!X.Name" leaves out that exact selector
// (a type conversion such as port.Color(...) that shares a field's name).
func HostCallsOutside(dir string, fields []string) (bad []string, seen int, err error) {
	fset, fs, _, err := files(dir)
	if err != nil {
		return nil, 0, err
	}
	host, skip := map[string]bool{}, map[string]bool{}
	for _, f := range fields {
		if strings.HasPrefix(f, "!") {
			skip[f[1:]] = true
			continue
		}
		host[f] = true
	}
	for _, f := range fs {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			w := &walker{fset: fset, host: host, skip: skip}
			w.fn(fd.Body, false, nil)
			bad = append(bad, w.bad...)
			seen += w.seen
		}
	}
	return bad, seen, nil
}

type walker struct {
	fset *token.FileSet
	host map[string]bool
	skip map[string]bool // exact selectors that are not host calls
	bad  []string
	seen int
}

// fn walks one function body (a FuncDecl's or a FuncLit's). wrapped: the
// body is safego.Host's function, or inside one.
func (w *walker) fn(body *ast.BlockStmt, wrapped bool, outer map[string]bool) {
	aliases := map[string]bool{} // locals holding a host callback, here and in the enclosing bodies
	for k, v := range outer {
		aliases[k] = v
	}
	caught := false // a deferred safego.CatchHost was met
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			w.fn(x.Body, wrapped, aliases)
			return false
		case *ast.DeferStmt:
			if isSafego(x.Call, "CatchHost") {
				caught = true
				return false
			}
		case *ast.AssignStmt:
			for i, r := range x.Rhs {
				if i < len(x.Lhs) && w.isHostRef(r) {
					if id, ok := x.Lhs[i].(*ast.Ident); ok {
						aliases[id.Name] = true
					}
				}
			}
		case *ast.CallExpr:
			if isSafego(x, "Host") && len(x.Args) == 3 {
				for _, a := range x.Args[:2] {
					ast.Inspect(a, visit)
				}
				if lit, ok := x.Args[2].(*ast.FuncLit); ok {
					w.fn(lit.Body, true, aliases)
				} else if w.isHostRef(x.Args[2]) {
					w.seen++ // safego.Host(what, h, e.opts.OnHostPress): wrapped
				}
				return false
			}
			if w.isHostCall(x, aliases) {
				w.seen++
				if !wrapped && !caught {
					w.bad = append(w.bad, w.fset.Position(x.Pos()).String()+": "+exprString(x.Fun))
				}
			}
		}
		return true
	}
	for _, st := range body.List {
		ast.Inspect(st, visit)
	}
}

// isHostRef: e is a selector naming a host callback field.
func (w *walker) isHostRef(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	return ok && w.host[sel.Sel.Name]
}

func (w *walker) isHostCall(c *ast.CallExpr, aliases map[string]bool) bool {
	switch f := c.Fun.(type) {
	case *ast.SelectorExpr:
		return w.host[f.Sel.Name] && !w.skip[exprString(f)]
	case *ast.Ident:
		return aliases[f.Name]
	case *ast.ParenExpr:
		if st, ok := f.X.(*ast.StarExpr); ok {
			if id, ok := st.X.(*ast.Ident); ok {
				return aliases[id.Name]
			}
		}
	}
	return false
}

func exprString(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return exprString(x.X) + "." + x.Sel.Name
	case *ast.StarExpr:
		return "*" + exprString(x.X)
	case *ast.ParenExpr:
		return "(" + exprString(x.X) + ")"
	case *ast.CallExpr:
		return exprString(x.Fun) + "()"
	}
	return "?" + strconv.Itoa(int(e.Pos()))
}
