package ui

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
)

// A load in flight when the review is hidden lands cheaply: the session

// takes it, the composite is not built (no reviewcomp.Update, no

// attachBases) until the review is shown again; shown, the composite is of

// that load. LayoutFile, the embed's side pane.

// The window gets the keys back (embedded: a click from the host's terminal

// into the editor, R61) while the review is hidden: the review must not walk

// the tree (cs.Moved stats every loaded path) nor say "changed since the

// review loaded" about a review no one is looking at.

func TestZZRevHiddenrevFocusBackDoesNoTreeLook(t *testing.T) {
	r := newR77(t, nil)
	r.w.cfg.Layout = LayoutFile
	r.w.Run(r.s.h, CmdFilePane)
	r.s.settle()
	if r.w.reviewShown() {
		t.Fatal("the review counts as shown with the file side on the screen")
	}
	var looks atomic.Int32
	was := reviewMoved
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		looks.Add(1)
		return was(ctx, cs)
	}
	defer func() { reviewMoved = was }()
	r.change(1)
	for range 3 {
		r.w.Event(r.s.h, port.FocusEvent{Focused: false})
		r.w.Event(r.s.h, port.FocusEvent{Focused: true})
		r.s.settle()
	}
	if n := looks.Load(); n != 0 {
		t.Fatalf("the hidden review walked the tree %d times on focus; message %q", n, r.w.Message())
	}
}
