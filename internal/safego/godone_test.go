package safego

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// GoDone: a Wait on the group returns only after the panic's report
// ended. The report holds a while before it marks itself done; a Done
// that ran before the report (deferred inside fn) lets the Wait see it
// unmarked.
func TestGoDoneMarksDoneAfterTheReport(t *testing.T) {
	var wg sync.WaitGroup
	var reported atomic.Bool
	wg.Add(1)
	GoDone(&wg, "t", func(string, any, []byte) {
		time.Sleep(50 * time.Millisecond)
		reported.Store(true)
	}, func() { panic("boom") })
	wg.Wait()
	if !reported.Load() {
		t.Fatal("the group's Wait returned before the panic's report ended")
	}
}

// GoDone: Done runs when the report itself panics (a Strict re-panic), so
// no Wait on the group hangs. The re-panic is recovered on this goroutine
// (runDone is GoDone's goroutine body).
func TestGoDoneMarksDoneWhenTheReportPanics(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	var again any
	func() {
		defer func() { again = recover() }()
		runDone(&wg, "t", func(_ string, r any, _ []byte) { panic(r) }, func() { panic("boom") })
	}()
	if again != "boom" {
		t.Fatalf("premise: the report's re-panic was %v", again)
	}
	waited := make(chan struct{})
	go func() { wg.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("Done never ran: the report panicked and the group's Wait hangs")
	}
}
