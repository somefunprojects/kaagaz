package embed

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// Reviewer (R101): shapes of a call out under an editor lock that
// the source scan (surfacelock_scan_test.go) does not see. Each is a way
// a later change could put a view or host call back under e.mu without
// any test failing: the run-time checker sees only the calls the tests
// reach, and only the locks it probes.
func TestZZRevR101ScanBlindSpots(t *testing.T) {
	cases := []struct{ name, fn string }{
		// The view under another name than sf: an interface value is
		// passed around (callSurface's own fn(sf) is this shape).
		{"view under another name", `func (e *Editor) x() { e.mu.Lock(); view := e.sf; view.Blur(); e.mu.Unlock() }`},
		// A method expression, the form toSurface takes (surface.Focus).
		{"method expression", `func (e *Editor) x() { e.mu.Lock(); surface.Blur(e.sf); e.mu.Unlock() }`},
		// A method value called later in the region.
		{"method value", `func (e *Editor) x() { e.mu.Lock(); blur := e.sf.Blur; blur(); e.mu.Unlock() }`},
		// The queue drained under the lock: the regression R101's design
		// invites (the queued closures run where they are called).
		{"queue drained under the lock", `func (e *Editor) x() { e.mu.Lock(); for _, fn := range e.sfq { fn(e.sf) }; e.mu.Unlock() }`},
		// A function literal called at once is not "run later".
		{"closure called at once", `func (e *Editor) x() { e.mu.Lock(); func() { e.sf.Blur() }(); e.mu.Unlock() }`},
		// Deferred calls run last in, first out: this Close runs before
		// the deferred Unlock, under the lock.
		{"deferred closure before the deferred unlock", `func (e *Editor) x() { e.mu.Lock(); defer e.mu.Unlock(); defer func() { e.sf.Close() }() }`},
		// A host callback read into a variable first (events.go's post
		// does this, off the lock).
		{"host callback under another name", `func (e *Editor) x() { fn := e.opts.OnFocus; e.mu.Lock(); fn(true, 0); e.mu.Unlock() }`},
		// A helper of this package that calls the host (keymap.go's
		// hostKey calls Options.HostKey).
		{"host callback through a helper", `func (e *Editor) x(k KeyPress) { e.mu.Lock(); e.hostKey(k); e.mu.Unlock() }`},
		// A lock the fixed list of names does not know: any lock added
		// later is not followed.
		{"a lock not in the list", `func (e *Editor) x() { e.viewMu.Lock(); e.sf.Blur(); e.viewMu.Unlock() }`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := "package p\n" + c.fn + "\n"
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, "x.go", src, 0)
			if err != nil {
				t.Fatal(err)
			}
			s := &r101Scan{fset: fset}
			// As TestR101NoCallOutInALockRegion reads a file.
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
			if len(s.faults) == 0 {
				t.Errorf("the R101 scan sees no call out under a lock in:\n%s", c.fn)
			}
		})
	}
}
