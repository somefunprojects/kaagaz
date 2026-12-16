package embed

import (
	"go/ast"
	"go/parser"
	"go/token"
	"log"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// R100, review round 2: a panic on any goroutine an embedded editor runs is
// reported to a host, not only logged. Every safego.Go, GoDone, Run and Catch in a
// package embed links names a handler that reports: the owner's (a
// document's, a view's, wire's Options.OnPanic...) or safego.Unowned for
// shared code (embed hands that to every live editor). nil (log only) and
// an empty handler (drop) fail here. internal/safego itself is left out:
// its own drops are for a log writer that panicked.
func TestEveryGoroutineHandlerReports(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}|{{.Dir}}|{{join .GoFiles \",\"}}|{{join .CgoFiles \",\"}}", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	const mod = "github.com/somefunprojects/kaagaz"
	var bad []string
	calls := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "|")
		if len(f) != 4 || !strings.HasPrefix(f[0], mod) || f[0] == mod+"/internal/safego" {
			continue
		}
		for _, name := range strings.Split(f[2]+","+f[3], ",") {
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
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := c.Fun.(*ast.SelectorExpr)
				if !ok || len(c.Args) < 2 {
					return true
				}
				if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "safego" {
					return true
				}
				hi := 1 // the handler's argument
				switch sel.Sel.Name {
				case "Go", "Run", "Catch":
				case "GoDone": // (wg, what, onPanic, fn)
					hi = 2
				default:
					return true
				}
				calls++
				h := c.Args[hi]
				where := rel + ":" + strconv.Itoa(fset.Position(c.Pos()).Line)
				switch h := h.(type) {
				case *ast.Ident:
					if h.Name == "nil" {
						bad = append(bad, where+": nil handler (logged, never reported)")
					}
				case *ast.FuncLit:
					if len(h.Body.List) == 0 {
						bad = append(bad, where+": empty handler (dropped)")
					}
				}
				return true
			})
		}
	}
	if calls < 50 {
		t.Fatalf("only %d safego calls found: the test is not looking at embed's dependencies", calls)
	}
	if len(bad) > 0 {
		t.Errorf("%d panic handlers in packages an embedded editor runs do not report to a host:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// panicWriter is a host's log writer with a bug.
type panicWriter struct{}

func (panicWriter) Write([]byte) (int, error) { panic("host log writer bug") }

// The host's OnEvent panics and so does its log writer (log.SetOutput):
// logging the report must not turn the host's bug into a stop. The editor
// goes on, Err stays nil.
func TestHostPanicWithPanickingLogWriterKeepsEditorRunning(t *testing.T) {
	hcLax(t)
	prev := log.Writer()
	log.SetOutput(panicWriter{})
	defer log.SetOutput(prev)
	var calls atomic.Int32
	m := &fakeMaker{}
	ed, err := newEditor(Options{Root: "/ws", Store: newMemStore(map[string]string{"/ws/a.go": sample}),
		OnEvent: func(Event) { calls.Add(1); panic("host OnEvent bug") }}, m.make)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ed.CloseDiscard(); <-ed.Done() }()
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "OnEvent", func() bool { return calls.Load() >= 2 })
	if ed.fault.Load() != nil || ed.Err() != nil {
		t.Fatalf("the host's OnEvent and log writer panicked: the editor stopped (%v)", ed.Err())
	}
	if ed.hostFault.Load() == nil {
		t.Fatal("the host's panic was not recorded")
	}
	if err := ed.Open("a.go", Lines{From: 2, To: 2}); err != nil {
		t.Fatalf("Open after: %v", err)
	}
}
