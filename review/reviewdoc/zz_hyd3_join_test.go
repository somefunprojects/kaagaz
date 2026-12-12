package reviewdoc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Claim 1 & 3: two unresolved stores A and B concurrently resolving while
// symlinks alternate between A->B and B->A, plus bounded Flush during join.
func TestHyd3JoinLockOrderDeadlock(t *testing.T) {
	for iter := 0; iter < 15; iter++ {
		base := canonTemp(t)
		dirA := filepath.Join(base, "dirA")
		dirB := filepath.Join(base, "dirB")

		a := flushed(t, NewFileStore(filepath.Join(dirA, "marks.json")))
		b := flushed(t, NewFileStore(filepath.Join(dirB, "marks.json")))

		var stop atomic.Bool
		var wg sync.WaitGroup

		// Goroutine flipping dirA/dirB between real dir and symlink to the other.
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40 && !stop.Load(); i++ {
				_ = os.RemoveAll(dirA)
				_ = os.RemoveAll(dirB)
				if i%2 == 0 {
					_ = os.Mkdir(dirB, 0o700)
					_ = os.Symlink(dirB, dirA)
				} else {
					_ = os.Mkdir(dirA, 0o700)
					_ = os.Symlink(dirA, dirB)
				}
				runtime.Gosched()
			}
		}()

		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				st := a
				if id%2 == 1 {
					st = b
				}
				for i := 0; i < 30 && !stop.Load(); i++ {
					_ = st.Put(Mark{Scope: "s", Content: ContentID{byte(id + 1)}, Title: fmt.Sprint(i)})
					err := st.Flush(5 * time.Millisecond)
					if err != nil && !errors.Is(err, ErrMarksNotWritten) {
						// Ignore transient fs errors from directory swaps.
						_ = err
					}
					runtime.Gosched()
				}
			}(g)
		}

		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			stop.Store(true)
			t.Fatalf("iter %d: deadlock between two stores joining each other's targets", iter)
		}
	}
}
