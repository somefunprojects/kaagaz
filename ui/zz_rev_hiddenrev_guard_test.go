package ui

import (
	"testing"
)

func TestZZRevHiddenrevLoadLandingAtHideBuildsNothing(t *testing.T) {
	r := newR77(t, nil)
	r.w.cfg.Layout = LayoutFile
	if !r.w.Run(r.s.h, CmdFilePane) {
		t.Fatal("no file pane")
	}
	r.s.settle()
	if r.w.reviewShown() {
		t.Fatal("the review counts as shown with the file side on the screen")
	}
	r.change(2)
	r.w.Run(r.s.h, CmdReviewReload) // hidden: due, not loaded
	r.s.settle()
	loads0 := r.w.rv.loads
	if r.w.rv.loading {
		t.Fatal("cmd-R loaded the hidden review")
	}
	hold := make(chan struct{})
	testHookTreeRead = func() { <-hold }
	defer func() { testHookTreeRead = nil }()
	r.w.Run(r.s.h, CmdReviewPane)
	r.s.until("a load under way", func() bool { return r.w.rv.loading })
	r.w.Run(r.s.h, CmdFilePane) // hidden while it is read
	r.s.frame()
	compH := r.w.ReviewComposite() // as hidden, before the landing
	close(hold)
	r.s.until("the load landed", func() bool { return r.w.rv.loads > loads0 && !r.w.rv.loading })
	r.s.settle()
	if c := r.w.ReviewComposite(); c != compH {
		t.Fatalf("a load landing while hidden built the composite")
	}
	if r.w.rv.loading {
		t.Fatal("the hidden review started another load")
	}
	r.w.Run(r.s.h, CmdReviewPane)
	r.s.until("shown and built", func() bool { return r.w.ReviewComposite() != compH && !r.w.Busy() })
	if d := r.w.ReviewComposite().Doc; d != r.w.rv.shown {
		t.Fatal("the composite shown is not of the load that landed")
	}
	if r.w.rv.foldHidden {
		t.Fatal("the first fold deferred at the hidden landing never ran")
	}
}
