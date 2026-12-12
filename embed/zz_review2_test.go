package embed

// Adversarial review 2 (d-rev2-embed) of the fixes 80860ea and ae77e8b.
// Each test fails only because of a defect; see the comment on each.

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
)

// A host's turn tracker can report the end of a turn before its Deliver
// has returned (a fast refusal, a crash of the agent seen on another
// goroutine). Turn deletes the batch from hostPort.turns, which it is not
// in yet; Send then adds it, after the turn already ended. The stale entry
// makes the next Ready emit "turn ended normally" for it: a batch the host
// said was LOST (Uncertain: "may have acted on all, part or none") turns
// Done, the most confident state there is, on the host's word that the
// session is idle.
func TestZZReview2TurnReportedBeforeDeliverReturnsIsOverwrittenByReady(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(_ int, b Batch) (Reach, error) {
		// The agent died at once; the host's tracker says so before
		// Deliver has returned.
		if err := r.ed.Turn(b.ID, TurnLost, "agent crashed"); err != nil {
			t.Error(err)
		}
		return Started, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "why")
	r.ed.Send()
	r.state("uncertain (lost)", func(s State) bool { return s.Last.Delivery == comments.Uncertain })
	r.ed.Ready() // the session is idle again
	time.Sleep(150 * time.Millisecond)
	if got := r.ed.State().Last.Delivery; got != comments.Uncertain {
		t.Fatalf("a batch the host reported lost is now %s after Ready (stale hostPort.turns entry)", got)
	}
}

// ae77e8b/1073864: package ui now opens any file through Config.Store
// (Workspace.Open), but embed still refuses a second file with a host
// store as ErrNeedsHook. The workaround is now wrong: the host cannot show
// a second file the workspace itself can open (and does, by alt-enter).
func TestZZReview2SecondFileThroughHostStoreOpens(t *testing.T) {
	st := newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package a\n\nvar B = 2\n"})
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	if err := r.ed.Open("b.go", Lines{From: 3, To: 3}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "b.go opened or refused", func() bool {
		return len(r.h.seen(EvOpenFailed)) > 0 || r.ed.State().Path == "b.go"
	})
	if f := r.h.seen(EvOpenFailed); len(f) > 0 {
		t.Fatalf("second file through the host store refused: %v (ui.Workspace.Open reads Config.Store)", f[0].Err)
	}
}
