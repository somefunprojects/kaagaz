package embed

// Review of R100 (2026-11-26): the source tests (embed's, giosurface's,
// ui's) look at their own trees only. An embedded editor runs code from
// every package embed imports, and several start goroutines with a bare
// `go` or through context.AfterFunc / time.AfterFunc: view/document.go's
// save and reload, filestore.Local's watcher (the default store: it runs
// the document's look and merge), wire's handshake (the host's stream),
// lookup's gopls loops, text/buffer's subscribers. A panic on any of them
// ends the host's process.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Every goroutine started by a package an embedded editor links (embed's
// dependencies in this module, as built here) goes through internal/safego,
// and every AfterFunc callback begins with `defer safego.Catch(...)`
// (cancel funcs aside).
func TestZZRevR100EveryReachableGoroutineIsGuarded(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}|{{.Dir}}|{{join .GoFiles \",\"}}|{{join .CgoFiles \",\"}}", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	const mod = "github.com/somefunprojects/kaagaz"
	var bare []string
	pkgs := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "|")
		if len(f) != 4 || !strings.HasPrefix(f[0], mod) || f[0] == mod+"/internal/safego" {
			continue
		}
		pkgs++
		files := strings.Split(f[2]+","+f[3], ",")
		for _, name := range files {
			if name == "" {
				continue
			}
			fset := token.NewFileSet()
			af, err := parser.ParseFile(fset, filepath.Join(f[1], name), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			rel := strings.TrimPrefix(f[0], mod+"/") + "/" + name
			ast.Inspect(af, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.GoStmt:
					bare = append(bare, rel+":"+zzR100Itoa(fset.Position(n.Pos()).Line)+": go")
				case *ast.CallExpr:
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "AfterFunc" || len(n.Args) != 2 {
						return true
					}
					if x, ok := sel.X.(*ast.Ident); !ok || (x.Name != "time" && x.Name != "context") {
						return true
					}
					if !zzR100Guarded(n.Args[1]) {
						bare = append(bare, rel+":"+zzR100Itoa(fset.Position(n.Pos()).Line)+": "+sel.X.(*ast.Ident).Name+".AfterFunc")
					}
				}
				return true
			})
		}
	}
	if pkgs < 20 {
		t.Fatalf("only %d packages of the module listed: the test is not looking at embed's dependencies", pkgs)
	}
	if len(bare) > 0 {
		t.Errorf("%d goroutines an embedded editor may start without safego (a panic on one ends the host):\n%s", len(bare), strings.Join(bare, "\n"))
	}
}

// guardedFunc: an AfterFunc callback that is a cancel func, or a literal
// whose first statement is `defer safego.Catch(...)`.
func zzR100Guarded(e ast.Expr) bool {
	switch f := e.(type) {
	case *ast.Ident:
		return strings.Contains(strings.ToLower(f.Name), "cancel")
	case *ast.SelectorExpr:
		return strings.Contains(strings.ToLower(f.Sel.Name), "cancel")
	case *ast.FuncLit:
		if len(f.Body.List) == 0 {
			return true
		}
		d, ok := f.Body.List[0].(*ast.DeferStmt)
		if !ok {
			return false
		}
		sel, ok := d.Call.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "Catch"
	}
	return false
}

func zzR100Itoa(n int) string {
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
		if n == 0 {
			return string(b[i:])
		}
	}
}
