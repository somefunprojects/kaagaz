package ui

import (
	"sync/atomic"
	"testing"
	"time"
)

// The host never hears a report of a panic after Workspace.Close returned:
// a goroutine Close waits for (w.bg) panics; the host's handler holds 200
// ms and then looks whether Close has returned. Close is called once the
// report began, and must not return before the report ends. Red when the
// goroutine is marked done before its report (Close's Wait then returns
// at once).
func TestPanicReportEndsBeforeCloseReturns(t *testing.T) {
	for _, c := range []struct {
		name  string
		start func(w *Workspace, fn func())
	}{
		{"spawn", func(w *Workspace, fn func()) { w.spawn("panic test", fn) }},
		{"spawnLayer", func(w *Workspace, fn func()) { w.spawnLayer("review", "panic test", fn) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			entered, ended := make(chan struct{}), make(chan struct{})
			var closed, late atomic.Bool
			report := func() {
				close(entered)
				time.Sleep(200 * time.Millisecond)
				late.Store(closed.Load())
				close(ended)
			}
			r, _ := newRevHovRig(t, nil, func(cfg *Config) {
				cfg.Strict = false
				cfg.OnPanic = func(string, any, []byte) { report() }
				cfg.OnServiceDown = func(string, string, any, []byte) { report() }
			})
			c.start(r.w, func() { panic("simulated panic in a goroutine Close waits for") })
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("premise: the panic was not reported")
			}
			r.w.Close()
			closed.Store(true)
			select {
			case <-ended:
			case <-time.After(5 * time.Second):
				t.Fatal("the report never ended")
			}
			if late.Load() {
				t.Fatal("the host's report of the panic ran on after Close returned")
			}
		})
	}
}
