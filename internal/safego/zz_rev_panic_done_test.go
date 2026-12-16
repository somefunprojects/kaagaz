package safego

import (
	"testing"
)

//go:noinline
func zzRevDeepPanic(depth int, msg string) {
	if depth <= 0 {
		panic(msg)
	}
	zzRevDeepPanic(depth-1, msg)
}

// Finding (BIG): Group.Go (internal/safego/safego.go:161-173) still defers
// g.wg.Done() inside fn instead of using GoDone(&g.wg, ...). When a worker
// panics, g.wg.Done() runs before Catch calls report (debug.Stack) and stores
// g.first; g.Wait() wakes, reads g.first == nil, and silently drops the panic.
func TestZZRevPanicDoneGroupReRaisesWorkerPanic(t *testing.T) {
	const boom = "zz_rev_panic_done: worker panic in Group"
	for i := range 20 {
		var g Group
		g.Go("zz-rev-worker", func() {
			zzRevDeepPanic(200, boom)
		})
		var caught any
		func() {
			defer func() { caught = recover() }()
			g.Wait()
		}()
		if caught == nil {
			t.Fatalf("attempt %d: Group.Wait returned without re-raising worker panic (g.wg.Done ran before onPanic stored g.first)", i+1)
		}
		se, ok := caught.(*Error)
		if !ok || se.Val != boom {
			t.Fatalf("attempt %d: Group.Wait raised %#v, want *Error with Val=%q", i+1, caught, boom)
		}
	}
}
