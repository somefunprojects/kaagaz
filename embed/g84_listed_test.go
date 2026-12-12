package embed

// R84, found and not fixed (the manager stopped job G's growth at net 501).

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A Close that gives up on a hung Deliver drops the drafts of the default
// Book with Err nil: ErrUnsent is counted only when Close's work ends.
func TestG84ListedCloseTimeoutSaysUnsent(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	called := make(chan struct{}, 1)
	r := newRig(t, Options{Root: localRoot(t), CloseWait: 100 * time.Millisecond,
		Deliver: func(context.Context, Batch) (Reach, error) {
			called <- struct{}{}
			<-release // a route that does not answer
			return HandedOver, nil
		}})
	r.open("a.go", Lines{From: 3, To: 3})
	r.comment("a.go", Lines{From: 3, To: 3}, "the first")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("premise: Deliver was not called")
	}
	r.comment("a.go", Lines{From: 5, To: 5}, "never sent")
	closeOK(t, r.ed)
	<-r.ed.Done()
	if err := r.ed.Err(); !errors.Is(err, ErrUnsent) {
		t.Fatalf("SILENT: a draft went with the editor; Err %v", err)
	}
}
