package gounits

import (
	"go/ast"
	"go/token"
)

// TypeRef is a type a unit's type declaration names, unqualified, by syntax:
// Name, and Package the package clause of the side it is on.
type TypeRef struct {
	Name, Package string
}

// typeFlow sets f's Types (the names of the unit's type declarations),
// Packages (the package clauses of the sides that declare them) and TypeRefs (the bare names those name in
// type positions, both sides, each once). Not a type reference: a field's,
// a method's or a parameter's name; a type parameter's name (it shadows
// the package's type); pkg.T and x.T (another package's, or no type). A
// const or var declaration is never a type.
func (a *Analysis) typeFlow(f *Flow, keys []string) {
	seenType, seenPkg, seenRef := map[string]bool{}, map[string]bool{}, map[TypeRef]bool{}
	for _, k := range keys {
		for _, s := range []*Side{a.New, a.Old} {
			if s == nil || s.file == nil || s.file.Name == nil {
				continue
			}
			d := s.byKey(k)
			if d == nil || d.node == nil {
				continue
			}
			g, ok := d.node.(*ast.GenDecl)
			if !ok || g.Tok != token.TYPE {
				continue
			}
			pkg := s.file.Name.Name
			if !seenPkg[pkg] {
				seenPkg[pkg] = true
				f.Packages = append(f.Packages, pkg)
			}
			for _, n := range d.Names {
				if n != "_" && !seenType[n] {
					seenType[n] = true
					f.Types = append(f.Types, n)
				}
			}
			r := refWalker{pkg: pkg, f: f, seen: seenRef}
			for _, sp := range g.Specs {
				ts := sp.(*ast.TypeSpec)
				shadow := map[string]bool{}
				if ts.TypeParams != nil {
					for _, fl := range ts.TypeParams.List {
						for _, n := range fl.Names {
							shadow[n.Name] = true
						}
					}
					r.fields(ts.TypeParams, shadow)
				}
				r.expr(ts.Type, shadow)
			}
		}
	}
}

// refWalker collects the TypeRefs of one side's declaration.
type refWalker struct {
	pkg  string
	f    *Flow
	seen map[TypeRef]bool
}

func (r *refWalker) add(name string) {
	ref := TypeRef{Name: name, Package: r.pkg}
	if name != "_" && !r.seen[ref] {
		r.seen[ref] = true
		r.f.TypeRefs = append(r.f.TypeRefs, ref)
	}
}

// fields walks a field list's types, not its names.
func (r *refWalker) fields(fl *ast.FieldList, shadow map[string]bool) {
	if fl == nil {
		return
	}
	for _, f := range fl.List {
		r.expr(f.Type, shadow)
	}
}

// expr walks a type (or an array length's expression).
func (r *refWalker) expr(e ast.Expr, shadow map[string]bool) {
	switch e := e.(type) {
	case *ast.Ident:
		if !shadow[e.Name] {
			r.add(e.Name)
		}
	case *ast.SelectorExpr:
		if _, ok := e.X.(*ast.Ident); !ok {
			r.expr(e.X, shadow) // fn().T, s[0].T: T names no type
		}
	case *ast.StructType:
		r.fields(e.Fields, shadow)
	case *ast.InterfaceType:
		if e.Methods != nil {
			for _, m := range e.Methods.List {
				r.expr(m.Type, shadow) // a method's FuncType, or an embedded type
			}
		}
	case *ast.FuncType:
		r.fields(e.TypeParams, shadow)
		r.fields(e.Params, shadow)
		r.fields(e.Results, shadow)
	case *ast.StarExpr:
		r.expr(e.X, shadow)
	case *ast.ParenExpr:
		r.expr(e.X, shadow)
	case *ast.ArrayType:
		r.expr(e.Len, shadow)
		r.expr(e.Elt, shadow)
	case *ast.MapType:
		r.expr(e.Key, shadow)
		r.expr(e.Value, shadow)
	case *ast.ChanType:
		r.expr(e.Value, shadow)
	case *ast.Ellipsis:
		r.expr(e.Elt, shadow)
	case *ast.IndexExpr:
		r.expr(e.X, shadow)
		r.expr(e.Index, shadow)
	case *ast.IndexListExpr:
		r.expr(e.X, shadow)
		for _, x := range e.Indices {
			r.expr(x, shadow)
		}
	case *ast.UnaryExpr:
		r.expr(e.X, shadow)
	case *ast.BinaryExpr:
		r.expr(e.X, shadow)
		r.expr(e.Y, shadow)
	case *ast.CallExpr:
		r.expr(e.Fun, shadow)
		for _, x := range e.Args {
			r.expr(x, shadow)
		}
	case *ast.CompositeLit:
		r.expr(e.Type, shadow)
		for _, x := range e.Elts {
			if kv, ok := x.(*ast.KeyValueExpr); ok {
				x = kv.Value // the key: a field's name, or an index
			}
			r.expr(x, shadow)
		}
	}
}
