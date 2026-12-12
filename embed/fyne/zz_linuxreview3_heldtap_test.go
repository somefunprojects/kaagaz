package fyneembed

// Linux review 3 (2026-11-20), R45's held-press clearing. At f275167:
// TestZZLinuxReview3WindowRefocusKeepsPersonsPress fails;
// TestZZLinuxReview3FyneHeldPressFieldsExist passes (it is the guard that
// fails loudly if a Fyne upgrade renames the private fields R45 and the
// selftest read; today nothing else would: endHeldPress returns ok=false
// and the pane only traces, with tracing off by default).
//
//	cd embed/fyne && go test -run TestZZLinuxReview3 .

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"

	"github.com/somefunprojects/kaagaz/embed"
)

// zzHeldWin is a test window carrying the two fields endHeldPress writes,
// standing in for Fyne's GLFW window.
type zzHeldWin struct {
	fyne.Window
	mousePressed    fyne.CanvasObject
	mouseClickCount int
}

// The view reports OnFocus(true) not only for a press in the view: on X11
// the view re-takes the X focus when the window manager gives the window
// back (giosurface hostEvent FocusIn; zz_linuxreview1), and Cmd-2 / Tab
// focus it too. viewFocus clears Fyne's remembered press on every
// OnFocus(true), so when the person activates the window by clicking the
// terminal (a DoubleTappable), the re-key report clears the terminal's own
// press: its held Tapped finds mousePressed nil and never comes, and the
// person's click on the terminal does not give it the keyboard (R45:
// "focus moves only on the press the person makes").
func TestZZLinuxReview3WindowRefocusKeepsPersonsPress(t *testing.T) {
	r, q := newX11Rig(t)
	hw := &zzHeldWin{Window: r.win}
	r.p.win = hw
	c := r.win.Canvas()
	c.Focus(r.p)
	r.deliver()
	settle(q)
	if !r.ed.focused {
		t.Fatal("precondition: view has the keyboard")
	}
	// The person switches to another application.
	r.nat.key = false
	r.p.FocusLost()
	r.ed.focused = false
	r.p.viewFocus(false, embed.FocusLost)
	settle(q)

	// They come back by clicking the terminal (here the entry, also a
	// DoubleTappable): GLFW's press records it, the release starts the
	// double-tap wait.
	r.p.hostPress() // the native layer reports the person's press first (OnHostPress, R46)
	hw.mousePressed, hw.mouseClickCount = r.left, 1
	// The window manager gives the window back: the view re-takes the X
	// focus it had and reports it, inside the double-tap wait.
	r.nat.key = true
	r.ed.focused = true
	r.p.viewFocus(true, embed.FocusReactivate)
	settle(q)

	if hw.mousePressed != fyne.CanvasObject(r.left) {
		t.Fatalf("a focus report not caused by a press in the view ended the person's press on the terminal (mousePressed %v): its Tapped never comes, the click does not give the terminal the keyboard", hw.mousePressed)
	}
}

// Guard: the private fields endHeldPress (mousePressed, mouseClickCount)
// and the selftest's heldTap (mouseLastClick) read by name exist on the
// GLFW window of the Fyne this module builds with, with the kinds they
// expect. Renamed in an upgrade, R45 stops holding with no other signal.
func TestZZLinuxReview3FyneHeldPressFieldsExist(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "fyne.io/fyne/v2").Output()
	if err != nil {
		t.Fatalf("go list fyne: %v", err)
	}
	dir := filepath.Join(strings.TrimSpace(string(out)), "internal", "driver", "glfw")
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, "window_desktop.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse Fyne's GLFW window: %v", err)
	}
	want := map[string]string{"mousePressed": "fyne.CanvasObject", "mouseLastClick": "fyne.CanvasObject", "mouseClickCount": "int"}
	got := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "window" {
			return true
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return false
		}
		for _, fl := range st.Fields.List {
			typ := ""
			switch x := fl.Type.(type) {
			case *ast.Ident:
				typ = x.Name
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok {
					typ = id.Name + "." + x.Sel.Name
				}
			}
			for _, nm := range fl.Names {
				got[nm.Name] = typ
			}
		}
		return false
	})
	for k, v := range want {
		if got[k] != v {
			t.Errorf("Fyne's GLFW window field %s: %q, want %q (R45 / selftest tapLanded would silently stop working)", k, got[k], v)
		}
	}
}
