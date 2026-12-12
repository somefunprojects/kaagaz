package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"

	"github.com/somefunprojects/kaagaz/ui/demoagent"
)

// rev6-fl2-box: R59 says a failed read stays failed "until reopen or a
// change on disk". The review pane's code view holds its documents through
// a wsBuffers made once (initCodeView) whose failures are only forgotten by
// retry(), which nothing but Workspace.Close calls for it. With the disk
// watch gone (scope change), a file whose read failed once shows its error
// in the code view for the rest of the session: closing and opening the
// code view again, or a new review, never reads it again.
func TestZZRev6CodeViewFailedReadIsRetriedWhenOpenedAgain(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	w := l.W
	g := newGateStore(w.cfg.Store)
	w.cfg.Store = g
	s := newSurface(t, w)
	s.settle()
	notes := filepath.Join(w.cfg.Root, filepath.FromSlash(demoagent.Notes))
	g.mu.Lock()
	g.fail[notes] = errors.New("disk on fire")
	g.mu.Unlock()
	if err := os.WriteFile(notes, []byte("# Notes from the agent\nmore notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.reviewDirty.Store(true)
	s.until("an item for the notes", func() bool { return !w.Busy() && w.Summary().Total >= 1 })
	s.until("the failed read shown", func() bool { s.frame(); return strings.Contains(w.CodeDump(), "disk on fire") })

	// the disk is fine again; the person loads the review again (cmd-R:
	// the review pane's reopen, R59a, now that the plain text is retired)
	g.mu.Lock()
	delete(g.fail, notes)
	g.mu.Unlock()
	before, _ := g.count(notes)
	inTime(t, "the reload", func() { w.Run(s.h, CmdReviewReload) })
	// Changed (plain text retired): the reload and the read run off the UI
	// goroutine; frames until they land (or 10s), not a fixed 20
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		s.frame()
		if r, _ := g.count(notes); r != before && !w.Busy() && strings.Contains(w.CodeDump(), "more notes") {
			break
		}
	}
	if r, _ := g.count(notes); r == before || !strings.Contains(w.CodeDump(), "more notes") {
		t.Fatalf("review loaded again: %d reads of the notes (was %d), shows:\n%s", r, before, w.CodeDump())
	}
}

// rev6-fl2-box: R59 "after that nothing moves the caret but the person".
// The person puts the caret on d.go's second line; the window then moves
// to a screen of another scale (a frame at Scale 1). List.Frame closes
// every editor on a scale change (shaped at the old scale); the focused
// item's editor is made again with its caret at the start: the caret goes
// from d.go:2 to d.go:1 with no input of the person's.
func TestZZRev6ScaleChangeDoesNotMoveThePersonsCaret(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c1\nc2\nc3\n", "d.go": "d1\nd2\nd3\n"})
	s.settle()
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-3", "d.go:1-3"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if err := w.MultibufferGoTo(s.h, "d2"); err != nil {
		t.Fatal(err)
	}
	s.settle()
	before := w.MultibufferCaret()
	if before != "d.go:2" {
		t.Fatalf("caret at %s after going to d2", before)
	}
	for i := 0; i < 4; i++ {
		w.Frame(s.h, port.FrameInfo{Now: time.Now(), Size: s.size, Scale: 1}, s.c, testShaper{W: 8})
	}
	if got := w.MultibufferCaret(); got != before {
		t.Fatalf("a frame at another scale moved the caret from %s to %s", before, got)
	}
}

// rev6-fl2-box: R59 "at open the multibuffer records the caret's target
// (first excerpt)". The multibuffer is opened again (an agent's open, no
// person input) with other entries while the first open's target is still
// loading: d.go is now the first excerpt and has the caret. When c.go, now
// the second excerpt, lands, the first open's target takes the caret: it
// leaves the first excerpt for the second one, the place no rule names
// (the comment "a second call keeps the caret where it is" does not hold).
func TestZZRev6ReopenWithOtherEntriesDoesNotSendTheCaretToTheOldTarget(t *testing.T) {
	w, g, s := gatedWorkspace(t, map[string]string{"a.go": "package a\n", "c.go": "c1\nc2\nc3\n", "d.go": "d1\nd2\nd3\n"})
	s.settle()
	c := w.cfg.Root + "/c.go"
	gate := g.gate(c)
	if err := w.OpenMultibuffer(s.h, []string{"c.go:1-3", "d.go:1-3"}); err != nil {
		t.Fatal(err)
	}
	s.until("d.go has the caret", func() bool { s.frame(); return w.MultibufferCaret() == "d.go:1" })
	if err := w.OpenMultibuffer(s.h, []string{"d.go:1-3", "c.go:1-3"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		s.frame()
	}
	if got := w.MultibufferCaret(); got != "d.go:1" {
		t.Fatalf("after opening again with d.go first the caret is at %s", got)
	}
	close(gate)
	s.settle()
	if got := w.MultibufferCaret(); got != "d.go:1" {
		t.Fatalf("c.go (the second excerpt now) landed and took the caret from the first excerpt: %s", got)
	}
}
