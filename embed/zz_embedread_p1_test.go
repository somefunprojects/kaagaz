// not run: no Go toolchain on the reviewer's machine. Written by reading
// editor a4dac420 (review/embed-read-2026-11-26); a manager runs it.

package embed

import (
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"
	"github.com/somefunprojects/kaagaz/port"
)

// embedReadMainView is a view as giosurface.View is on macOS: a Close asked
// off the main thread does nothing until that thread runs its queue
// (view.go: sync posts apply to the main queue; the view ends, and Done
// closes, only after the main thread has detached it).
type embedReadMainView struct {
	*fakeSurface
	mainQ chan func()
}

func (v embedReadMainView) Close() { v.mainQ <- v.fakeSurface.Close }

// P1, bounded at 1 s. New waits up to handNow (1 s, session.go:138) on the
// caller's thread for an editor that is closing to let go of the StateDir
// (embed.go:448). That editor lets go at the end of its Close's work, which
// first waits for its view to end (embed.go:1941). When the view's Close
// was asked off the main thread (always, after the close modal:
// closing.go:267; or a Sleep called from OnEvent), the view ends only when
// the main thread runs its queue. A host that makes the next editor on the
// main thread before that (INTEGRATE's "wake it with New and the same
// Options", from fyne.Do) is held for the whole second, every time: New
// waits for the view, the view waits for the thread New is on.
func TestZZEmbedReadNewAfterSleepDoesNotHoldTheHostThread(t *testing.T) {
	loadbudget.Watch(t)
	root, dir := stateRoot(t)
	mainQ := make(chan func(), 8)
	m := &fakeMaker{}
	mk := func(c port.Client, so surfaceOptions) (surface, error) {
		s, err := m.make(c, so)
		if err != nil {
			return nil, err
		}
		return embedReadMainView{s.(*fakeSurface), mainQ}, nil
	}
	o := Options{Root: root, StateDir: dir}
	ed, err := newEditor(o, mk)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.Attach(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.Open("a.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a.go shown", func() bool { return ed.State().Path == "a.go" })

	// Sleep, asked off the main thread: the view's Close is on the main queue.
	deadline := time.Now().Add(5 * time.Second)
	for {
		err = ed.Sleep()
		// compile-only change (triage 2026-11-26): errInputBusy is gone; R105
		// made Sleep wait for input itself and return ErrInputStuck past its
		// bound. The loop is kept as written; it no longer retries in practice.
		if !errors.Is(err, ErrInputStuck) || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err != nil {
		t.Fatalf("premise: Sleep: %v", err)
	}

	// The host's main thread makes the editor again before it runs its queue.
	start := time.Now()
	ed2, err := newEditor(o, mk)
	took := time.Since(start)

	// Now the main thread runs its queue: the first view ends.
	select {
	case fn := <-mainQ:
		fn()
	case <-time.After(5 * time.Second):
		t.Error("premise: the first view's Close never reached the main queue")
	}
	select {
	case <-ed.Done():
	case <-time.After(20 * time.Second):
		t.Error("the first editor's Close did not finish")
	}
	if err != nil {
		t.Fatalf("New after Sleep: %v", err)
	}
	ed2.CloseDiscard()
	select {
	case fn := <-mainQ: // ed2 has no view: nothing queued, but drain if there is
		fn()
	default:
	}
	select {
	case <-ed2.Done():
	case <-time.After(20 * time.Second):
		t.Error("the second editor's Close did not finish")
	}
	if took > loadbudget.Budget(200*time.Millisecond) {
		t.Errorf("New held the host's thread for %v waiting for an editor whose view needs that thread to end (P1: never longer than a frame)", took)
	}
}
