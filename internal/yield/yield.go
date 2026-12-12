// Package yield marks the places where another actor may land between a
// decision and the commit that acts on it (notes/design/TEST-GUARDS.md).
// In production Point is one atomic load; a test installs a handler with
// Set and is called at every point any goroutine passes.
package yield

import "sync/atomic"

var handler atomic.Pointer[func(point string)]

// Point names a place where another actor may land. It does nothing
// unless a test installed a handler.
func Point(name string) {
	if h := handler.Load(); h != nil {
		(*h)(name)
	}
}

// T is what Set needs of a test (testing.TB has it).
type T interface {
	Helper()
	Fatalf(format string, args ...any)
	Cleanup(func())
	Setenv(key, value string)
}

// Set installs h until test t ends, or until the returned remove is
// called. It fails t if h is nil or a handler is already installed (one
// leaked from another test, or two at once), and it makes t refuse
// t.Parallel (the handler sees every goroutine in the process).
func Set(t T, h func(point string)) (remove func()) {
	t.Helper()
	if h == nil {
		t.Fatalf("yield: Set with a nil handler")
		return func() {}
	}
	t.Setenv("KGZ_YIELD_HANDLER", "set") // panics under t.Parallel, and forbids it after
	p := &h
	if !handler.CompareAndSwap(nil, p) {
		t.Fatalf("yield: a handler is already installed")
		return func() {}
	}
	remove = func() { handler.CompareAndSwap(p, nil) }
	t.Cleanup(remove)
	return remove
}
