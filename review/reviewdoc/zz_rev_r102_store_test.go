package reviewdoc

// Amended by Stage 0 (write-behind FileStore): the test asked that the
// guard see the read; the read no longer happens on the UI thread, so it
// now asks that the mark make no file system call there at all.
//
// Review of R102 (c3fec636): the one known exception is the write of
// marks.json when the person marks (diskguard.Allow around
// FileStore.writeFile). A mark is FileStore.PutAll, which first reads the
// whole store (read: gitobj.ReadRegular) on the same goroutine, the host's
// UI thread, outside the Allow. ReadRegular does its open and read on a
// goroutine of its own (gitobj.GuardValue) while the caller waits for it,
// up to gitobj.IOTimeout: the UI thread waits on the disk, and the guard,
// which looks at the goroutine that makes the call, sees nothing. The same
// holds for every GuardValue and ReadRegular call a marked goroutine
// makes.

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/diskguard"
)

func TestZZRevR102MarkReadsTheStoreOnUIThreadUnseen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marks.json")
	s := NewFileStore(path)
	first := Mark{Scope: "base", Content: ContentID{1}, Title: "one", At: time.Unix(1, 0).UTC()}
	if err := s.Put(first); err != nil { // off the UI thread: the store exists
		t.Fatal(err)
	}
	diskguard.Arm(nil)
	diskguard.Take()
	done := diskguard.UI("Event") // the mark key's Event, as ui marks it
	err := s.Put(Mark{Scope: "base", Content: ContentID{2}, Title: "two", At: time.Unix(2, 0).UTC()})
	done()
	hits := diskguard.Take()
	if err != nil {
		t.Fatal(err)
	}
	ms, err := s.Marks("base")
	if err != nil || len(ms) != 2 {
		t.Fatalf("premise: the store holds %d marks (%v), want 2: the mark read the store first", len(ms), err)
	}
	// Stage 0 (write-behind store): the mark touches no disk on the UI
	// thread at all, allowed or not; the writer reads and writes the file
	// on its own goroutine.
	for _, h := range hits {
		if h.Path == path || filepath.Dir(h.Path) == filepath.Dir(path) {
			t.Fatalf("a mark on the UI thread made a file system call (%s %s, allowed %v): hits %+v", h.Op, h.Path, h.Allowed, hits)
		}
	}
	if err := s.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
}
