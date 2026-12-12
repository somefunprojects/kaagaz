package embed

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Promise (R97): Text typed after a Discard is new unsaved text. No earlier
// save, hung or not, may swallow it or overwrite a newer file.
//
// End-to-end in embed: a save hangs, DiscardAll runs (times out behind the
// hung save), the user types new text, a newer file lands on disk, and the
// hung save wakes up. The hung save must not overwrite the newer file on disk
// with the stale discarded text.
func TestZZNeonR9798DiscardAllHungSaveTypeThenNewerDiskNotOverwritten(t *testing.T) {
	base := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var holdOnce, relOnce sync.Once
	open := func() { relOnce.Do(func() { close(release) }) }
	t.Cleanup(open)

	st := &hookStore{
		memStore: base,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			held := false
			holdOnce.Do(func() { held = true })
			if held {
				entered <- struct{}{}
				<-release
			}
			return base.Replace(ctx, name, expect, h, content, o)
		},
	}

	r := newRig(t, Options{Root: "/mem/ws", Store: st, CloseWait: 100 * time.Millisecond})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// discarded\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	// Start save that hangs in Store.Replace.
	r.sf.spec("cmd-S")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: hung save never reached Store.Replace")
	}

	// DiscardAll behind the hung save (times out, leaving tab open).
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, _ = r.ed.DiscardAll(ctx)
	cancel()

	// User types new text after Discard.
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// new-after-discard\n")

	// A newer file lands on disk (e.g. from an agent or another editor).
	const newer = "// newer-on-disk\n" + sample
	base.set("/mem/ws/a.go", newer)

	// Release the hung save and wait for it to finish.
	open()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := base.get("/mem/ws/a.go"); got != newer {
			t.Fatalf("hung save after DiscardAll+typing overwrote newer disk file:\n got: %q\nwant: %q", got, newer)
		}
		time.Sleep(10 * time.Millisecond)
		if r.ed.State().Dirty && !strings.Contains(base.get("/mem/ws/a.go"), "// discarded") {
			// Give the retry loop plenty of time to land if it's going to.
			if time.Now().After(deadline.Add(-4500 * time.Millisecond)) {
				break
			}
		}
	}
	if got := base.get("/mem/ws/a.go"); got != newer {
		t.Fatalf("hung save after DiscardAll+typing overwrote newer disk file:\n got: %q\nwant: %q", got, newer)
	}
}

// Promise (R97): Text typed after a Discard is new unsaved text. No earlier
// save, hung or not, may swallow it or overwrite a newer file.
//
// RequestClose opens the close modal over a hung save; the user chooses
// Discard all. Because closemodal.go only fast-paths CloseTab and CloseQuit
// (not CloseHostClose), the modal blocks in "Discarding…" until timeout and
// then stays open, swallowing text the person types after Discard all.
func TestZZNeonR9798RequestCloseDiscardOverHungSaveSwallowsTyping(t *testing.T) {
	base := newMemStore(map[string]string{"/mem/ws/a.go": sample})
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var relOnce sync.Once
	open := func() { relOnce.Do(func() { close(release) }) }
	t.Cleanup(open)

	st := &hookStore{
		memStore: base,
		onReplace: func(ctx context.Context, name string, expect filestore.Expect, h filestore.Hash, content []byte, o filestore.Options) (filestore.Result, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return base.Replace(ctx, name, expect, h, content, o)
		},
	}

	outcomes := make(chan CloseOutcome, 8)
	r := newRig(t, Options{
		Root:           "/mem/ws",
		Store:          st,
		CloseWait:      150 * time.Millisecond,
		OnCloseOutcome: func(o CloseOutcome) { outcomes <- o },
	})
	r.open("a.go", Lines{From: 1, To: 1})
	r.sf.key(port.KeyUp, port.ModCmd)
	r.typeOK("// hung\n")
	r.state("dirty", func(s State) bool { return s.Dirty })

	r.sf.spec("cmd-S")
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: hung save never reached Store.Replace")
	}

	r.ed.RequestClose()
	if !revh13WaitModal(t, r, true) {
		t.Fatal("premise: RequestClose did not open close modal")
	}

	// User clicks Discard all via cmd-D.
	r.sf.spec("cmd-D")

	// Wait for the outcome (CloseSaveFailed on timeout, or ClosedDiscarded).
	select {
	case o := <-outcomes:
		if o.Kind == ClosedDiscarded {
			return // closed cleanly as chosen
		}
	case <-time.After(5 * time.Second):
		t.Fatal("premise: no outcome after Discard all")
	}

	// User types new text after Discard all: it must not be swallowed.
	r.sf.key(port.KeyUp, port.ModCmd)
	r.sf.typeText("// typed-after-discard\n")
	r.settle()
	if !strings.Contains(r.text(), "// typed-after-discard\n") {
		t.Fatalf("text typed after Discard all over hung save was swallowed; buffer=%q", r.text())
	}
}
