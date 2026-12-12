package goscan

import (
	"go/ast"
	"go/parser"
	"go/token"

	"github.com/somefunprojects/kaagaz/view/syntax"
)

// Names are classed in two layers. go/parser (AllErrors, so that it does
// not give up after ten errors) places every name it reaches; when the
// file does not parse, the names it did not reach (a broken package
// clause, a region it skipped) get the per-line rules of HighlightLine
// only: a name after func or type, before "(", or after ".". The scanner
// never guesses a type.

// predeclared types and constants, classed as such in any position.
var (
	basicTypes = map[string]bool{"bool": true, "byte": true, "complex64": true, "complex128": true,
		"error": true, "float32": true, "float64": true, "int": true, "int8": true, "int16": true,
		"int32": true, "int64": true, "rune": true, "string": true, "uint": true, "uint8": true,
		"uint16": true, "uint32": true, "uint64": true, "uintptr": true, "any": true, "comparable": true}
	constants = map[string]bool{"true": true, "false": true, "nil": true, "iota": true}
)

// parseClasses returns, by byte offset of a name, its class plus one, or 0
// where the parser did not reach; ok: the file parsed without error.
func parseClasses(src []byte) (cls []uint8, ok bool) {
	cls = make([]uint8, len(src))
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.AllErrors|parser.SkipObjectResolution)
	if f == nil {
		return cls, false
	}
	base := int(f.FileStart)
	set := func(id *ast.Ident, c syntax.Class) {
		if id == nil {
			return
		}
		if off := int(id.Pos()) - base; off >= 0 && off < len(cls) && cls[off] == 0 {
			switch {
			case id.Name == "_":
				c = syntax.Plain
			case constants[id.Name]: // case nil: in a type switch
				c = syntax.Keyword
			}
			cls[off] = uint8(c) + 1
		}
	}
	var typ func(ast.Expr)
	typ = func(e ast.Expr) {
		switch t := e.(type) {
		case *ast.Ident:
			set(t, syntax.Type) // but nil and _ (set)
		case *ast.SelectorExpr: // pkg.T: pkg stays plain
			set(t.Sel, syntax.Type)
		case *ast.StarExpr:
			typ(t.X)
		case *ast.ParenExpr:
			typ(t.X)
		case *ast.Ellipsis:
			typ(t.Elt)
		case *ast.ArrayType:
			typ(t.Elt)
		case *ast.MapType:
			typ(t.Key)
			typ(t.Value)
		case *ast.ChanType:
			typ(t.Value)
		case *ast.IndexExpr: // G[T]
			typ(t.X)
			typ(t.Index)
		case *ast.IndexListExpr:
			typ(t.X)
			for _, x := range t.Indices {
				typ(x)
			}
		case *ast.UnaryExpr: // ~T in a constraint
			typ(t.X)
		case *ast.BinaryExpr: // A | B in a constraint
			typ(t.X)
			typ(t.Y)
		}
	}
	names := func(fl *ast.FieldList, c syntax.Class) {
		if fl != nil {
			for _, fd := range fl.List {
				for _, n := range fd.Names {
					set(n, c)
				}
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.TypeSpec:
			set(n.Name, syntax.Type)
			names(n.TypeParams, syntax.Type)
			typ(n.Type)
		case *ast.FuncDecl:
			set(n.Name, syntax.Func)
		case *ast.FuncType:
			names(n.TypeParams, syntax.Type)
		case *ast.StructType:
			names(n.Fields, syntax.Field)
		case *ast.InterfaceType:
			names(n.Methods, syntax.Func)
		case *ast.Field: // parameters, results, receivers, fields: names plain unless set above
			typ(n.Type)
		case *ast.ValueSpec:
			typ(n.Type)
		case *ast.CompositeLit:
			typ(n.Type)
			switch ast.Unparen(n.Type).(type) {
			case nil, *ast.ArrayType, *ast.MapType: // keys are values, or the type is elided
			default: // T{K: v}: K is a field
				for _, el := range n.Elts {
					if kv, ok := el.(*ast.KeyValueExpr); ok {
						if id, ok := kv.Key.(*ast.Ident); ok {
							set(id, syntax.Field)
						}
					}
				}
			}
		case *ast.IndexListExpr: // G[A, B]: always type arguments
			for _, x := range n.Indices {
				typ(x)
			}
		case *ast.CallExpr:
			fun := ast.Unparen(n.Fun)
			switch g := fun.(type) { // F[T](x) or fns[i](x): only a predeclared index is a type
			case *ast.IndexExpr:
				fun = g.X
				if id, ok := g.Index.(*ast.Ident); ok && basicTypes[id.Name] {
					set(id, syntax.Type)
				}
			case *ast.IndexListExpr:
				fun = g.X
			}
			switch fn := fun.(type) {
			case *ast.Ident:
				switch {
				case basicTypes[fn.Name]: // a conversion we can tell
					set(fn, syntax.Type)
				case (fn.Name == "new" || fn.Name == "make") && len(n.Args) > 0:
					set(fn, syntax.Func)
					typ(n.Args[0])
				default: // a call, or a conversion we cannot tell from one
					set(fn, syntax.Func)
				}
			case *ast.SelectorExpr:
				set(fn.Sel, syntax.Func)
			default: // []byte(s), (*T)(p): a conversion
				typ(fun)
			}
		case *ast.SelectorExpr:
			set(n.Sel, syntax.Field)
		case *ast.TypeAssertExpr:
			typ(n.Type)
		case *ast.TypeSwitchStmt:
			for _, s := range n.Body.List {
				if cc, ok := s.(*ast.CaseClause); ok {
					for _, x := range cc.List {
						typ(x)
					}
				}
			}
		case *ast.Ident: // everything else the parser reached: plain
			set(n, syntax.Plain)
		}
		return true
	})
	return cls, err == nil
}

// lineClasses classes each IDENT of toks by HighlightLine's per-line
// rules; other tokens get Plain. It never needs a valid file.
func lineClasses(toks []tok) []syntax.Class {
	out := make([]syntax.Class, len(toks))
	at := func(i int) token.Token {
		if i < 0 || i >= len(toks) {
			return token.ILLEGAL
		}
		return toks[i].tok
	}
	for i, t := range toks {
		if t.tok != token.IDENT || t.lit == "_" {
			continue
		}
		switch prev, next := at(i-1), at(i+1); {
		case constants[t.lit]:
			out[i] = syntax.Keyword
		case prev == token.FUNC, next == token.LPAREN:
			out[i] = syntax.Func
		case prev == token.TYPE:
			out[i] = syntax.Type
		case prev == token.PERIOD:
			out[i] = syntax.Field
		}
	}
	return out
}
