package reviewdoc

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Promise broken: FileStore doc ("Each operation reads the file") and P2/P4
// (a store failure is an error, never a hang). FileStore.read uses
// os.ReadFile on whatever is at the path: a FIFO (or a symlink to one, or
// to /dev/zero) blocks Marks, and so Open/Session.Mark, forever, holding the
// store mutex. Whoever can write next to the store hangs the review.
// Repro: mkfifo marks.json; NewFileStore(it).Marks("s") never returns.
func TestReview2_FileStoreHangsOnAFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marks.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	s := NewFileStore(path)
	done := make(chan error, 1)
	go func() {
		_, err := s.Marks("scope")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a FIFO at the store path was read as an empty store")
		}
	case <-time.After(2 * time.Second):
		t.Error("FileStore.Marks on a FIFO did not return in 2 s (os.ReadFile blocks on open)")
		// Unblock the reader so the goroutine ends: open the write side
		// and close it at once (EOF).
		if w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			w.Close()
		}
		<-done
	}
}
