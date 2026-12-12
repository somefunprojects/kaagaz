package ui

// Adversarial review 4 of the slow-load change (a3539b0: a place is
// pending until its request ends; only a request that shows a file
// supersedes). Each test fails only because of a defect; see the comment
// on each.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// MEDIUM (hangs, invisibly). A follow (alt-enter on PATH:LINE) takes its
// place at the key and keeps it until the store's Stat answers; that Stat
// runs with context.Background() and the follow says nothing in the strip
// meanwhile. On a hung store every older request then waits for it with no
// bound and no sign: an agent's `dt open c.go` that the person asked for a
// moment before alt-enter reads c.go and then hangs in its turn until the
// agent gives up (here a 2 s deadline, answered as CodeNotFound "could not
// be opened: context deadline exceeded"), while the strip shows nothing
// about the follow it is waiting for. The pending follow should say so
// ("checking b.go…"), and the wait should be bounded or cancellable.
func TestZZSlowLoadReview4HungFollowHoldsOlderRequestsInvisibly(t *testing.T) {
	w, st, s := statGatedWorkspace(t, map[string]string{
		"a.go": "see b.go:1 here\n",
		"b.go": "bbb\n",
		"c.go": "ccc\n",
	}, "b.go")
	defer close(st.sgate)
	ctl := NewControl(w, wire.NewHub(nil))
	gc := st.gate(w.cfg.Root + "/c.go")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(ctx, wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go"}})
		sh <- err
	}()
	st.waitEntered(t, w.cfg.Root+"/c.go")
	w.FileEditor().SelectRange(s.h, 6, 6)                            // in b.go:1
	w.Event(s.h, port.Stroke{Key: port.KeyEnter, Mods: port.ModAlt}) // follow: its Stat hangs
	<-st.entered
	close(gc)
	var during string
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
		s.frame()
		time.Sleep(time.Millisecond)
	}
	during = w.Message()
	err := s.pumpUntil(sh)
	if err == nil {
		return // shown: no hang
	}
	if !strings.Contains(during, "b.go") {
		t.Fatalf("an older Show waited out its deadline (%v) behind a follow of b.go whose Stat hangs; meanwhile the strip said %q, nothing about the follow it waited for", err, during)
	}
}
