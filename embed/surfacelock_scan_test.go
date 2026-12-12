package embed

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// R101, by reading the source: no call into the view or the host is made
// while an editor lock is held, in any non-test file of this package; and
// in embed/fyne, no call at all but a builtin is made while a lock is held
// (the Pane's locks guard maps; a call there is the Editor or Fyne). The
// run-time check (checkCallOut) sees the calls the tests make; this one
// sees a call no test reaches yet.
//
// What it reads, without types (go/ast, the parser's own resolution of
// local names):
//   - A lock is any X.Lock() or X.RLock() with no arguments; X.Unlock() or
//     X.RUnlock() ends it. After defer X.Unlock() it is held to the end of
//     the function. A branch that unlocks and leaves (return, break,
//     continue) does not end it for the code after; a loop left by break
//     carries what is held at the break; a loop's body is read again with
//     what its end holds.
//   - A call out is: a surface method on the view (sf, X.sf, or a local
//     that holds either); a method expression on the surface type
//     (surface.Blur(v)); a local holding a view method or a host callback;
//     any call given the view as an argument (the queue's calls); making
//     the view (mkSurface); an Options callback (OnEvent, Deliver, HostKey,
//     OnFocus, OnFocusOut, OnHostPress, OnCloseOutcome, OpenElsewhere) by
//     any name it was read into, or any call given one.
//   - A call to a function or method of this package that reaches a call
//     out (directly, through deferred calls or closures it calls at once,
//     or through the functions it calls), worked out over the whole
//     package; a method of a package type the package does not declare
//     is taken to reach one (it cannot be read).
//   - A closure called at once, or deferred, is read with the locks held
//     where it is called or deferred; a closure stored, passed on or run
//     by go is read on its own, with none.

// r101SurfaceMethods are the surface interface's methods.
var r101SurfaceMethods = map[string]bool{"SetFrame": true, "SetHidden": true, "SetScale": true, "Focus": true, "Restore": true, "Blur": true, "Focused": true, "Close": true, "Done": true, "Err": true}

// r101HostCallbacks are Options' callbacks into the host.
var r101HostCallbacks = map[string]bool{"OnEvent": true, "Deliver": true, "HostKey": true, "OnFocus": true, "OnFocusOut": true, "OnHostPress": true, "OnCloseOutcome": true, "OpenElsewhere": true}

// r101Builtins are the calls embed/fyne's strict reading allows under a
// lock.
var r101Builtins = map[string]bool{"append": true, "len": true, "cap": true, "make": true, "new": true, "delete": true, "copy": true, "clear": true, "min": true, "max": true}

func TestR101NoCallOutInALockRegion(t *testing.T) {
	for _, dir := range []struct {
		glob   string
		strict bool
	}{{"*.go", false}, {filepath.Join("fyne", "*.go"), true}} {
		files, err := filepath.Glob(dir.glob)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Fatalf("no source in %s", dir.glob)
		}
		fset := token.NewFileSet()
		var faults []string
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			s := &r101Scan{fset: fset, strict: dir.strict}
			ast.Inspect(f, func(n ast.Node) bool {
				switch fn := n.(type) {
				case *ast.FuncDecl:
					if fn.Body != nil {
						s.block(fn.Body.List, map[string]bool{})
					}
				case *ast.FuncLit:
					s.block(fn.Body.List, map[string]bool{})
				}
				return true
			})
			faults = append(faults, s.faults...)
		}
		sort.Strings(faults)
		for _, f := range faults {
			t.Errorf("a call out inside a lock's region (R101): %s", f)
		}
	}
	if p := r101Package(); len(p.reach) < 10 || p.reach["Editor.Focus"] == "" || p.reach["Editor.hostKey"] == "" {
		t.Errorf("the package reading found %d functions that call out (Editor.Focus: %q, Editor.hostKey: %q): it reads less than it says", len(p.reach), p.reach["Editor.Focus"], p.reach["Editor.hostKey"])
	}
}

// TestR101ScanSeesACallInALockRegion: the scan finds the shapes it is for,
// and passes what is not one.
func TestR101ScanSeesACallInALockRegion(t *testing.T) {
	for _, c := range []struct {
		src  string
		want int
	}{
		{`func (e *Editor) a() { e.mu.Lock(); defer e.mu.Unlock(); e.sf.Blur() }`, 1},
		{`func (e *Editor) a() { e.mu.Lock(); if e.closed { e.mu.Unlock(); return }; sf := e.sf; sf.SetHidden(true); e.mu.Unlock() }`, 1},
		{`func (e *Editor) a() { e.mu.Lock(); x := 1; _ = x; e.mu.Unlock(); e.sf.Blur() }`, 0},
		{`func (e *Editor) a() { e.order.Lock(); e.opts.OnEvent(Event{}); e.order.Unlock() }`, 1},
		{`func (e *Editor) a() { e.mu.Lock(); go func() { e.sf.Blur() }(); e.mu.Unlock() }`, 0},
		{`func (e *Editor) a() { e.mu.Lock(); sf, err := e.mkSurface(e.cl, so); e.mu.Unlock() }`, 1},
		{`func (e *Editor) a() { e.mu.Lock(); defer e.mu.Unlock(); switch { case e.closed: return }; e.sf.Focus() }`, 1},
		{`func (e *Editor) a() { e.mu.Lock(); e.toSurface(viewOther, surface.Blur); e.mu.Unlock(); e.callSurface() }`, 0},
		{`func (e *Editor) a() { e.mu.Lock(); ws := e.cl.ws.Load(); ws.Focus(); e.mu.Unlock() }`, 0},  // another package's method: not read
		{`func (e *Editor) a() { e.mu.Lock(); e.helperNobodyWrote(); e.mu.Unlock() }`, 1},             // cannot be read: taken to call out
		{`func (e *Editor) a() { e.mu.Lock(); e.once.Do(func() { e.sf.Blur() }); e.mu.Unlock() }`, 1}, // run before Do returns
		{`func (e *Editor) a() { for { e.mu.Lock(); if e.closed { e.mu.Unlock(); break }; e.mu.Unlock() }; e.sf.Blur() }`, 0},
		{`func (e *Editor) a() { e.mu.Lock(); for _, c := range e.sfq { c.fn(e.sf) }; e.mu.Unlock() }`, 1},
		{`func (e *Editor) a() { for i := 0; i < 2; i++ { if i == 1 { e.sf.Blur() }; e.mu.Lock() }; e.mu.Unlock() }`, 1},
	} {
		got := r101ScanSource(t, c.src, false)
		if len(got) != c.want {
			t.Errorf("the scan found %d calls out under a lock, want %d, in:\n%s\nfound: %v", len(got), c.want, c.src, got)
		}
	}
	// embed/fyne's reading: any call but a builtin
	if got := r101ScanSource(t, `func (p *Pane) a() { themeHub.mu.Lock(); m := make(map[int]int); delete(m, 1); p.ed.Blur(); themeHub.mu.Unlock() }`, true); len(got) != 1 {
		t.Errorf("the strict scan found %v, want the Editor's Blur alone", got)
	}
}

// r101ScanSource scans src (declarations of a package p) as the package
// test does a file.
func r101ScanSource(t *testing.T, src string, strict bool) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", "package p\n"+src, 0)
	if err != nil {
		t.Fatal(err)
	}
	s := &r101Scan{fset: fset, strict: strict}
	ast.Inspect(f, func(n ast.Node) bool {
		switch fn := n.(type) {
		case *ast.FuncDecl:
			if fn.Body != nil {
				s.block(fn.Body.List, map[string]bool{})
			}
		case *ast.FuncLit:
			s.block(fn.Body.List, map[string]bool{})
		}
		return true
	})
	return s.faults
}

// ---------------------------------------------------------------- the package

// r101Pkg is what the scan knows of this package: its types, their
// fields' types, its functions, and which of them reach a call out.
type r101Pkg struct {
	types  map[string]bool
	embeds map[string]bool   // types with an embedded field (their promoted methods are not read)
	fields map[string]string // "Type.field" → the field's type ("" if not a package type)
	funcs  map[string]*ast.FuncDecl
	reach  map[string]string // "Type.method" or "func" → why it reaches a call out
	runs   map[string]bool   // calls a func it is given, now (a func value passed to it runs)
}

var (
	r101PkgOnce sync.Once
	r101PkgInfo *r101Pkg
)

// r101Package reads this package's source once (the test runs in its
// directory).
func r101Package() *r101Pkg {
	r101PkgOnce.Do(func() {
		p := &r101Pkg{types: map[string]bool{}, embeds: map[string]bool{}, fields: map[string]string{}, funcs: map[string]*ast.FuncDecl{}, reach: map[string]string{}, runs: map[string]bool{}}
		r101PkgInfo = p
		files, _ := filepath.Glob("*.go")
		fset := token.NewFileSet()
		var parsed []*ast.File
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				continue
			}
			parsed = append(parsed, f)
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.GenDecl:
					for _, sp := range d.Specs {
						if ts, ok := sp.(*ast.TypeSpec); ok {
							p.types[ts.Name.Name] = true
						}
					}
				case *ast.FuncDecl:
					p.funcs[r101FuncKey(d)] = d
				}
			}
		}
		for _, f := range parsed {
			for _, d := range f.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok {
					continue
				}
				for _, sp := range gd.Specs {
					ts, ok := sp.(*ast.TypeSpec)
					if !ok {
						continue
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok {
						continue
					}
					for _, fl := range st.Fields.List {
						tn := r101TypeName(fl.Type)
						if !p.types[tn] {
							tn = ""
						}
						if len(fl.Names) == 0 {
							p.embeds[ts.Name.Name] = true
						}
						for _, n := range fl.Names {
							p.fields[ts.Name.Name+"."+n.Name] = tn
						}
					}
				}
			}
		}
		// Which functions run a func they are given; then, round after
		// round until nothing changes (what a function holds and hands on
		// depends on what the others reach), which call out themselves or
		// through whom.
		s := &r101Scan{fset: fset, pkg: p, aliases: map[*ast.Object]r101Alias{}}
		for key, fd := range p.funcs {
			if fd.Body != nil {
				s.reads(fd.Body.List)
				p.runs[key] = s.lastRuns
			}
		}
		for changed := true; changed; {
			changed = false
			for key, fd := range p.funcs {
				if fd.Body == nil || p.reach[key] != "" {
					continue
				}
				direct, callees := s.reads(fd.Body.List)
				if direct != "" {
					p.reach[key], changed = direct, true
					continue
				}
				for _, c := range callees {
					if p.reach[c] != "" {
						p.reach[key], changed = c+" ("+p.reach[c]+")", true
						break
					}
				}
			}
		}
	})
	return r101PkgInfo
}

func r101FuncKey(fd *ast.FuncDecl) string {
	if fd.Recv != nil && len(fd.Recv.List) > 0 {
		return r101TypeName(fd.Recv.List[0].Type) + "." + fd.Name.Name
	}
	return fd.Name.Name
}

// r101TypeName is the named type of t, pointers and type arguments taken
// off; "" for any other type.
func r101TypeName(t ast.Expr) string {
	switch x := t.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return r101TypeName(x.X)
	case *ast.IndexExpr:
		return r101TypeName(x.X)
	}
	return ""
}

// ---------------------------------------------------------------- the reading

type r101Alias uint8

const (
	r101NoAlias    r101Alias = iota
	r101View                 // the view
	r101Func                 // a func that calls out: a view method (value or expression), a host callback, a package function that reaches one, a closure that does
	r101ViewHolder           // a value holding the view (a struct, slice, map, array)
	r101FuncHolder           // a value holding a func that calls out
)

type r101Scan struct {
	fset   *token.FileSet
	strict bool // embed/fyne: any call but a builtin is a call out
	faults []string

	pkg     *r101Pkg                  // nil: r101Package()
	aliases map[*ast.Object]r101Alias // locals that hold the view, a view method or a host callback
	seen    map[string]bool
	frames  []*r101Frame // the breakable statements around (loops, switches, selects)

	// reading a whole function for the package (reads): every call out,
	// held or not, and the package functions it calls
	collect  *r101Collect
	lastRuns bool // the last reads: the function calls a func it was given

	// handed: the locks held when this function handed a call out to
	// another goroutine (go, a send); a wait while one is still held is a
	// call out made under it in effect
	handed map[string]bool
}

type r101Collect struct {
	direct  string
	callees []string
	runs    bool
}

// r101Frame is a loop, switch or select a break may leave.
type r101Frame struct {
	label  string
	loop   bool
	breaks []map[string]bool
	conts  []map[string]bool
}

func (s *r101Scan) init() {
	if s.aliases == nil {
		s.aliases = map[*ast.Object]r101Alias{}
	}
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if s.pkg == nil && !s.strict {
		s.pkg = r101Package()
	}
}

// reads reads a function's body for the package: its first call out,
// held or not, and the package functions it calls now.
func (s *r101Scan) reads(stmts []ast.Stmt) (direct string, callees []string) {
	s.init()
	was := s.collect
	s.collect = &r101Collect{}
	defer func() { s.collect = was }()
	s.list(stmts, map[string]bool{"(any)": true})
	s.lastRuns = s.collect.runs
	return s.collect.direct, s.collect.callees
}

// block reads stmts (a function's body) with held the locks held on entry;
// it returns the locks held at its end, and whether it always leaves
// before then.
func (s *r101Scan) block(stmts []ast.Stmt, held map[string]bool) (map[string]bool, bool) {
	s.init()
	frames, handed := s.frames, s.handed
	s.frames, s.handed = nil, nil // a function's breaks and goroutines are its own
	defer func() { s.frames, s.handed = frames, handed }()
	return s.list(stmts, held)
}

func (s *r101Scan) list(stmts []ast.Stmt, held map[string]bool) (map[string]bool, bool) {
	held = r101Clone(held)
	for _, st := range stmts {
		var leaves bool
		held, leaves = s.stmt(st, held, "")
		if leaves {
			return held, true
		}
	}
	return held, false
}

// stmt reads one statement; label is the label it carries, if any.
func (s *r101Scan) stmt(st ast.Stmt, held map[string]bool, label string) (map[string]bool, bool) {
	switch x := st.(type) {
	case *ast.ExprStmt:
		if k, op := r101LockOp(x.X); k != "" {
			held = r101Clone(held)
			held[k] = op
			return held, false
		}
		s.expr(x.X, held)
	case *ast.DeferStmt:
		if k, op := r101LockOp(x.Call); k != "" && !op {
			return held, false // held to the end of the function: as it stands
		}
		// It runs at the function's end, before the deferred Unlocks
		// taken before it: read with what is held here.
		for _, a := range x.Call.Args {
			s.expr(a, held)
		}
		s.call(x.Call, held)
	case *ast.GoStmt:
		for _, a := range x.Call.Args { // evaluated now; the call is not
			s.expr(a, held)
		}
		if sel, ok := x.Call.Fun.(*ast.SelectorExpr); ok {
			s.expr(sel.X, held)
		}
		if s.callsOut(x.Call) {
			s.hand(held)
		}
	case *ast.SendStmt:
		s.expr(x.Chan, held)
		s.expr(x.Value, held)
		if a := s.aliasOf(x.Value); a != r101NoAlias {
			s.hand(held) // the receiver may call it, or call the view, while this one waits
		}
	case *ast.ReturnStmt:
		for _, r := range x.Results {
			s.expr(r, held)
		}
		return held, true
	case *ast.BranchStmt:
		switch x.Tok {
		case token.BREAK:
			if f := s.target(x.Label, false); f != nil {
				f.breaks = append(f.breaks, held)
			}
		case token.CONTINUE:
			if f := s.target(x.Label, true); f != nil {
				f.conts = append(f.conts, held)
			}
		}
		return held, true
	case *ast.BlockStmt:
		return s.list(x.List, held)
	case *ast.LabeledStmt:
		return s.stmt(x.Stmt, held, x.Label.Name)
	case *ast.IfStmt:
		if x.Init != nil {
			held, _ = s.stmt(x.Init, held, "")
		}
		s.expr(x.Cond, held)
		inThen, inElse := held, held
		if k, taken := r101TryLock(x.Cond); k != "" { // if X.TryLock() { held } / if !X.TryLock() { not held } else { held }
			h := r101Clone(held)
			h[k] = true
			if taken {
				inThen = h
			} else {
				inElse = h
			}
		}
		a, aLeaves := s.list(x.Body.List, inThen)
		b, bLeaves := inElse, false
		if x.Else != nil {
			b, bLeaves = s.stmt(x.Else, inElse, "")
		}
		switch {
		case aLeaves && bLeaves:
			return held, true
		case aLeaves:
			return b, false
		case bLeaves:
			return a, false
		}
		return r101Union(a, b), false
	case *ast.ForStmt:
		if x.Init != nil {
			held, _ = s.stmt(x.Init, held, "")
		}
		return s.loop(label, held, x.Cond == nil, func(h map[string]bool) (map[string]bool, bool) {
			if x.Cond != nil {
				s.expr(x.Cond, h)
			}
			end, leaves := s.list(x.Body.List, h)
			if x.Post != nil && !leaves {
				end, _ = s.stmt(x.Post, end, "")
			}
			return end, leaves
		})
	case *ast.RangeStmt:
		s.expr(x.X, held)
		if v, ok := x.Value.(*ast.Ident); ok && v.Obj != nil { // the elements of what holds the view or a func that calls out
			switch s.aliasOf(x.X) {
			case r101ViewHolder:
				s.aliases[v.Obj] = r101View
			case r101FuncHolder:
				s.aliases[v.Obj] = r101Func
			}
		}
		return s.loop(label, held, false, func(h map[string]bool) (map[string]bool, bool) {
			return s.list(x.Body.List, h)
		})
	case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
		return s.branches(st, held, label)
	case *ast.AssignStmt:
		for _, r := range x.Rhs {
			s.expr(r, held)
		}
		for _, l := range x.Lhs {
			if _, ok := l.(*ast.Ident); !ok {
				s.expr(l, held)
			}
		}
		s.bind(x.Lhs, x.Rhs)
	case *ast.DeclStmt:
		if gd, ok := x.Decl.(*ast.GenDecl); ok {
			for _, sp := range gd.Specs {
				if vs, ok := sp.(*ast.ValueSpec); ok {
					for _, v := range vs.Values {
						s.expr(v, held)
					}
					names := make([]ast.Expr, len(vs.Names))
					for i, n := range vs.Names {
						names[i] = n
					}
					s.bind(names, vs.Values)
				}
			}
		}
	default:
		s.expr(st, held)
	}
	return held, false
}

// loop reads a loop's body twice: with what is held on entry, then with
// what its end and its continues hold as well (a lock taken in one turn
// is held in the next). What follows the loop holds what the entry (if
// the loop can end by its condition), the end and the breaks hold.
func (s *r101Scan) loop(label string, held map[string]bool, forever bool, body func(map[string]bool) (map[string]bool, bool)) (map[string]bool, bool) {
	f := &r101Frame{label: label, loop: true}
	s.frames = append(s.frames, f)
	defer func() { s.frames = s.frames[:len(s.frames)-1] }()
	in := held
	var end map[string]bool
	var leaves bool
	for range 2 {
		end, leaves = body(in)
		next := in
		if !leaves {
			next = r101Union(next, end)
		}
		for _, c := range f.conts {
			next = r101Union(next, c)
		}
		in = next
	}
	out := map[string]bool{}
	if !forever {
		out = r101Union(out, in)
	}
	for _, b := range f.breaks {
		out = r101Union(out, b)
	}
	if forever && len(f.breaks) == 0 {
		return held, true // never ends but by return
	}
	return out, false
}

// branches reads a switch, type switch or select.
func (s *r101Scan) branches(st ast.Stmt, held map[string]bool, label string) (map[string]bool, bool) {
	var clauses []ast.Stmt
	taken := false // a clause is always taken: a select's, or a switch's default
	switch y := st.(type) {
	case *ast.SwitchStmt:
		if y.Init != nil {
			held, _ = s.stmt(y.Init, held, "")
		}
		if y.Tag != nil {
			s.expr(y.Tag, held)
		}
		clauses = y.Body.List
	case *ast.TypeSwitchStmt:
		if y.Init != nil {
			held, _ = s.stmt(y.Init, held, "")
		}
		held, _ = s.stmt(y.Assign, held, "") // the guard: x := v.(type)
		clauses = y.Body.List
	case *ast.SelectStmt:
		clauses = y.Body.List
		taken = true
	}
	f := &r101Frame{label: label}
	s.frames = append(s.frames, f)
	defer func() { s.frames = s.frames[:len(s.frames)-1] }()
	out, all := map[string]bool{}, true
	for _, c := range clauses {
		h := held
		var body []ast.Stmt
		switch cc := c.(type) {
		case *ast.CaseClause:
			for _, e := range cc.List {
				s.expr(e, h)
			}
			taken = taken || cc.List == nil
			body = cc.Body
		case *ast.CommClause:
			if cc.Comm != nil {
				h, _ = s.stmt(cc.Comm, h, "")
			}
			body = cc.Body
		}
		end, leaves := s.list(body, h)
		if !leaves {
			out = r101Union(out, end)
			all = false
		}
	}
	for _, b := range f.breaks {
		out = r101Union(out, b)
		all = false
	}
	if !taken {
		out = r101Union(out, held)
		all = false
	}
	if all && len(clauses) > 0 {
		return held, true
	}
	return out, false
}

// target is the frame a break (a loop, switch or select) or a continue (a
// loop) with label leaves.
func (s *r101Scan) target(label *ast.Ident, loop bool) *r101Frame {
	for i := len(s.frames) - 1; i >= 0; i-- {
		f := s.frames[i]
		if label != nil && f.label != label.Name {
			continue
		}
		if loop && !f.loop {
			continue
		}
		return f
	}
	return nil
}

// bind notes the locals that come to hold the view, a func that calls
// out, or a value holding either.
func (s *r101Scan) bind(lhs, rhs []ast.Expr) {
	for i, l := range lhs {
		id, ok := l.(*ast.Ident)
		if !ok || id == nil || id.Obj == nil {
			continue
		}
		var a r101Alias
		switch {
		case len(rhs) == len(lhs):
			a = s.aliasOf(rhs[i])
		case len(rhs) == 1 && i == 1: // v, ok := x.(T), <-ch, m[k]
			if r := s.aliasOf(rhs[0]); r == r101View || r == r101Func {
				a = r
			}
		}
		if a != r101NoAlias && a > s.aliases[id.Obj] {
			s.aliases[id.Obj] = a
		}
	}
}

// aliasOf is what e holds, as the reading knows it.
func (s *r101Scan) aliasOf(e ast.Expr) r101Alias {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return s.aliasOf(x.X)
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return s.aliasOf(x.X)
		}
	case *ast.StarExpr:
		return s.aliasOf(x.X)
	case *ast.Ident:
		if x.Name == "sf" {
			return r101View
		}
		if x.Obj != nil {
			if a := s.aliases[x.Obj]; a != r101NoAlias {
				return a
			}
			if fl, ok := x.Obj.Decl.(*ast.Field); ok && r101TypeName(fl.Type) == "surface" {
				return r101View
			}
			return r101NoAlias
		}
		if p := s.pkg; p != nil && p.reach[x.Name] != "" { // a package function's value
			return r101Func
		}
	case *ast.SelectorExpr:
		if x.Sel.Name == "sf" {
			return r101View
		}
		switch base := s.aliasOf(x.X); {
		case r101SurfaceMethods[x.Sel.Name] && (base == r101View || r101IsSurfaceType(x.X)):
			return r101Func // a method value or expression of the view
		case base == r101ViewHolder:
			return r101View // a field of what holds the view
		case base == r101FuncHolder:
			return r101Func
		}
		if r101HostCallbacks[x.Sel.Name] {
			return r101Func
		}
		if p := s.pkg; p != nil {
			if t := s.typeOf(x.X); t != "" && p.reach[t+"."+x.Sel.Name] != "" {
				return r101Func // a package method's value
			}
		}
	case *ast.IndexExpr:
		switch s.aliasOf(x.X) {
		case r101ViewHolder:
			return r101View
		case r101FuncHolder:
			return r101Func
		}
	case *ast.IndexListExpr:
		return s.aliasOf(x.X)
	case *ast.TypeAssertExpr:
		if r101TypeName(x.Type) == "surface" {
			return r101View
		}
		return s.aliasOf(x.X)
	case *ast.CompositeLit:
		holds := r101NoAlias
		for _, el := range x.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				el = kv.Value
			}
			switch s.aliasOf(el) {
			case r101View, r101ViewHolder:
				holds = r101ViewHolder
			case r101Func, r101FuncHolder:
				if holds == r101NoAlias {
					holds = r101FuncHolder
				}
			}
		}
		return holds
	case *ast.FuncLit:
		if s.litCallsOut(x) {
			return r101Func
		}
	}
	return r101NoAlias
}

// isView: e is the view (sf, X.sf, a local or field holding it, a
// parameter of the surface type, an assertion to it).
func (s *r101Scan) isView(e ast.Expr) bool { return s.aliasOf(e) == r101View }

// litCallsOut: running lit calls out (directly or through the package).
func (s *r101Scan) litCallsOut(lit *ast.FuncLit) bool {
	was, wasRuns := s.collect, s.lastRuns
	s.collect = &r101Collect{}
	frames := s.frames
	s.frames = nil
	s.list(lit.Body.List, map[string]bool{"(any)": true})
	s.frames = frames
	c := s.collect
	s.collect, s.lastRuns = was, wasRuns
	if c.direct != "" {
		return true
	}
	for _, k := range c.callees {
		if s.pkg != nil && s.pkg.reach[k] != "" {
			return true
		}
	}
	return false
}

// callsOut: the call c, made (now or by go), calls out.
func (s *r101Scan) callsOut(c *ast.CallExpr) bool {
	if lit, ok := c.Fun.(*ast.FuncLit); ok {
		return s.litCallsOut(lit)
	}
	was := s.collect
	s.collect = &r101Collect{}
	what, callee := s.callOut(c)
	s.collect = was
	return what != "" || callee != "" && s.pkg != nil && s.pkg.reach[callee] != ""
}

// hand notes that, holding held, this function handed a call out to
// another goroutine.
func (s *r101Scan) hand(held map[string]bool) {
	for k, h := range held {
		if h {
			if s.handed == nil {
				s.handed = map[string]bool{}
			}
			s.handed[k] = true
		}
	}
}

// waits reports a wait (a receive, a select, a Wait()) made while a lock
// that was held when a call out was handed to another goroutine is still
// held: that goroutine's call out is made under the lock, in effect.
func (s *r101Scan) waits(n ast.Node, held map[string]bool) {
	if s.collect != nil {
		return
	}
	var locks []string
	for k, h := range held {
		if h && s.handed[k] {
			locks = append(locks, k)
		}
	}
	if len(locks) == 0 {
		return
	}
	sort.Strings(locks)
	s.fault(n, "a wait for another goroutine handed a call out", locks)
}

func (s *r101Scan) fault(n ast.Node, what string, locks []string) {
	f := fmt.Sprintf("%s: %s holding %s", s.fset.Position(n.Pos()), what, strings.Join(locks, ", "))
	if !s.seen[f] {
		s.seen[f] = true
		s.faults = append(s.faults, f)
	}
}

// r101IsSurfaceType: e names the surface type (a method expression on it).
func r101IsSurfaceType(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "surface" && id.Obj == nil
}

// expr reads the calls in n (not inside closures, which run later unless
// called at once).
func (s *r101Scan) expr(n ast.Node, held map[string]bool) {
	if n == nil {
		return
	}
	ast.Inspect(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.UnaryExpr:
			if x.Op == token.ARROW {
				s.waits(x, held)
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Wait" && len(x.Args) == 0 {
				s.waits(x, held)
			}
			s.call(x, held)
			for _, a := range x.Args {
				s.expr(a, held)
			}
			s.expr(x.Fun, held)
			return false
		}
		return true
	})
}

// call reads one call made now with held.
func (s *r101Scan) call(c *ast.CallExpr, held map[string]bool) {
	if lit, ok := c.Fun.(*ast.FuncLit); ok { // a closure called now: its body runs here
		for _, a := range c.Args {
			s.expr(a, held)
		}
		s.now(lit, held)
		return
	}
	if r101RunsNow(c) { // a closure handed to a helper that runs it before returning
		for _, a := range c.Args {
			if lit, ok := a.(*ast.FuncLit); ok {
				s.now(lit, held)
			}
		}
	}
	if k, _ := r101LockOp(c); k != "" {
		return
	}
	what, callee := s.callOut(c)
	if s.collect != nil {
		if what != "" && s.collect.direct == "" {
			s.collect.direct = what
		}
		if callee != "" {
			s.collect.callees = append(s.collect.callees, callee)
		}
		return
	}
	if what == "" {
		return
	}
	var locks []string
	for k, h := range held {
		if h {
			locks = append(locks, k)
		}
	}
	if len(locks) == 0 {
		return
	}
	sort.Strings(locks)
	s.fault(c, what, locks)
}

// now reads a closure's body as run here, with held.
func (s *r101Scan) now(lit *ast.FuncLit, held map[string]bool) {
	frames := s.frames
	s.frames = nil
	s.list(lit.Body.List, held)
	s.frames = frames
}

// r101RunsNow: c runs the closures it is given before it returns
// (safego.Call and Run, a sync.Once's Do, slices' and sort's helpers).
func r101RunsNow(c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch r101Text(sel.X) {
	case "safego":
		return sel.Sel.Name == "Call" || sel.Sel.Name == "Run"
	case "slices", "sort":
		return true
	}
	return sel.Sel.Name == "Do" && len(c.Args) == 1
}

// callOut names c if it is a call out (what), and the package function it
// calls, if any (callee: the package reading follows it).
func (s *r101Scan) callOut(c *ast.CallExpr) (what, callee string) {
	if s.strict {
		if id, ok := c.Fun.(*ast.Ident); ok && r101Builtins[id.Name] && id.Obj == nil {
			return "", ""
		}
		if _, ok := c.Fun.(*ast.ArrayType); ok { // a conversion
			return "", ""
		}
		return "a call (" + r101Text(c.Fun) + ")", ""
	}
	if s.collect != nil {
		if id, ok := c.Fun.(*ast.Ident); ok && id.Obj != nil {
			if fl, ok := id.Obj.Decl.(*ast.Field); ok {
				if _, fn := fl.Type.(*ast.FuncType); fn {
					s.collect.runs = true // it calls a func it was given
				}
			}
		}
	}
	// what the call is given: the view or what holds it, always; a func
	// that calls out, unless the callee is this package's and never runs
	// what it is given now (the queue's toSurface stores it)
	given := r101NoAlias
	for _, a := range c.Args {
		if _, lit := a.(*ast.FuncLit); lit {
			continue // a closure handed on: read as run later (r101RunsNow for those run now)
		}
		switch k := s.aliasOf(a); k {
		case r101View, r101ViewHolder:
			return "a call given the view (" + r101Text(c.Fun) + ")", ""
		case r101Func, r101FuncHolder:
			given = k
		}
	}
	if given != r101NoAlias && !s.storesOnly(c) {
		return "a call given a func that calls out (" + r101Text(c.Fun) + ")", ""
	}
	if s.aliasOf(c.Fun) == r101Func && !s.byName(c.Fun) {
		return "a func that calls out, called through " + r101Text(c.Fun), ""
	}
	switch fn := c.Fun.(type) {
	case *ast.Ident:
		if fn.Obj == nil || fn.Obj.Kind == ast.Fun {
			if p := s.pkg; p != nil && p.funcs[fn.Name] != nil {
				if why := p.reach[fn.Name]; why != "" && s.collect == nil {
					return fn.Name + ", which calls out (" + why + ")", fn.Name
				}
				return "", fn.Name
			}
		}
	case *ast.SelectorExpr:
		name := fn.Sel.Name
		switch {
		case name == "mkSurface":
			return "making the view (" + r101Text(fn) + ")", ""
		case r101SurfaceMethods[name] && s.isView(fn.X):
			return "the view's " + name, ""
		case r101IsSurfaceType(fn.X):
			return "the view's " + name + " (method expression)", ""
		case r101HostCallbacks[name]:
			return "the host's " + name, ""
		}
		p := s.pkg
		if p == nil {
			return "", ""
		}
		t := s.typeOf(fn.X)
		if t == "" || !p.types[t] {
			return "", "" // not a package type's method: not read (another package's, or a value's)
		}
		key := t + "." + name
		if p.funcs[key] != nil {
			if why := p.reach[key]; why != "" && s.collect == nil {
				return key + ", which calls out (" + why + ")", key
			}
			return "", key
		}
		if _, field := p.fields[key]; field || p.embeds[t] {
			return "", "" // a func-valued field, or a promoted method: not read
		}
		if s.collect == nil {
			return key + ", which this package does not declare (cannot be read: taken to call out)", ""
		}
	}
	return "", ""
}

// byName: fun is read below by its name: a package function, or a method
// on a value of a package type (the view's and the host's included).
func (s *r101Scan) byName(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Obj == nil
	case *ast.SelectorExpr:
		return s.pkg != nil && s.typeOf(f.X) != ""
	}
	return false
}

// storesOnly: c's callee is a builtin, or a function of this package that
// never calls a func it is given (it stores it: toSurface, client.do).
func (s *r101Scan) storesOnly(c *ast.CallExpr) bool {
	if id, ok := c.Fun.(*ast.Ident); ok && id.Obj == nil && r101Builtins[id.Name] {
		return true // append, copy, ...: a builtin runs nothing it is given
	}
	p := s.pkg
	if p == nil {
		return false
	}
	key := ""
	switch fn := c.Fun.(type) {
	case *ast.Ident:
		if fn.Obj == nil || fn.Obj.Kind == ast.Fun {
			key = fn.Name
		}
	case *ast.SelectorExpr:
		if t := s.typeOf(fn.X); t != "" {
			key = t + "." + fn.Sel.Name
		}
	}
	return key != "" && p.funcs[key] != nil && !p.runs[key]
}

// r101TryLock: cond is X.TryLock() (taken: true) or !X.TryLock() (false).
func r101TryLock(cond ast.Expr) (key string, taken bool) {
	taken = true
	if u, ok := cond.(*ast.UnaryExpr); ok && u.Op == token.NOT {
		cond, taken = u.X, false
	}
	call, ok := cond.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "TryLock" && sel.Sel.Name != "TryRLock" {
		return "", false
	}
	return r101Text(sel.X), taken
}

// typeOf is the package type of e, when the parser's resolution and the
// package's field types tell it: a receiver or parameter (its declared
// type), or a field of one.
func (s *r101Scan) typeOf(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return s.typeOf(x.X)
	case *ast.Ident:
		if x.Obj == nil {
			return ""
		}
		if fl, ok := x.Obj.Decl.(*ast.Field); ok {
			return r101TypeName(fl.Type)
		}
	case *ast.SelectorExpr:
		if t := s.typeOf(x.X); t != "" && s.pkg != nil {
			return s.pkg.fields[t+"."+x.Sel.Name]
		}
	}
	return ""
}

// r101LockOp: e is X.Lock() or X.RLock() (lock: true), or X.Unlock() or
// X.RUnlock() (false), with no arguments: the lock's key (X as written).
func r101LockOp(e ast.Expr) (key string, lock bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return "", false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	switch sel.Sel.Name {
	case "Lock", "RLock":
		lock = true
	case "Unlock", "RUnlock":
	default:
		return "", false
	}
	k := r101Text(sel.X)
	if k == "?" {
		return "", false
	}
	return k, lock
}

// r101Text is e as source text, roughly (a key, a name in a report).
func r101Text(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return r101Text(x.X) + "." + x.Sel.Name
	case *ast.ParenExpr:
		return r101Text(x.X)
	case *ast.StarExpr:
		return "*" + r101Text(x.X)
	case *ast.CallExpr:
		return r101Text(x.Fun) + "()"
	case *ast.IndexExpr:
		return r101Text(x.X) + "[]"
	case *ast.FuncLit:
		return "func literal"
	}
	return "?"
}

func r101Clone(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func r101Union(a, b map[string]bool) map[string]bool {
	out := r101Clone(a)
	for k, v := range b {
		out[k] = out[k] || v
	}
	return out
}

// TestR101ScanReadsThePackage: the package reading knows the helpers that
// reach a call out, and those that do not.
func TestR101ScanReadsThePackage(t *testing.T) {
	p := r101Package()
	for _, k := range []string{"Editor.Focus", "Editor.Blur", "Editor.SetFrame", "Editor.Attach", "Editor.callSurface", "Editor.hostKey", "Editor.close", "Editor.Err", "Editor.Focused"} {
		if p.reach[k] == "" {
			t.Errorf("%s is not known to call out", k)
		}
	}
	// hostPort.Send: the host's Deliver runs on a goroutine of its own
	// (deliverWithin, R105), never under Send's caller.
	for _, k := range []string{"Editor.toSurface", "Editor.post", "Editor.tell", "client.install", "client.wakeUp", "Editor.bk", "hostPort.Send"} {
		if why := p.reach[k]; why != "" {
			t.Errorf("%s is taken to call out (%s): it queues or hands the call to a goroutine", k, why)
		}
	}
	if os.Getenv("R101_SCAN_LIST") != "" {
		var keys []string
		for k, v := range p.reach {
			keys = append(keys, k+": "+v)
		}
		sort.Strings(keys)
		t.Log(strings.Join(keys, "\n"))
	}
}
