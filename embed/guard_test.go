package embed

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Front's ruling (2026-11-26, on R100): a panic in the editor's own code
// inside any exported method never reaches the caller. Every exported
// method of *Editor, and New, starts with the one guard:
//
//	defer safego.Catch("embed: Editor.Name", e.caught(&err or nil))
//
// This fails for a new exported method without it (or with another name
// in the report).
func TestEveryExportedMethodIsGuarded(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		af, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range af.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || !fd.Name.IsExported() {
				continue
			}
			want := ""
			switch {
			case fd.Recv == nil && fd.Name.Name == "New":
				want = "embed: New"
			case fd.Recv != nil && recvIs(fd.Recv, "Editor"):
				want = "embed: Editor." + fd.Name.Name
			default:
				continue
			}
			seen++
			if !guardedBy(fd, want, fd.Recv != nil) {
				t.Errorf("%s: %s does not start with defer safego.Catch(%q, e.caught(...))", fset.Position(fd.Pos()), fd.Name.Name, want)
			}
		}
	}
	if seen < 30 {
		t.Fatalf("only %d exported methods found: the test is not looking at the package", seen)
	}
}

func recvIs(fl *ast.FieldList, name string) bool {
	if len(fl.List) != 1 {
		return false
	}
	st, ok := fl.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := st.X.(*ast.Ident)
	return ok && id.Name == name
}

// guardedBy: the body's first statement is defer safego.Catch(want, ...),
// the handler e.caught(...) for a method.
func guardedBy(fd *ast.FuncDecl, want string, method bool) bool {
	if fd.Body == nil || len(fd.Body.List) == 0 {
		return false
	}
	ds, ok := fd.Body.List[0].(*ast.DeferStmt)
	if !ok {
		return false
	}
	sel, ok := ds.Call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Catch" || len(ds.Call.Args) != 2 {
		return false
	}
	if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "safego" {
		return false
	}
	if lit, ok := ds.Call.Args[0].(*ast.BasicLit); !ok || lit.Value != `"`+want+`"` {
		return false
	}
	if !method {
		return true
	}
	h, ok := ds.Call.Args[1].(*ast.CallExpr)
	if !ok {
		return false
	}
	hs, ok := h.Fun.(*ast.SelectorExpr)
	return ok && hs.Sel.Name == "caught"
}

// panickyView is a view whose calls panic (a bug in the view's code,
// reached from an exported method on the host's thread).
type panickyView struct{ surface }

func (panickyView) SetFrame(x, y, w, h float32) { panic("view SetFrame bug") }
func (panickyView) Focused() bool               { panic("view Focused bug") }

// A panic inside exported methods stays in the editor: the caller gets
// zero values or ErrStopped, the editor stops, reported once, and every
// later call returns.
func TestExportedMethodPanicStopsEditor(t *testing.T) {
	hcLax(t)
	h := &host{t: t}
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample}), OnEvent: h.onEvent},
		func(c port.Client, o surfaceOptions) (surface, error) {
			s, err := m.make(c, o)
			return panickyView{s}, err
		})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	ed.SetFrame(0, 0, 100, 100) // panics in the view: must not reach here
	if ed.Focused() {
		t.Fatal("Focused after a panic: want the zero value")
	}
	stoppedErr(t, ed.Err(), "Err")
	waitFor(t, "EvStopped", func() bool { return len(h.seen(EvStopped)) == 1 })
	if err := ed.Open("a.go", Lines{}); !errors.Is(err, ErrStopped) {
		t.Fatalf("Open after the stop: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	if n := len(h.seen(EvStopped)); n != 1 {
		t.Fatalf("EvStopped told %d times", n)
	}
	ed.CloseDiscard()
	<-ed.Done()
}

// A host callback's panic is the host's bug: reported once (EvHostPanic),
// Err untouched, and the editor goes on.
func TestHostCallbackPanicReportedOnceEditorGoesOn(t *testing.T) {
	hcLax(t)
	h := &host{t: t}
	var calls int
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample}),
		OnEvent: func(ev Event) {
			h.onEvent(ev)
			calls++
			if ev.Kind != EvHostPanic {
				panic("host OnEvent bug")
			}
		}}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "EvOpened after OnEvent panicked", func() bool { return len(h.seen(EvOpened)) > 0 })
	waitFor(t, "EvHostPanic", func() bool { return len(h.seen(EvHostPanic)) > 0 })
	if err := ed.Open("a.go", Lines{From: 2, To: 2}); err != nil {
		t.Fatalf("Open after a host panic: %v", err)
	}
	waitFor(t, "a second EvOpened", func() bool { return len(h.seen(EvOpened)) > 1 })
	if n := len(h.seen(EvHostPanic)); n != 1 || len(h.seen(EvStopped)) != 0 {
		t.Fatalf("EvHostPanic %d times, EvStopped %d", n, len(h.seen(EvStopped)))
	}
	if err := ed.Err(); err != nil {
		t.Fatalf("Err after a host panic: %v, want nil (the editor's state is sound)", err)
	}
	var pe *PanicError
	if err := h.seen(EvHostPanic)[0].Err; !errors.Is(err, ErrHostPanic) || !errors.As(err, &pe) || !pe.Host || len(pe.Stack) == 0 {
		t.Fatalf("EvHostPanic's Err: %v", err)
	}
	ed.CloseDiscard()
	<-ed.Done()
}
