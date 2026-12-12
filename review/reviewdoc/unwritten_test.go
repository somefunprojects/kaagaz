package reviewdoc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Unwritten is a look: with a failed write's changes queued it says so and
// starts no write (embed's marksFate at Done), unlike Flush.
func TestUnwrittenStartsNoWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marks.json")
	fail := func(string) error { return errors.New("disk full") }
	storeWriteHook.Store(&fail)
	defer storeWriteHook.Store(nil)
	s := NewFileStore(path)
	if err := s.Put(Mark{Scope: "s", Content: ContentID{1}, Title: "m"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.w.mu.Lock()
		stopped := !s.w.running && s.w.failed != nil
		s.w.mu.Unlock()
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("premise: the failing write never stopped the writer")
		}
		time.Sleep(5 * time.Millisecond)
	}
	storeWriteHook.Store(nil) // the disk is healthy again: a write started now would land
	s.w.mu.Lock()
	starts := s.w.starts
	s.w.mu.Unlock()
	if err := s.Unwritten(); !errors.Is(err, ErrMarksNotWritten) {
		t.Fatalf("Unwritten = %v, want ErrMarksNotWritten", err)
	}
	time.Sleep(100 * time.Millisecond)
	s.w.mu.Lock()
	running, now := s.w.running, s.w.starts
	s.w.mu.Unlock()
	if running || now != starts {
		t.Fatalf("Unwritten started a write (running %v, starts %d -> %d)", running, starts, now)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("marks.json written after a look")
	}
	if err := s.Flush(5 * time.Second); err != nil { // Flush does start one
		t.Fatal(err)
	}
}
