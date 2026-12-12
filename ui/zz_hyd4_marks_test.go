package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

type stuckBehindStore struct {
	*reviewdoc.MemStore
}

func (s *stuckBehindStore) Flush(wait time.Duration) error {
	return fmt.Errorf("%w: 1 changes not in marks.json after %v: stuck", reviewdoc.ErrMarksNotWritten, wait)
}

func (s *stuckBehindStore) Failure() error          { return nil }
func (s *stuckBehindStore) OnFailure(func()) func() { return func() {} }

// TestHyd4LoopCloseReportsErrMarksNotWritten checks Claim (4): Loop.Close
// returns within its bound with a stuck marks write and reports
// ErrMarksNotWritten (errors.Is).
func TestHyd4LoopCloseReportsErrMarksNotWritten(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	stateDir := filepath.Join(dir, "state")
	if _, err := NewScratchWorkspace(root, ScratchFiles("")); err != nil {
		t.Fatal(err)
	}

	l, err := OpenLoop(LoopOptions{
		Root: root, StateDir: stateDir,
		Open: Sample, Font: testFont(), ManualAgent: true, Strict: true,
		Marks: &stuckBehindStore{MemStore: reviewdoc.NewMemStore()},
	})
	if err != nil {
		t.Fatal(err)
	}

	t0 := time.Now()
	cerr := l.Close()
	if el := time.Since(t0); el > reviewdoc.FlushWait+500*time.Millisecond {
		t.Fatalf("Loop.Close took %v, want <= %v", el, reviewdoc.FlushWait+500*time.Millisecond)
	}
	if !errors.Is(cerr, reviewdoc.ErrMarksNotWritten) {
		t.Fatalf("Loop.Close() = %v, want errors.Is(err, reviewdoc.ErrMarksNotWritten)", cerr)
	}
}
