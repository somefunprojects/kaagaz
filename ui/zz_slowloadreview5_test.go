package ui

// Adversarial review 5 of the slow-load work (c8b17dc): failing tests for
// what the change gets wrong. Do not fix here.

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// pendingShow starts an agent Show of c.go whose read is gated, and waits
// until its "opening c.go…" note is in the strip.
func pendingShow(t *testing.T, w *Workspace, g *gateStore, s *surface) (chan error, chan struct{}) {
	t.Helper()
	ctl := NewControl(w, wire.NewHub(nil))
	gc := g.gate(w.cfg.Root + "/c.go")
	sh := make(chan error, 1)
	go func() {
		_, err := ctl.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowFile, Ref: wire.Ref{Path: "c.go"}})
		sh <- err
	}()
	g.waitEntered(t, w.cfg.Root+"/c.go")
	s.until("the note", func() bool { s.frame(); return strings.Contains(w.Message(), "opening c.go") })
	return sh, gc
}

// esc with a selection in the file pane is the editor's (select.collapse):
// it must collapse the selection, not cancel an unrelated pending Show.
func TestSlowLoadReview5EscCollapsesSelectionNotPendingShow(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	sh, gc := pendingShow(t, w, g, s)
	w.FileEditor().SelectRange(s.h, 0, 7)
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	a, b := w.FileEditor().Selection()
	close(gc)
	err := s.pumpUntil(sh)
	if a != b {
		t.Errorf("esc with a selection did not collapse it (%d..%d): the pending open took the key", a, b)
	}
	if err != nil {
		t.Errorf("esc meant for the selection cancelled the pending Show: %v", err)
	}
}

// esc during an input-method composition closes the composition (the
// editor's own way out); it must not cancel a pending Show instead.
func TestSlowLoadReview5EscEndsCompositionNotPendingShow(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	sh, gc := pendingShow(t, w, g, s)
	ed := w.FileEditor()
	ed.SetMarkedRange(0, 3)
	if _, _, ok := ed.MarkedRange(); !ok {
		t.Fatal("setup: no composition")
	}
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	_, _, still := ed.MarkedRange()
	close(gc)
	err := s.pumpUntil(sh)
	if still {
		t.Errorf("esc during a composition did not end it: the pending open took the key")
	}
	if err != nil {
		t.Errorf("esc meant for the composition cancelled the pending Show: %v", err)
	}
}

// In the review pane, esc goes back to the file pane; with a Show pending
// it is swallowed by the cancel instead.
func TestSlowLoadReview5EscInReviewPaneStillLeavesIt(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "ccc\n"})
	w.setFocus(s.h, paneRight)
	if w.Focus() != "review" || w.codeList() != nil {
		t.Skip("setup: review pane is not the plain-text one")
	}
	sh, gc := pendingShow(t, w, g, s)
	w.Event(s.h, port.Stroke{Key: port.KeyEscape})
	f := w.Focus()
	close(gc)
	err := s.pumpUntil(sh)
	if f != "file" {
		t.Errorf("esc in the review pane left focus at %q: the pending open took the key", f)
	}
	if err != nil {
		t.Errorf("esc meant for the review pane cancelled the pending Show: %v", err)
	}
}

// The yank: an older open shows at the stall bound, the person starts
// editing it, and the newer stalled Show lands seconds later and replaces
// the file under their typing. Once the person has edited the file the
// stall let through, the late request must not take the pane away
// (supersede it, or at most say it is ready).
func TestSlowLoadReview5LateNewerDoesNotYankFileBeingEdited(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "b.go": "bbb\n", "c.go": "ccc\n"})
	gb := g.gate(w.cfg.Root + "/b.go")
	if err := w.Open(s.h, "b.go", nil); err != nil { // the person's open, older
		t.Fatal(err)
	}
	g.waitEntered(t, w.cfg.Root+"/b.go")
	sh, gc := pendingShow(t, w, g, s) // the agent's Show, newer, stalls
	released := false
	defer func() {
		if !released {
			close(gc)
		}
	}()
	close(gb)
	s.until("b.go to show when it lands", func() bool { return w.Summary().File == "b.go" })
	// the person types in b.go
	w.TextInput().ReplaceText(0, 0, "edit ")
	s.frame()
	if !strings.HasPrefix(w.FileEditor().Text(), "edit ") {
		t.Fatalf("setup: typing did not reach b.go: %q", w.FileEditor().Text())
	}
	released = true
	close(gc)
	s.pumpUntil(sh)
	s.frame()
	if f := w.Summary().File; f != "b.go" {
		t.Errorf("the late Show yanked the pane to %s while the person was editing b.go", f)
	}
}
