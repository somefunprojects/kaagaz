package reviewdoc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestHyd4OpenFileStoreSameWriterSpellings checks Claim (1): two stores opened
// on one marks.json by different spellings (symlink, case, NFC/NFD) after the
// folder exists share one writer, so the file ends with the last change.
func TestHyd4OpenFileStoreSameWriterSpellings(t *testing.T) {
	run := func(t *testing.T, pathA, pathB string) {
		t.Helper()
		a, err := OpenFileStore(pathA)
		if err != nil {
			t.Fatalf("OpenFileStore(%q): %v", pathA, err)
		}
		b, err := OpenFileStore(pathB)
		if err != nil {
			t.Fatalf("OpenFileStore(%q): %v", pathB, err)
		}
		if a.w != b.w {
			t.Fatalf("stores %q and %q do not share a writer", pathA, pathB)
		}

		// Hold a's first write in the hook while b queues a newer change for
		// the same ContentID; after release and flush, b's change must win.
		inWrite := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		t.Cleanup(func() {
			once.Do(func() { close(release) })
			storeWriteHook.Store(nil)
		})
		var hooked atomic.Bool
		h := func(p string) error {
			if !hooked.Swap(true) {
				close(inWrite)
				<-release
			}
			return nil
		}
		storeWriteHook.Store(&h)

		id := ContentID{0x4a}
		if err := a.Put(Mark{Scope: "s", Content: id, Title: "first"}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-inWrite:
		case <-time.After(5 * time.Second):
			t.Fatal("timeout waiting for first write to start")
		}

		if err := b.Put(Mark{Scope: "s", Content: id, Title: "last"}); err != nil {
			t.Fatal(err)
		}
		once.Do(func() { close(release) })

		if err := a.Flush(5 * time.Second); err != nil {
			t.Fatalf("a.Flush: %v", err)
		}
		if err := b.Flush(5 * time.Second); err != nil {
			t.Fatalf("b.Flush: %v", err)
		}

		all, err := (&FileStore{path: pathA}).read()
		if err != nil {
			t.Fatalf("read(%q): %v", pathA, err)
		}
		if len(all) != 1 || all[0].Title != "last" {
			t.Fatalf("file holds %+v, want single mark with Title \"last\"", all)
		}
	}

	t.Run("symlink", func(t *testing.T) {
		base := t.TempDir()
		realDir := filepath.Join(base, "real")
		if err := os.Mkdir(realDir, 0o700); err != nil {
			t.Fatal(err)
		}
		linkDir := filepath.Join(base, "link")
		if err := os.Symlink(realDir, linkDir); err != nil {
			t.Fatal(err)
		}
		run(t, filepath.Join(realDir, "marks.json"), filepath.Join(linkDir, "marks.json"))
	})

	t.Run("case", func(t *testing.T) {
		base := t.TempDir()
		upper := filepath.Join(base, "Cafe")
		lower := filepath.Join(base, "cafe")
		if err := os.Mkdir(upper, 0o700); err != nil {
			t.Fatal(err)
		}
		i1, err1 := os.Stat(upper)
		i2, err2 := os.Stat(lower)
		if err1 != nil || err2 != nil || !os.SameFile(i1, i2) {
			t.Skip("filesystem is case-sensitive")
		}
		run(t, filepath.Join(upper, "marks.json"), filepath.Join(lower, "marks.json"))
	})

	t.Run("nfc_nfd", func(t *testing.T) {
		base := t.TempDir()
		nfc := filepath.Join(base, "caf\u00e9")
		nfd := filepath.Join(base, "cafe\u0301")
		if err := os.Mkdir(nfc, 0o700); err != nil {
			t.Fatal(err)
		}
		i1, err1 := os.Stat(nfc)
		i2, err2 := os.Stat(nfd)
		if err1 != nil || err2 != nil || !os.SameFile(i1, i2) {
			t.Skip("filesystem does not fold NFC/NFD")
		}
		run(t, filepath.Join(nfc, "marks.json"), filepath.Join(nfd, "marks.json"))
	})
}

// TestHyd4StressPutFlushCloseRace checks Claim (3): no deadlock or lost write
// among concurrent Put, PutAll, Delete, Flush (including short/bounded Flush),
// Marks, Failure, OnFailure, and OpenFileStore under -race.
func TestHyd4StressPutFlushCloseRace(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}

	paths := []string{
		filepath.Join(realDir, "marks.json"),
		filepath.Join(linkDir, "marks.json"),
	}

	const workers = 12
	const iters = 40
	var wg sync.WaitGroup
	errs := make(chan error, workers*4)

	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := OpenFileStore(paths[w%len(paths)])
			if err != nil {
				errs <- fmt.Errorf("worker %d OpenFileStore: %w", w, err)
				return
			}
			stop := st.OnFailure(func() {})
			defer stop()

			for i := 0; i < iters; i++ {
				keepID := ContentID{0x10, byte(w), byte(i)}
				if err := st.Put(Mark{Scope: "s", Content: keepID, Title: fmt.Sprintf("w%d-%d", w, i)}); err != nil {
					errs <- err
					return
				}
				tempID := ContentID{0x20, byte(w), byte(i)}
				if err := st.PutAll([]Mark{{Scope: "s", Content: tempID, Title: "tmp"}}); err != nil {
					errs <- err
					return
				}
				if err := st.Delete("s", tempID); err != nil {
					errs <- err
					return
				}
				if i%5 == 0 {
					if _, err := st.Marks("s"); err != nil {
						errs <- err
						return
					}
				}
				if i%7 == 0 {
					if err := st.Flush(2 * time.Millisecond); err != nil && !errors.Is(err, ErrMarksNotWritten) {
						errs <- err
						return
					}
				}
				_ = st.Failure()
			}
			// Bounded close-style flush.
			if err := st.Flush(50 * time.Millisecond); err != nil && !errors.Is(err, ErrMarksNotWritten) {
				errs <- err
				return
			}
		}()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("deadlock: stress workers did not finish")
	}
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	final, err := OpenFileStore(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := final.Flush(10 * time.Second); err != nil {
		t.Fatalf("final.Flush: %v", err)
	}
	got, err := final.Marks("s")
	if err != nil {
		t.Fatalf("final.Marks: %v", err)
	}
	seen := make(map[ContentID]bool, len(got))
	for _, m := range got {
		seen[m.Content] = true
	}
	for w := 0; w < workers; w++ {
		for i := 0; i < iters; i++ {
			keepID := ContentID{0x10, byte(w), byte(i)}
			if !seen[keepID] {
				t.Fatalf("lost write for worker %d iter %d", w, i)
			}
			tempID := ContentID{0x20, byte(w), byte(i)}
			if seen[tempID] {
				t.Fatalf("deleted mark still present for worker %d iter %d", w, i)
			}
		}
	}
}
