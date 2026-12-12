package fyneembed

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

	"fyne.io/fyne/v2/test"

	"github.com/somefunprojects/kaagaz/embed"
)

// Front's ruling (2026-11-26, on R100): a panic in the pane's own code in
// any exported method (Fyne calls them on its main thread) never reaches
// the caller. Every exported method of *Pane and *paneRenderer, and New,
// starts with defer safego.Catch("fyneembed: Type.Name", ...caught(...)).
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
				want = "fyneembed: New"
			case fd.Recv != nil && starRecv(fd.Recv) == "Pane", fd.Recv != nil && starRecv(fd.Recv) == "paneRenderer":
				want = "fyneembed: " + starRecv(fd.Recv) + "." + fd.Name.Name
			default:
				continue
			}
			seen++
			if !startsWithCatch(fd, want) {
				t.Errorf("%s: %s does not start with defer safego.Catch(%q, ...)", fset.Position(fd.Pos()), fd.Name.Name, want)
			}
		}
	}
	if seen < 15 {
		t.Fatalf("only %d exported methods found", seen)
	}
}

func starRecv(fl *ast.FieldList) string {
	if len(fl.List) != 1 {
		return ""
	}
	if st, ok := fl.List[0].Type.(*ast.StarExpr); ok {
		if id, ok := st.X.(*ast.Ident); ok {
			return id.Name
		}
	}
	return ""
}

func startsWithCatch(fd *ast.FuncDecl, want string) bool {
	if fd.Body == nil || len(fd.Body.List) == 0 {
		return false
	}
	ds, ok := fd.Body.List[0].(*ast.DeferStmt)
	if !ok || len(ds.Call.Args) != 2 {
		return false
	}
	sel, ok := ds.Call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Catch" {
		return false
	}
	if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "safego" {
		return false
	}
	lit, ok := ds.Call.Args[0].(*ast.BasicLit)
	return ok && lit.Value == `"`+want+`"`
}

// panicCloser is the editor as the pane calls it, its Close panicking.
type panicCloser struct{ *embed.Editor }

func (panicCloser) Close() error { panic("close bug") }

// A panic in an exported method returns ErrStopped and stops the editor;
// CloseDiscard still ends it.
func TestPaneMethodPanicStopsEditor(t *testing.T) {
	a := test.NewTempApp(t)
	_ = a
	win := test.NewTempWindow(t, nil)
	p, err := New(win, embed.Options{Root: hcRoot(t)}, Options{Sync: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	real := p.emb
	p.ed = panicCloser{real}
	if err := p.Close(); !errors.Is(err, embed.ErrStopped) {
		t.Fatalf("Close that panicked: %v", err)
	}
	if !errors.Is(real.Err(), embed.ErrStopped) {
		t.Fatalf("editor not stopped: %v", real.Err())
	}
	p.CloseDiscard()
	select {
	case <-real.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done never closed")
	}
}

// The host's own callback panicking (OnFocusOut through the pane) is
// reported once and the editor goes on.
func TestPaneHostCallbackPanicEditorGoesOn(t *testing.T) {
	test.NewTempApp(t)
	win := test.NewTempWindow(t, nil)
	told := make(chan error, 8)
	p, err := New(win, embed.Options{Root: hcRoot(t), OnFocusOut: func(bool) { panic("host focus-out bug") },
		OnEvent: func(ev embed.Event) {
			if ev.Kind == embed.EvHostPanic {
				told <- ev.Err
			}
		}}, Options{Sync: 2 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.CloseDiscard()
	p.focusOut(true)
	p.focusOut(false)
	select {
	case err := <-told:
		if !errors.Is(err, embed.ErrHostPanic) {
			t.Fatalf("EvHostPanic's Err: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no EvHostPanic")
	}
	if err := p.Editor().Err(); err != nil {
		t.Fatalf("Err after the host's panic: %v, want nil", err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(told) != 0 {
		t.Fatalf("the host's panic was told %d more times", len(told))
	}
	if err := p.Editor().Open("a.go", embed.Lines{}); err != nil {
		t.Fatalf("Open after the host's panic: %v", err)
	}
}
