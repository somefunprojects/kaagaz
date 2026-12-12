package gounits

import (
	"go/ast"
	"path"
	"strconv"
)

// Flow is what a unit's declarations declare, call and mention, by name
// only (no types): the review's call order (reviewdoc.CallOrder) matches a
// call to the changed declarations of that name. A call through an
// interface or a function value names no declaration and is not followed.
// The blank name "_" is neither declared nor mentioned.
type Flow struct {
	// Funcs and Methods are the names of the functions and methods the
	// unit declares; Values of its types, vars and consts (either side).
	Funcs, Methods, Values []string
	// Calls are the names its declarations call, in source order, each
	// once: Name(...) or x.Name(...) (Sel). Uses are every name they
	// mention, calls included, the same way.
	Calls, Uses []Ref
	// Types, Packages and TypeRefs are what the review's layout puts
	// first and in which order (flowtypes.go).
	Types, Packages []string
	TypeRefs        []TypeRef
}

// Ref is a name a declaration calls or mentions: Sel when it follows a dot,
// Pkg when what is before the dot is a name the file imports (pkg.Name:
// a package's function, not a method).
type Ref struct {
	Name     string
	Sel, Pkg bool
}

// Flow is the Flow of the declarations of keys (a Unit's Decls): each
// key's new side, or its base side when it has no new one (a deletion).
func (a *Analysis) Flow(keys []string) Flow {
	var f Flow
	if a == nil || a.Problem != "" {
		return f
	}
	seenDecl := map[string]bool{}
	seenCall, seenUse := map[Ref]bool{}, map[Ref]bool{}
	var imports map[string]bool // of the side being walked
	importsOf := map[*Side]map[string]bool{}
	var inspect func(n ast.Node) bool
	use := func(r Ref) {
		if r.Name != "_" && !seenUse[r] {
			seenUse[r] = true
			f.Uses = append(f.Uses, r)
		}
	}
	inspect = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			fun := n.Fun
			for unwrapped := false; !unwrapped; {
				switch x := fun.(type) {
				case *ast.ParenExpr:
					fun = x.X
				case *ast.IndexExpr:
					fun = x.X
				case *ast.IndexListExpr:
					fun = x.X
				default:
					unwrapped = true
				}
			}
			var r Ref
			switch x := fun.(type) {
			case *ast.Ident:
				r = Ref{Name: x.Name}
			case *ast.SelectorExpr:
				id, ok := x.X.(*ast.Ident)
				r = Ref{Name: x.Sel.Name, Sel: true, Pkg: ok && imports[id.Name]}
			}
			if r.Name != "" && r.Name != "_" && !seenCall[r] {
				seenCall[r] = true
				f.Calls = append(f.Calls, r)
			}
		case *ast.SelectorExpr:
			use(Ref{Name: n.Sel.Name, Sel: true})
			ast.Inspect(n.X, inspect)
			return false
		case *ast.Ident:
			use(Ref{Name: n.Name})
		}
		return true
	}
	walk := func(nodes ...ast.Node) {
		for _, n := range nodes {
			if n != nil && !isNilNode(n) {
				ast.Inspect(n, inspect)
			}
		}
	}
	for _, k := range keys {
		s := a.New
		d := s.byKey(k)
		if d == nil {
			s = a.Old
			d = s.byKey(k)
		}
		if d == nil || d.node == nil {
			continue
		}
		if importsOf[s] == nil {
			importsOf[s] = importNames(s.file)
		}
		imports = importsOf[s]
		for _, name := range d.Names {
			if name == "_" || seenDecl[d.Kind+" "+name] {
				continue
			}
			seenDecl[d.Kind+" "+name] = true
			switch d.Kind {
			case "func":
				f.Funcs = append(f.Funcs, name)
			case "method":
				f.Methods = append(f.Methods, name)
			case "type", "var", "const":
				f.Values = append(f.Values, name)
			}
		}
		// the declaration's own names are not mentions of it
		switch n := d.node.(type) {
		case *ast.FuncDecl:
			walk(n.Recv, n.Type, n.Body)
		case *ast.GenDecl:
			for _, sp := range n.Specs {
				switch sp := sp.(type) {
				case *ast.TypeSpec:
					walk(sp.TypeParams, sp.Type)
				case *ast.ValueSpec:
					walk(sp.Type)
					for _, v := range sp.Values {
						walk(v)
					}
				}
			}
		}
	}
	a.typeFlow(&f, keys)
	return f
}

// importNames is the names file's imports are known by: the alias, else
// the path's last element (a guess for paths like "x/v2" or "go-yaml").
func importNames(file *ast.File) map[string]bool {
	out := map[string]bool{}
	if file == nil {
		return out
	}
	for _, im := range file.Imports {
		p, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if im.Name != nil {
			name = im.Name.Name
		}
		if name != "_" && name != "." {
			out[name] = true
		}
	}
	return out
}

// isNilNode reports whether n is a typed nil (a nil *ast.FieldList or
// *ast.BlockStmt in an interface).
func isNilNode(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.FieldList:
		return n == nil
	case *ast.BlockStmt:
		return n == nil
	case *ast.FuncType:
		return n == nil
	}
	return false
}
