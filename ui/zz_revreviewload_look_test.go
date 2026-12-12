package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
)

// rev-reviewload (R61, ui/DECISIONS "stays until a load with another
// ledger is let in"): the notice is withdrawn only by cmd-R's load. Here
// an agent's temporary file appears, the person's return to the pane finds
// it and the notice shows; the file goes away, the person's next return
// looks again and the clean look puts "proved complete" back without any
// reload, although the person was told "ctrl-alt-L reloads".
func TestZZRevReviewLoadNoticeStaysUntilReload(t *testing.T) {
	l, _ := newLoop(t)
	defer l.Close()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	w := l.W
	if cov, _ := w.Coverage(); strings.Contains(cov, claim.ChangedShort) {
		t.Fatalf("before: %q", cov)
	}
	tmp := filepath.Join(w.cfg.Root, ".agent-tmp")
	if err := os.WriteFile(tmp, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Chord('R', port.ModAlt) // the review pane gets the keys: a look
	s.settle()
	if cov, _ := w.Coverage(); !strings.Contains(cov, claim.ChangedSinceLoaded) {
		t.Fatalf("a file added, then a look: coverage %q", cov)
	}
	if err := os.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	d.Chord('\\', port.ModAlt)
	d.Chord('R', port.ModAlt) // another return to the pane: another look, no reload
	s.settle()
	if cov, _ := w.Coverage(); !strings.Contains(cov, claim.ChangedSinceLoaded) {
		t.Fatalf("no cmd-R since the notice, and the notice is gone: coverage %q", cov)
	}
}

// rev-reviewload: a look runs under its own 60-second context, which Close
// does not cancel, and Close waits for every spawned goroutine (w.bg). A
// look on a slow or big tree (one that honours its context, as Moved does)
// holds the window's close until its own clock runs out.
func TestZZRevReviewLoadCloseCancelsLook(t *testing.T) {
	l, _ := newLoop(t)
	closed := false
	defer func() {
		if !closed {
			l.Close()
		}
	}()
	s := newSurface(t, l.W)
	d := s.driver()
	s.settle()
	started := make(chan struct{}, 8)
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	defer free()
	reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) {
		started <- struct{}{}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release: // the test's own way out once it has failed
			return "", context.Canceled
		}
	}
	defer func() {
		reviewMoved = func(ctx context.Context, cs *changeset.ChangeSet) (string, error) { return cs.Moved(ctx) }
	}()
	d.Chord('R', port.ModAlt)
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the review pane got the keys and no look started")
	}
	done := make(chan struct{})
	go func() {
		l.Close()
		close(done)
	}()
	closed = true
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("Close did not return while a look was under way: the look's context is not the workspace's")
		free()
		<-done
	}
}
