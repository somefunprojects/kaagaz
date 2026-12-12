package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Review 6 of the save path, R35 bound 2 end to end: "never left in the
// user's tree after a clean exit". The move out of the tree is
// filestore.Local.Tidy, called by view.Document.Close, called by
// ui.Workspace.Close, called by ui.Loop.Close, called by the window's
// OnClose (windowOptions). These two tests ask whether a clean exit of the
// real program reaches that chain at all.
//
// They read sources instead of quitting a window: the fact is about the
// Mac's own quit path (R30 layer T4), and this review was not to open
// windows. They are a stand-in until a T4 test presses cmd-Q; what they
// assert is what such a test would find by the reading below.

func rev6GioDir(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "gioui.org").Output()
	if err != nil {
		t.Skipf("cannot find the gioui.org module: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// cmd-Q, the way a Mac program is quit. Gio's menu gives the key to
// [NSApp terminate:] (app/os_macos.m), its application delegate implements
// neither applicationShouldTerminate: nor applicationWillTerminate:, and
// terminate: then ends the process from inside AppKit: the window is never
// closed, app.DestroyEvent never arrives, giosurface.Run never returns, so
// Options.OnClose is never called. Nothing in backend/giosurface or cmd/dt
// hooks the termination either. So after cmd-S, cmd-Q beside a writer that
// holds the file, ".dtsave-…-c" stays in the user's tree (and a save still
// in flight is killed, a comment being typed is not kept as a draft).
// Closing the window with its red button does run the chain.
func TestZZRev6QuitKeyReachesTheClosePath(t *testing.T) {
	gio, err := os.ReadFile(filepath.Join(rev6GioDir(t), "app", "os_macos.m"))
	if err != nil {
		t.Skip(err)
	}
	if !regexp.MustCompile(`action:@selector\(terminate:\)\s*keyEquivalent:@"q"`).Match(gio) {
		t.Skip("this Gio does not bind cmd-Q to terminate: any more; read its quit path again")
	}
	hook := regexp.MustCompile(`applicationShouldTerminate|applicationWillTerminate|NSApplicationWillTerminateNotification`)
	if hook.Match(gio) {
		return // Gio itself hears of the termination
	}
	for _, dir := range []string{".", "../../backend/giosurface", "../../backend/giosurface/keyhook"} {
		es, _ := os.ReadDir(dir)
		for _, e := range es {
			n := e.Name()
			if strings.HasSuffix(n, "_test.go") || !(strings.HasSuffix(n, ".go") || strings.HasSuffix(n, ".m") || strings.HasSuffix(n, ".h")) {
				continue
			}
			if b, _ := os.ReadFile(filepath.Join(dir, n)); hook.Match(b) {
				return // we hear of it
			}
		}
	}
	t.Errorf("cmd-Q is [NSApp terminate:] (gioui.org app/os_macos.m) and nothing hears of the termination: OnClose, and with it Loop.Close, Document.Close and Tidy, does not run on the Mac's ordinary quit")
}

// dt -bare FILE opens one document on the real store and a window with no
// OnClose at all: its document is never closed, so nothing a save kept is
// ever moved out of the tree by this mode, however it is quit.
func TestZZRev6BareEditorClosesItsDocument(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "window.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	opens, bare := false, 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, _ := sel.X.(*ast.Ident)
		switch {
		case pkg != nil && pkg.Name == "view" && sel.Sel.Name == "OpenDocument":
			opens = true
		case pkg != nil && pkg.Name == "giosurface" && sel.Sel.Name == "Main" && len(call.Args) == 2:
			lit, ok := call.Args[1].(*ast.CompositeLit)
			if !ok {
				return true // options built elsewhere (the loop's windowOptions)
			}
			has := false
			for _, el := range lit.Elts {
				if kv, ok := el.(*ast.KeyValueExpr); ok {
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "OnClose" {
						has = true
					}
				}
			}
			if !has {
				bare++
				t.Errorf("%s: a window is opened with no OnClose", fset.Position(call.Pos()))
			}
		}
		return true
	})
	if !opens {
		t.Skip("window.go opens no document any more")
	}
	if bare > 0 {
		t.Errorf("window.go opens a document on the real store (view.OpenDocument) and never closes it: R35 bound 2 does not hold for dt -bare")
	}
}
