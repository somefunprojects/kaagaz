package embed

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// R105's class: no exported function or method of embed or embed/fyne
// (Editor, Pane, ...) hands a host an unexported sentinel error, in its
// error result or in an Event's Err, bare or wrapped: a host cannot name
// it, so cannot tell what it means (errInputBusy was "try again", and a
// host could not see that). A source reading: the package's unexported
// error variables (errors.New, fmt.Errorf) are followed through
// assignments, %w wrapping, errors.Join and the package's own calls, to
// every exported function's returns; reflection checks the reading sees
// every Editor method that returns an error.
func TestR105NoUnexportedSentinelReachesAHost(t *testing.T) {
	for _, glob := range []string{"*.go", filepath.Join("fyne", "*.go")} {
		p := readSentinels(t, glob)
		var faults []string
		for key, why := range p.taints {
			if p.exported[key] {
				faults = append(faults, key+" returns "+why)
			}
		}
		faults = append(faults, p.events...)
		sort.Strings(faults)
		for _, f := range faults {
			t.Errorf("%s: an unexported sentinel reaches a host (R105): %s", glob, f)
		}
		if glob == "*.go" {
			typ := reflect.TypeOf(&Editor{})
			errType := reflect.TypeOf((*error)(nil)).Elem()
			for i := 0; i < typ.NumMethod(); i++ {
				m := typ.Method(i)
				if n := m.Type.NumOut(); n > 0 && m.Type.Out(n-1) == errType && !p.exported["Editor."+m.Name] {
					t.Errorf("Editor.%s returns an error but the reading does not see it as exported API", m.Name)
				}
			}
			if !p.sentinels["errHanding"] {
				t.Error("the reading does not find the package's unexported sentinels (errHanding)")
			}
		}
	}
}

// TestR105SentinelReadingSeesTheShapes: the reading finds an unexported
// sentinel reaching an exported method by each way it can.
func TestR105SentinelReadingSeesTheShapes(t *testing.T) {
	src := `package p
import ("errors"; "fmt")
var errBusy = errors.New("busy")
var ErrOut = errors.New("out")
type Editor struct{}
type Event struct{ Err error }
func (e *Editor) A() error { return errBusy }
func (e *Editor) B() error { err := errBusy; return err }
func (e *Editor) C() error { return fmt.Errorf("%w: %w", ErrOut, errBusy) }
func (e *Editor) D() error { return errors.Join(ErrOut, errBusy) }
func (e *Editor) E() error { return e.helper() }
func (e *Editor) helper() error { return fmt.Errorf("x: %w", errBusy) }
func (e *Editor) F() (err error) { err = errBusy; return }
func (e *Editor) G() { e.post(Event{Err: errBusy}) }
func (e *Editor) post(Event) {}
func (e *Editor) OK1() error { return fmt.Errorf("%w: %v", ErrOut, errBusy) }
func (e *Editor) OK2() error { if errors.Is(errBusy, errBusy) { return ErrOut }; return nil }
func (e *Editor) ok3() error { return errBusy }
`
	p := readSentinelSource(t, src)
	var got []string
	for key := range p.taints {
		if p.exported[key] {
			got = append(got, key)
		}
	}
	if len(p.events) > 0 {
		got = append(got, "event")
	}
	sort.Strings(got)
	if want := "Editor.A Editor.B Editor.C Editor.D Editor.E Editor.F event"; strings.Join(got, " ") != want {
		t.Errorf("the reading found %q, want %q", strings.Join(got, " "), want)
	}
}

type sentinelPkg struct {
	sentinels map[string]bool // unexported package-level error variables
	funcs     map[string]*ast.FuncDecl
	exported  map[string]bool   // exported functions, and exported methods of exported types
	fields    map[string]string // "Type.field" → type name
	taints    map[string]string // function → which sentinel its error result may carry
	events    []string          // an Event built with an Err that carries one
	fset      *token.FileSet
}

func readSentinels(t *testing.T, glob string) *sentinelPkg {
	t.Helper()
	files, err := filepath.Glob(glob)
	if err != nil || len(files) == 0 {
		t.Fatalf("no source in %s", glob)
	}
	fset := token.NewFileSet()
	var parsed []*ast.File
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, f)
	}
	return newSentinelPkg(fset, parsed)
}

func readSentinelSource(t *testing.T, src string) *sentinelPkg {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	return newSentinelPkg(fset, []*ast.File{f})
}

func newSentinelPkg(fset *token.FileSet, files []*ast.File) *sentinelPkg {
	p := &sentinelPkg{sentinels: map[string]bool{}, funcs: map[string]*ast.FuncDecl{}, exported: map[string]bool{},
		fields: map[string]string{}, taints: map[string]string{}, fset: fset}
	for _, f := range files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					switch sp := sp.(type) {
					case *ast.ValueSpec:
						for i, n := range sp.Names {
							if i < len(sp.Values) && !ast.IsExported(n.Name) && sentinelMaker(sp.Values[i]) {
								p.sentinels[n.Name] = true
							}
						}
					case *ast.TypeSpec:
						if st, ok := sp.Type.(*ast.StructType); ok {
							for _, fl := range st.Fields.List {
								for _, n := range fl.Names {
									p.fields[sp.Name.Name+"."+n.Name] = r101TypeName(fl.Type)
								}
							}
						}
					}
				}
			case *ast.FuncDecl:
				key := r101FuncKey(d)
				p.funcs[key] = d
				recv := ""
				if d.Recv != nil && len(d.Recv.List) > 0 {
					recv = r101TypeName(d.Recv.List[0].Type)
				}
				if ast.IsExported(d.Name.Name) && (recv == "" || ast.IsExported(recv)) {
					p.exported[key] = true
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for key, fd := range p.funcs {
			if fd.Body == nil || p.taints[key] != "" {
				continue
			}
			if why := p.readFunc(fd, false); why != "" {
				p.taints[key], changed = why, true
			}
		}
	}
	for _, fd := range p.funcs {
		if fd.Body != nil {
			p.readFunc(fd, true)
		}
	}
	return p
}

// sentinelMaker: v is errors.New(...) or fmt.Errorf(...).
func sentinelMaker(v ast.Expr) bool {
	c, ok := v.(*ast.CallExpr)
	if !ok {
		return false
	}
	switch r101Text(c.Fun) {
	case "errors.New", "fmt.Errorf":
		return true
	}
	return false
}

// readFunc: the sentinel fd's results may carry ("" none); with events,
// it records the Events built with one in Err instead.
func (p *sentinelPkg) readFunc(fd *ast.FuncDecl, events bool) string {
	tainted := map[*ast.Object]string{}
	var named []*ast.Object
	if fd.Type.Results != nil {
		for _, fl := range fd.Type.Results.List {
			for _, n := range fl.Names {
				if n.Obj != nil {
					named = append(named, n.Obj)
				}
			}
		}
	}
	recvType := map[*ast.Object]string{}
	if fd.Recv != nil {
		for _, fl := range fd.Recv.List {
			for _, n := range fl.Names {
				if n.Obj != nil {
					recvType[n.Obj] = r101TypeName(fl.Type)
				}
			}
		}
	}
	var why string
	for range 3 { // assignments in loops and closures reach uses before them
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for i, l := range x.Lhs {
					id, ok := l.(*ast.Ident)
					if !ok || id.Obj == nil {
						continue
					}
					var r ast.Expr
					switch {
					case len(x.Rhs) == len(x.Lhs):
						r = x.Rhs[i]
					case len(x.Rhs) == 1:
						r = x.Rhs[0]
					}
					if w := p.carries(r, tainted, recvType); w != "" {
						tainted[id.Obj] = w
					}
				}
			case *ast.ValueSpec:
				for i, id := range x.Names {
					if i < len(x.Values) && id.Obj != nil {
						if w := p.carries(x.Values[i], tainted, recvType); w != "" {
							tainted[id.Obj] = w
						}
					}
				}
			case *ast.CompositeLit:
				if events && r101Text(x.Type) == "Event" {
					for _, el := range x.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok && r101Text(kv.Key) == "Err" {
							if w := p.carries(kv.Value, tainted, recvType); w != "" {
								p.events = append(p.events, p.fset.Position(x.Pos()).String()+": an Event's Err carries "+w)
							}
						}
					}
				}
			case *ast.ReturnStmt:
				if why != "" {
					return true
				}
				if len(x.Results) == 0 {
					for _, o := range named {
						if w := tainted[o]; w != "" {
							why = w
						}
					}
				}
				for _, r := range x.Results {
					if w := p.carries(r, tainted, recvType); w != "" {
						why = w
					}
				}
			}
			return true
		})
	}
	return why
}

// carries: the sentinel e's value may carry, "" none.
func (p *sentinelPkg) carries(e ast.Expr, tainted map[*ast.Object]string, recvType map[*ast.Object]string) string {
	switch x := e.(type) {
	case nil:
		return ""
	case *ast.ParenExpr:
		return p.carries(x.X, tainted, recvType)
	case *ast.Ident:
		if x.Obj != nil {
			if w := tainted[x.Obj]; w != "" {
				return w
			}
			if vs, ok := x.Obj.Decl.(*ast.ValueSpec); ok && p.sentinels[x.Name] && sentinelMakerIn(vs) {
				return x.Name
			}
			return ""
		}
		if p.sentinels[x.Name] {
			return x.Name
		}
	case *ast.CallExpr:
		switch r101Text(x.Fun) {
		case "fmt.Errorf":
			return p.wrapped(x, tainted, recvType)
		case "errors.Join":
			for _, a := range x.Args {
				if w := p.carries(a, tainted, recvType); w != "" {
					return w
				}
			}
			return ""
		}
		if key := p.callee(x, recvType); key != "" {
			if w := p.taints[key]; w != "" {
				return w + " (through " + key + ")"
			}
		}
	}
	return ""
}

func sentinelMakerIn(vs *ast.ValueSpec) bool {
	for _, v := range vs.Values {
		if sentinelMaker(v) {
			return true
		}
	}
	return false
}

// wrapped: the sentinel a fmt.Errorf's %w arguments carry.
func (p *sentinelPkg) wrapped(c *ast.CallExpr, tainted map[*ast.Object]string, recvType map[*ast.Object]string) string {
	if len(c.Args) == 0 {
		return ""
	}
	lit, ok := c.Args[0].(*ast.BasicLit)
	var verbs []byte
	if ok {
		f, err := strconv.Unquote(lit.Value)
		if err == nil {
			for i := 0; i < len(f); i++ {
				if f[i] != '%' {
					continue
				}
				i++
				for i < len(f) && strings.IndexByte("+-# 0123456789.*[]", f[i]) >= 0 {
					i++
				}
				if i < len(f) && f[i] != '%' {
					verbs = append(verbs, f[i])
				}
			}
		}
	}
	for i, a := range c.Args[1:] {
		if ok && i < len(verbs) && verbs[i] != 'w' {
			continue // %v and the rest keep the text only
		}
		if w := p.carries(a, tainted, recvType); w != "" {
			return w
		}
	}
	return ""
}

// callee is the package function c calls ("Type.method" or "func"), when
// the receiver's type is known.
func (p *sentinelPkg) callee(c *ast.CallExpr, recvType map[*ast.Object]string) string {
	switch fn := c.Fun.(type) {
	case *ast.Ident:
		if fn.Obj == nil && p.funcs[fn.Name] != nil {
			return fn.Name
		}
	case *ast.SelectorExpr:
		if t := p.typeOf(fn.X, recvType); t != "" && p.funcs[t+"."+fn.Sel.Name] != nil {
			return t + "." + fn.Sel.Name
		}
	}
	return ""
}

func (p *sentinelPkg) typeOf(e ast.Expr, recvType map[*ast.Object]string) string {
	switch x := e.(type) {
	case *ast.Ident:
		if x.Obj == nil {
			return ""
		}
		if t := recvType[x.Obj]; t != "" {
			return t
		}
		if fl, ok := x.Obj.Decl.(*ast.Field); ok {
			return r101TypeName(fl.Type)
		}
	case *ast.SelectorExpr:
		if t := p.typeOf(x.X, recvType); t != "" {
			return p.fields[t+"."+x.Sel.Name]
		}
	case *ast.ParenExpr:
		return p.typeOf(x.X, recvType)
	}
	return ""
}
