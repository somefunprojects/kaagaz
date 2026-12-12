package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/somefunprojects/kaagaz/index/internal/fixture"
)

// TestZZReviewSearch2SnapshotImmutable: a Snapshot is documented as an
// immutable view, and queries read it with no lock. But Refresh stores the
// snapshot's own content map as the workspace's working map and the next
// Refresh writes new blobs into it: the old snapshot changes under its
// readers (a data race on a map: "concurrent map read and map write" is a
// fatal error, not a panic). Deterministic part: the old snapshot's content
// must not grow.
func TestZZReviewSearch2SnapshotImmutable(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"a.txt": "one\n"})
	fixture.Age(t, root)
	w, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	s1, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	before := len(s1.content)
	files := map[string]string{}
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("n%02d.txt", i)] = fmt.Sprintf("new %d\n", i)
	}
	fixture.Write(t, root, files)
	if _, err := w.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := len(s1.content); after != before {
		t.Errorf("the first snapshot's content map grew from %d to %d blobs during a later Refresh: the snapshot is shared, not immutable", before, after)
	}
}

// TestZZReviewSearch2SnapshotReadDuringRefresh: the same, as the app hits
// it: a query reads the old snapshot while a refresh runs. Fails under
// -race (the house rule runs tests with -race).
func TestZZReviewSearch2SnapshotReadDuringRefresh(t *testing.T) {
	root := filepath.Join(t.TempDir(), "r")
	fixture.MainRepo(t, root)
	fixture.Write(t, root, map[string]string{"a.txt": "one\n"})
	fixture.Age(t, root)
	w, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	s1, err := w.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for i := 0; i < 50; i++ {
		files[fmt.Sprintf("n%02d.txt", i)] = fmt.Sprintf("new %d\n", i)
	}
	fixture.Write(t, root, files)
	start := make(chan struct{})
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for n := 0; ; n++ {
			if _, ok := s1.Content("a.txt"); !ok {
				t.Error("a.txt gone from the old snapshot")
				return
			}
			select {
			case <-done:
				if n > 0 {
					return
				}
			default:
			}
		}
	}()
	close(start)
	if _, err := w.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(done)
	wg.Wait()
}
