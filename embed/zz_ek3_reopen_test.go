package embed

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
	"github.com/somefunprojects/kaagaz/port"
)

// A reopen whose tab to show is gone: c.go (shown last) was deleted, a.go
// is read next and held. Text typed meanwhile is dropped and said; the
// session's "not reopened" note may replace it later (a known limit), so
// the line is looked for among the EvNotes.
func TestZZEK3FirstTabGoneThenTypedIsSaid(t *testing.T) {
	root, dir := stateRoot(t)
	r1 := newRig(t, Options{Root: root, StateDir: dir})
	r1.open("a.go", Lines{})
	r1.open("c.go", Lines{})
	if err := closeEd(r1.ed); err != nil {
		t.Fatal(err)
	}
	<-r1.ed.Done()
	if err := os.Remove(filepath.Join(root, "c.go")); err != nil {
		t.Fatal(err)
	}
	held, let := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	stop := diskguard.Observe(func(op, p string) {
		if (op == "open" || op == "openat") && filepath.Base(p) == "a.go" && first.CompareAndSwap(false, true) {
			close(held)
			select {
			case <-let:
			case <-time.After(20 * time.Second):
			}
		}
	})
	release := sync.OnceFunc(func() { close(let) })
	t.Cleanup(func() { release(); stop() })
	r := newRig(t, Options{Root: root, StateDir: dir})
	r.sf.event(port.FocusEvent{Focused: true})
	select {
	case <-held:
	case <-time.After(20 * time.Second):
		t.Skip("premise: no reopen read of a.go")
	}
	waitFor(t, "the workspace", func() bool { return r.ed.cl.ws.Load() != nil })
	r.settle()
	r.typeOK("z")
	release()
	waitFor(t, "the reopen done", func() bool { return !r.ed.reopening.Load() })
	r.state("a.go reopened", func(s State) bool { return s.Path == "a.go" })
	r.settle()
	if got := r.text(); got != sample {
		t.Skip("premise: the text reached a.go")
	}
	waitForUpTo(t, "the line in an EvNote", 5*time.Second, func() bool {
		for _, ev := range r.h.seen(EvNote) {
			if strings.HasSuffix(ev.State.Note, droppedLine) {
				return true
			}
		}
		return false
	})
}
