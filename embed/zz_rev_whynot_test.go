package embed

// Reviewer attacks on b8080298: "the host can always learn why a
// comment batch was not sent or is held" (2026-11-26).

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/internal/display"
)

// BIG. Two batches held, each for its own reason: BatchErr(id) must answer
// for the older one too, or the host cannot learn why it is held (State
// shows only Last).
func TestZZRevWhyNotOlderBatchErr(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		return 0, fmt.Errorf("%w: %w", ErrNotSent, &paneErr{n})
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "first")
	r.ed.Send()
	first := r.state("first held", func(s State) bool { return s.Last.Delivery == comments.Held && r.ed.BatchErr(s.Last.ID) != nil })
	r.comment("a.go", Lines{7, 7}, "second")
	r.ed.Send()
	r.state("second held", func(s State) bool {
		return s.Batches == 2 && s.Last.ID != first.Last.ID && s.Last.Delivery == comments.Held
	})
	err := r.ed.BatchErr(first.Last.ID)
	var pe *paneErr
	if err == nil || !errors.Is(err, ErrNotSent) || !errors.As(err, &pe) {
		t.Fatalf("BatchErr(older held batch %s) = %v: the host cannot learn why it is held", first.Last.ID, err)
	}
}

// restartRig: a batch held for a reason, the editor closed, and a new one
// on the same StateDir whose workspace has not come (the read is held), so
// State says only what the Book kept.
func restartRig(t *testing.T, cause error) (*rig, *gatedReadStore, string) {
	t.Helper()
	st := &gatedReadStore{memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample}), slow: "/mem/ws/a.go", release: make(chan struct{})}
	close(st.release)
	dir := filepath.Join(t.TempDir(), "state")
	r := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})
	r.h.answer = func(int, Batch) (Reach, error) { return 0, cause }
	r.comment("a.go", Lines{From: 3, To: 3}, "held one")
	r.ed.Send()
	s := r.state("held with its reason", func(s State) bool {
		return s.Last.Delivery == comments.Held && r.ed.BatchErr(s.Last.ID) != nil
	})
	r.closeNow()
	st.release = make(chan struct{})
	r2 := newRig(t, Options{Root: "/mem/ws", Store: st, StateDir: dir})
	t.Cleanup(func() {
		select {
		case <-st.release:
		default:
			close(st.release)
		}
	})
	return r2, st, s.Last.ID
}

// The reason's text is kept across a restart (the Book), not only the word.
func TestZZRevWhyNotReasonKeptAcrossRestart(t *testing.T) {
	r2, _, id := restartRig(t, fmt.Errorf("%w: pty 2 is gone", ErrNotSent))
	s := r2.ed.State()
	if s.Last.ID != id {
		t.Fatalf("Last %+v, want batch %s", s.Last, id)
	}
	if !strings.Contains(s.Last.Detail, "pty 2 is gone") {
		t.Fatalf("after a restart State.Last.Detail = %q: the cause was not kept", s.Last.Detail)
	}
}

// BIG. State.Last.Detail is "for display": the host's error text in it is
// escaped by the outbox (display.Safe) while it runs, but read raw from the
// Book after a restart.
func TestZZRevWhyNotDetailEscapedFromBook(t *testing.T) {
	r2, _, _ := restartRig(t, fmt.Errorf("%w: pane \x1b[2J\x1b]0;owned\x07 ‮gone", ErrNotSent))
	d := r2.ed.State().Last.Detail
	if !strings.Contains(d, "gone") {
		t.Fatalf("Detail %q lost the reason", d)
	}
	if strings.ContainsFunc(d, display.Unsafe) {
		t.Fatalf("State.Last.Detail %q shows the host's text unescaped (want %q)", d, display.Safe(d))
	}
}

// Live: the tray note, the comment's label and State.Last.Detail never show
// the host's control or bidi runes, on every route the error takes; the tray
// note and the comment's label are one line (SMALL: a host's "\n" splits the
// label of a held comment).
func TestZZRevWhyNotHostTextEscapedLive(t *testing.T) {
	nasty := "pane \x1b[2J\x1b]0;owned\x07 ‮gone\nline two"
	for _, c := range []struct {
		name  string
		err   error
		state comments.DeliveryState
	}{
		{"not sent", fmt.Errorf("%w: %s", ErrNotSent, nasty), comments.Held},
		{"busy", fmt.Errorf("%w: %s", ErrBusy, nasty), comments.Held},
		{"refused", fmt.Errorf("%w: %s", ErrRefused, nasty), comments.Rejected},
		{"deliver error", errors.New(nasty), comments.Uncertain},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, Options{Root: localRoot(t)})
			r.h.answer = func(int, Batch) (Reach, error) { return 0, c.err }
			r.open("a.go", Lines{})
			r.comment("a.go", Lines{4, 4}, "x")
			r.ed.Send()
			s := r.state("the reason", func(s State) bool {
				return s.Last.Delivery == c.state && strings.Contains(s.Last.Detail, "gone")
			})
			if display.Safe(s.Last.Detail) != s.Last.Detail { // Detail may span lines (Safe keeps \n)
				t.Errorf("State.Last.Detail %q unescaped", s.Last.Detail)
			}
			ws := r.ed.cl.ws.Load()
			var note string
			waitFor(t, "the tray note", func() bool { note = ws.TrayNote(); return strings.Contains(note, "gone") })
			if strings.ContainsFunc(note, display.Unsafe) || strings.Contains(note, "\n") {
				t.Errorf("tray note %q unescaped", note)
			}
			id := r.ed.bk().Batches()[0].Items[0].Comment
			if l := ws.DeliveryOf(id); strings.ContainsFunc(l, display.Unsafe) || strings.Contains(l, "\n") {
				t.Errorf("comment label %q is not one escaped line", l)
			}
		})
	}
}

// A Deliver that panics with an error: the error must be reachable from
// BatchErr (errors.As), not flattened to text with %v.
func TestZZRevWhyNotPanicCauseReachable(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(int, Batch) (Reach, error) { panic(&paneErr{9}) }
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "x")
	r.ed.Send()
	s := r.state("uncertain", func(s State) bool { return s.Last.Delivery == comments.Uncertain })
	if !strings.Contains(s.Last.Detail, "pane 9 closed") {
		t.Errorf("Detail %q does not name the panic", s.Last.Detail)
	}
	var err error
	waitFor(t, "BatchErr", func() bool { err = r.ed.BatchErr(s.Last.ID); return err != nil })
	var pe *paneErr
	if !errors.Is(err, agentport.ErrUncertain) || !errors.As(err, &pe) || pe.Pane != 9 {
		t.Fatalf("BatchErr %v: the panic's error is not in the chain", err)
	}
}

// Close's Err for a Deliver still running at CloseWait: errors.Is finds
// agentport.ErrUncertain, like BatchErr would.
func TestZZRevWhyNotCloseErrUncertainIs(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	r := newRig(t, Options{Root: localRoot(t), CloseWait: 150 * time.Millisecond})
	r.h.answer = func(int, Batch) (Reach, error) { <-release; return HandedOver, nil }
	r.open("a.go", Lines{From: 3, To: 3})
	r.comment("a.go", Lines{From: 3, To: 3}, "x")
	r.ed.Send()
	waitFor(t, "Deliver called", func() bool { return len(r.h.delivered()) == 1 })
	closeOK(t, r.ed)
	<-r.ed.Done()
	err := r.ed.Err()
	if !errors.Is(err, ErrUnsent) || !errors.Is(err, agentport.ErrUncertain) {
		t.Fatalf("Err %v: not ErrUnsent wrapping ErrUncertain", err)
	}
}

// Close's Err names the reason of every batch, the older one too.
func TestZZRevWhyNotCloseErrNamesEveryBatch(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t), CloseWait: 150 * time.Millisecond})
	r.h.answer = func(n int, _ Batch) (Reach, error) { return 0, fmt.Errorf("%w: %w", ErrNotSent, &paneErr{n}) }
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "first")
	r.ed.Send()
	first := r.state("first held", func(s State) bool { return s.Last.Delivery == comments.Held && r.ed.BatchErr(s.Last.ID) != nil })
	r.comment("a.go", Lines{7, 7}, "second")
	r.ed.Send()
	r.state("second held", func(s State) bool {
		return s.Batches == 2 && s.Last.ID != first.Last.ID && s.Last.Delivery == comments.Held
	})
	time.Sleep(100 * time.Millisecond)
	n := len(r.h.delivered())
	closeOK(t, r.ed)
	<-r.ed.Done()
	err := r.ed.Err()
	if !strings.Contains(err.Error(), "pane 1 closed") {
		t.Errorf("Err %q does not name the first batch's reason", err)
	}
	if n >= 2 && !strings.Contains(err.Error(), "pane 2 closed") {
		t.Errorf("Err %q does not name the second batch's reason", err)
	}
}

// -race: BatchErr, State and Event.Err read while delivery keeps changing
// the reason (Ready re-sends a held batch that fails again differently).
func TestZZRevWhyNotConcurrentReads(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		if n%2 == 0 {
			return 0, fmt.Errorf("%w: %w", ErrBusy, &paneErr{n})
		}
		return 0, fmt.Errorf("%w: %w", ErrNotSent, &paneErr{n})
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "x")
	r.ed.Send()
	s := r.state("held", func(s State) bool { return s.Last.Delivery == comments.Held })
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if err := r.ed.BatchErr(s.Last.ID); err != nil {
					_ = err.Error()
				}
				_ = r.ed.State().Last.Detail
			}
		}()
	}
	for i := 0; i < 20; i++ {
		r.ed.Ready()
		time.Sleep(10 * time.Millisecond)
	}
	close(stop)
	wg.Wait()
	for _, ev := range r.h.seen(EvDelivery) {
		if ev.Err != nil {
			_ = ev.Err.Error()
		}
	}
}

// A refusal's reason does not outlive it: the comments sent again and
// delivered, the tray, BatchErr and Detail no longer say "refused".
func TestZZRevWhyNotRefusalDoesNotOutliveResend(t *testing.T) {
	r := newRig(t, Options{Root: localRoot(t)})
	r.h.answer = func(n int, _ Batch) (Reach, error) {
		if n == 1 {
			return 0, fmt.Errorf("%w: 90 KB is too big", ErrRefused)
		}
		return Started, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{4, 4}, "x")
	r.ed.Send()
	r.state("refused", func(s State) bool { return s.Last.Delivery == comments.Rejected && s.Drafts == 1 })
	r.ed.Send()
	s := r.state("delivered", func(s State) bool { return s.Batches == 2 && s.Last.Delivery == comments.Delivered })
	ws := r.ed.cl.ws.Load()
	time.Sleep(100 * time.Millisecond)
	if note := ws.TrayNote(); strings.Contains(note, "too big") || strings.Contains(note, "refused") {
		t.Errorf("tray note %q still says the old refusal", note)
	}
	if err := r.ed.BatchErr(s.Last.ID); err != nil {
		t.Errorf("BatchErr %v for the delivered batch", err)
	}
	if strings.Contains(r.ed.State().Last.Detail, "too big") {
		t.Errorf("Detail %q outlived the refusal", r.ed.State().Last.Detail)
	}
}
