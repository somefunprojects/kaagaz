package embed

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// Review of R101's source scan (surfacelock_scan_test.go). Its claim: "no
// call into the view or a host callback is made between an editor lock's
// Lock and its Unlock, in any non-test file of this package ... this one
// sees a call no test reaches yet." It is the only check on e.create,
// session.wmu and hostPort.emit (the run-time checker leaves them out),
// and the only one on code no test runs.
//
// Each shape below is a call out made with an editor lock held, written
// the way this package already writes its code (deferred closures in
// Attach and callSurface; helpers documented "mu held": toSurface, install,
// placeEarly; a callback taken into a local first: fn := e.opts.OnEvent in
// post, tell and Attach). The scan passes every one of them: a green scan
// does not show what it says.

// r101fScan runs the builder's scan over src (a package's source) and
// returns what it found.
func r101fScan(t *testing.T, src string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", "package p\n"+src, 0)
	if err != nil {
		t.Fatal(err)
	}
	s := &r101Scan{fset: fset}
	// as TestR101NoCallOutInALockRegion walks a file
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

func TestZZRevR101fScanMissesCallsMadeUnderALock(t *testing.T) {
	// The scan does see the plain shape (so a miss below is the shape's).
	if got := r101fScan(t, `func (e *Editor) a() { e.mu.Lock(); e.sf.Blur(); e.mu.Unlock() }`); len(got) != 1 {
		t.Fatalf("setup: the scan found %d calls in the plain shape, want 1: %v", len(got), got)
	}
	for _, c := range []struct{ name, src string }{
		{
			// runs now, under the lock: not "later"
			"a closure called at once",
			`func (e *Editor) a() { e.mu.Lock(); func() { e.sf.Blur() }(); e.mu.Unlock() }`,
		},
		{
			// deferred calls run last-in first-out: the closure runs before the Unlock
			"a deferred closure that runs before the deferred Unlock",
			`func (e *Editor) a() { e.mu.Lock(); defer e.mu.Unlock(); defer func() { e.sf.Close() }() }`,
		},
		{
			// the package's own convention: a helper documented "mu held"
			"a helper called with the lock held",
			`func (e *Editor) a() { e.mu.Lock(); e.tellView(); e.mu.Unlock() }
func (e *Editor) tellView() { e.sf.Blur() }`,
		},
		{
			// "route view calls through toSurface and callSurface": callSurface itself under a lock
			"callSurface inside another lock's region",
			`func (e *Editor) a() { e.order.Lock(); e.callSurface(); e.order.Unlock() }`,
		},
		{
			// what Open's job does (e.Focus()), were it ever done under a lock
			"an Editor method that calls the view, inside a lock's region",
			`func (e *Editor) a() { e.create.Lock(); defer e.create.Unlock(); e.Focus() }`,
		},
		{
			// how post, tell and Attach take a host callback before they call it
			"a host callback taken into a local first",
			`func (e *Editor) a() { fn := e.opts.OnFocus; e.mu.Lock(); fn(true, 0); e.mu.Unlock() }`,
		},
		{
			"a call in a type switch's guard",
			`func (e *Editor) a() { e.mu.Lock(); switch err := e.sf.Err().(type) { case nil: _ = err }; e.mu.Unlock() }`,
		},
		{
			// the break leaves the loop with the lock held
			"a loop left by break with the lock held",
			`func (e *Editor) a() { for { e.mu.Lock(); if e.closed { break }; e.mu.Unlock() }; e.sf.Blur(); e.mu.Unlock() }`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := r101fScan(t, c.src); len(got) == 0 {
				t.Errorf("the scan found no call out under a lock in:\n%s\nR101's source check passes code that calls the view or the host with an editor lock held (%s)", c.src, c.name)
			}
		})
	}
}
