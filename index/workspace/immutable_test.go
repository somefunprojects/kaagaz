package workspace

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
)

// TestOldSnapshotsStableDuringRefreshes: run with -race. Readers walk every
// snapshot taken so far (paths, content, Fence) while refreshes write new
// files, rewrite and delete old ones; each snapshot keeps exactly the
// files and bytes it had when it was returned.
func TestOldSnapshotsStableDuringRefreshes(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"a.txt": "one\n", "d/b.txt": "two\n"})
	w, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	type frozen struct {
		s     *Snapshot
		bytes map[string][]byte
	}
	freeze := func(s *Snapshot) frozen {
		f := frozen{s, map[string][]byte{}}
		for _, p := range s.Paths() {
			c, _ := s.Content(p)
			f.bytes[p] = bytes.Clone(c)
		}
		return f
	}
	s, err := w.Refresh(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	snaps := []frozen{freeze(s)}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				mu.Lock()
				all := append([]frozen(nil), snaps...)
				mu.Unlock()
				for _, f := range all {
					if len(f.s.Files) != len(f.bytes) {
						t.Errorf("snapshot changed its file count")
						return
					}
					for p, want := range f.bytes {
						if got, ok := f.s.Content(p); !ok || !bytes.Equal(got, want) {
							t.Errorf("%s changed in an old snapshot", p)
							return
						}
					}
					if fe, err := f.s.Fence(); err == nil {
						fe.Inside("d/b.txt")
						fe.Close()
					}
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		fixture.Write(t, root, map[string]string{
			fmt.Sprintf("n%02d.txt", i): fmt.Sprintf("new %d\n", i),
			"a.txt":                     fmt.Sprintf("a rewritten %d\n", i),
		})
		if i%3 == 0 {
			os.Remove(filepath.Join(root, fmt.Sprintf("n%02d.txt", i/2)))
		}
		s, err := w.Refresh(ctx)
		if err != nil {
			t.Fatal(err)
		}
		f := freeze(s)
		mu.Lock()
		snaps = append(snaps, f)
		mu.Unlock()
	}
	close(stop)
	wg.Wait()
}
