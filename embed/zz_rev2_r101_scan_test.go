package embed

import "testing"

// Reviewer 2, R101 round 1 (b02445ac): shapes that make a call out while
// an editor lock is held, which the source scan should find. Each is a
// call out under e.mu in effect: either a lock taken without X.Lock(), or
// the lock held while this goroutine waits for another that calls out.
func TestRev2R101ScanShapes(t *testing.T) {
	for _, c := range []struct {
		name, src string
	}{
		{"TryLock", `func (e *Editor) a() { if e.mu.TryLock() { e.sf.Blur(); e.mu.Unlock() } }`},
		{"view in a struct field", `func (e *Editor) a() { e.mu.Lock(); x := struct{ s surface }{e.sf}; x.s.Blur(); e.mu.Unlock() }`},
		{"view through a type assertion", `func (e *Editor) a() { e.mu.Lock(); var i any = e.sf; i.(surface).Blur(); e.mu.Unlock() }`},
		{"callback in a slice", `func (e *Editor) a() { e.mu.Lock(); cbs := []func(Event){e.opts.OnEvent}; cbs[0](Event{}); e.mu.Unlock() }`},
		{"view method value passed to a call", `func (e *Editor) a() { e.mu.Lock(); f := e.sf.Blur; runIt(f); e.mu.Unlock() }`},
		{"view method value passed to a generic call", `func (e *Editor) a() { e.mu.Lock(); f := e.sf.Blur; runIt[int](f); e.mu.Unlock() }`},
		{"goroutine under lock, waited for", `func (e *Editor) a() { var wg sync.WaitGroup; e.mu.Lock(); wg.Add(1); go func() { defer wg.Done(); e.sf.Blur() }(); wg.Wait(); e.mu.Unlock() }`},
		{"channel send to a goroutine that calls out, answer awaited", `func (e *Editor) a() { done := make(chan struct{}); e.mu.Lock(); e.work <- func() { e.sf.Blur(); close(done) }; <-done; e.mu.Unlock() }`},
		{"select awaiting a goroutine that calls out", `func (e *Editor) a() { done := make(chan struct{}); e.mu.Lock(); go func() { e.opts.OnEvent(Event{}); close(done) }(); select { case <-done: case <-e.ctx.Done(): }; e.mu.Unlock() }`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := r101ScanSource(t, c.src, false); len(got) == 0 {
				t.Errorf("the scan found no call out under a lock in:\n%s", c.src)
			}
		})
	}
}
