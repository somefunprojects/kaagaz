package ui

import "context"

// outboxBusy reports whether the outbox has work it has not finished: a
// batch handed to it and not yet given to the agent, an event of the agent
// not yet applied to the Book, or a call to the agent in flight. A batch
// that is Held or Queued, waiting for the agent to act, is not work of the
// editor's: the outbox is idle then.
//
// The outbox answers only by Flush. A Flush with a context that is already
// done answers at once; when the outbox is busy, one goroutine waits for it
// to settle and Busy says busy until it has, so polling Busy every frame
// leaves at most two waiters in the outbox, not one per call.
func (w *Workspace) outboxBusy() bool {
	if w.outbox == nil {
		return false
	}
	if w.outboxWatch.Load() {
		return true
	}
	now, cancel := context.WithCancel(context.Background())
	cancel()
	if w.outbox.Flush(now) == nil {
		return false
	}
	if !w.outboxWatch.CompareAndSwap(false, true) {
		return true
	}
	w.spawn("outbox settle watch", func() {
		defer w.outboxWatch.Store(false)
		defer w.wakeUp()
		_ = w.outbox.Flush(context.Background()) // Close releases it too
	})
	return true
}

// checkDisk looks at every open file now, off the UI goroutine (R102: a
// look stats and may read the file); Busy counts the looks until they end.
func (w *Workspace) checkDisk() {
	for name, t := range w.tabs {
		doc := t.doc
		w.mu.Lock()
		w.checks++
		w.mu.Unlock()
		w.spawn("disk check", func() {
			defer w.wakeUp()
			defer func() {
				w.mu.Lock()
				w.checks--
				w.mu.Unlock()
			}()
			doc.CheckDisk()
			w.lookEntry(name, doc) // where the file is, looked at again (R108)
		})
	}
}
