package embed

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// Finding (BIG): Close finishes at CloseWait while finish() is still waiting
// on an earlier step (e.g. a hung Deliver in ws.Close) and marks failed to
// write (corrupt marks.json; session.json still writes fine). The CloseWait
// goroutine closes Done without reporting unsaved marks, so ed.Err() at Done
// is nil instead of wrapping ErrMarksNotWritten.
func TestZZNeonCloseEndingAtCloseWaitIsSilentAboutUnsavedMarks(t *testing.T) {
	root, dir := stateRoot(t)
	block := make(chan struct{})
	defer close(block)
	entered := make(chan struct{}, 1)
	r := newRig(t, Options{Root: root, StateDir: dir, CloseWait: 200 * time.Millisecond})
	r.h.answer = func(int, Batch) (Reach, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-block // agent not listening; ws.Close waits past CloseWait
		return HandedOver, nil
	}
	r.open("a.go", Lines{})
	r.comment("a.go", Lines{From: 4, To: 4}, "why")
	if err := r.ed.Send(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Deliver never called")
	}

	// Corrupt marks.json on disk so the background marks write fails while
	// session.json in StateDir stays writable.
	marksPath := filepath.Join(dir, "marks.json")
	if err := os.WriteFile(marksPath, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	mk := reviewdoc.Mark{Scope: "s", Content: reviewdoc.ContentID{0x42}, At: time.Now().UTC()}
	if err := r.ed.marks.Put(mk); err != nil {
		t.Fatal(err)
	}
	// Let the background write fail before Close.
	if b, ok := r.ed.marks.(reviewdoc.Behind); ok {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if err := b.Flush(50 * time.Millisecond); err != nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	if err := r.ed.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	<-r.ed.Done()
	if err := r.ed.Err(); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("marks failed to write to marks.json and Close ended at CloseWait, yet Err() at Done = %v (want ErrMarksNotWritten)", err)
	}
}
