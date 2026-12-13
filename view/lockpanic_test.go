package view

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// R100: a panic inside a merge's locked section (the editor's own code,
// with d.mu held) leaves the lock free and ends the flight, so the
// person's text can still be saved: the save writes it. Before, the lock
// stayed held for good and every later save, Status and close state hung.
func TestPanicInMergeLockedSectionLeavesTextSaveable(t *testing.T) {
	oldSettle := settleRead
	settleRead = 0
	t.Cleanup(func() { settleRead = oldSettle })

	base, theirs := r3texts(40)
	st := &scriptStore{data: []byte(base)}
	d := r1mOpen(t, st)
	var reported atomic.Int32
	d.SetOnPanic(func(string, any, []byte) { reported.Add(1) })
	if !r3type(d, 0, "XYZZY") {
		t.Fatal("setup: the typing did not land")
	}
	var fired atomic.Bool
	mergeLocked = func(hd *Document) {
		if hd == d && fired.CompareAndSwap(false, true) {
			panic("merge locked-section bug")
		}
	}
	t.Cleanup(func() { mergeLocked = nil })

	st.set(theirs)
	d.CheckDisk()
	if !d.CanMergeDisk() {
		t.Fatal("setup: nothing to merge")
	}
	d.MergeDisk(Agent)
	waited := make(chan struct{})
	go func() { d.WaitSave(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("the merge's flight never ended after its locked section panicked")
	}
	if !fired.Load() {
		t.Fatal("setup: the merge never reached its locked section")
	}
	// The owner is told after the flight ends (flightPanicked closes done,
	// then calls d.panicked), so WaitSave can return before the report:
	// wait for it, then check it came once.
	for deadline := time.Now().Add(5 * time.Second); reported.Load() == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the panic was never reported to the document's owner")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // a second report would land here
	if reported.Load() != 1 {
		t.Errorf("the panic was reported %d times to the document's owner, want once", reported.Load())
	}

	saved := make(chan bool, 1)
	go func() { ok := d.Save(true); d.WaitSave(); saved <- ok }()
	select {
	case ok := <-saved:
		if !ok {
			t.Fatalf("Save after the panic did not start: %q", d.SaveFailure())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Save after a panic in the merge's locked section hung: the lock was left held")
	}
	st.mu.Lock()
	onDisk := string(st.data)
	st.mu.Unlock()
	if !strings.Contains(onDisk, "XYZZY") {
		t.Errorf("the person's text never reached the file after the panic: %q", onDisk[:min(len(onDisk), 60)])
	}
}
