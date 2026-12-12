package embed

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Q1 under load: key presses and typed text keep coming (each its own
// batch, frames ticking between them) while install lands. Whatever was
// counted is said, in one line, once; nothing is left counted and unsaid.
func TestZZEK2TypingThroughInstallIsSaidOnce(t *testing.T) {
	r, release := heldHandover(t)
	var stop atomic.Bool
	var wg sync.WaitGroup
	var sent atomic.Int64
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; !stop.Load(); i++ {
			if i%2 == 0 {
				r.sf.typeText("z")
			} else {
				r.sf.event(port.KeyEvent{Key: port.KeyRune, Rune: 'y', Mods: port.ModCmd | port.ModCtrl | port.ModAlt}) // bound to nothing, likely
				r.sf.event(port.KeyRelease{Key: port.KeyRune, Rune: 'y'})
			}
			sent.Add(1)
		}
	}()
	time.Sleep(30 * time.Millisecond)
	release()
	select {
	case <-r.ed.ready:
	case <-time.After(20 * time.Second):
		t.Fatal("not ready")
	}
	r.state("a.go reopened", func(s State) bool { return s.Path == "a.go" })
	waitFor(t, "the reopen done", func() bool { return !r.ed.reopening.Load() })
	time.Sleep(30 * time.Millisecond)
	stop.Store(true)
	wg.Wait()
	r.settle()
	if n := r.ed.cl.lost.Load(); n != 0 {
		t.Fatalf("%d counted and never said", n)
	}
	var lines []string
	for _, ev := range r.h.seen(EvNote) {
		if !strings.Contains(ev.State.Note, "dropped") || (len(lines) > 0 && lines[len(lines)-1] == ev.State.Note) {
			continue
		}
		lines = append(lines, ev.State.Note)
	}
	if len(lines) != 1 {
		t.Fatalf("the count was said %d times (%q), want once; %d inputs sent", len(lines), lines, sent.Load())
	}
	t.Logf("said %q; %d inputs sent", lines[0], sent.Load())
}
