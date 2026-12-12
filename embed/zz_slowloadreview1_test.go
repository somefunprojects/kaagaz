package embed

// Adversarial review 1 of the slow-load change (bd89ce2). Each test fails
// only because of a defect; see the comment on each.

import (
	"context"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// gatedReadStore is a memStore whose Read of one file waits for release.
type gatedReadStore struct {
	*memStore
	slow    string
	release chan struct{}
}

func (s *gatedReadStore) Read(ctx context.Context, name string) ([]byte, filestore.Identity, error) {
	if name == s.slow {
		select {
		case <-s.release:
		case <-ctx.Done():
			return nil, filestore.Identity{}, ctx.Err()
		}
	}
	return s.memStore.Read(ctx, name)
}

// MEDIUM. Editor.Open is Load (off the UI goroutine) then ws.Open of the
// loaded tab, which never goes through the workspace's "one open the pane
// waits for": nothing supersedes it. The host opens b.go (slow) and then
// c.go (the person clicked another file in the tree); c.go is shown, the
// person starts reading it, and when b.go's read lands the pane jumps back
// to b.go. The last Open must win; b.go's read should be dropped (or at
// least not shown).
func TestZZSlowLoadReview1OlderOpenDoesNotLandOverANewerOne(t *testing.T) {
	st := &gatedReadStore{
		memStore: newMemStore(map[string]string{"/mem/ws/a.go": sample, "/mem/ws/b.go": "package b\n", "/mem/ws/c.go": "package c\n"}),
		slow:     "/mem/ws/b.go", release: make(chan struct{}),
	}
	r := newRig(t, Options{Root: "/mem/ws", Store: st})
	r.open("a.go", Lines{})
	if err := r.ed.Open("b.go", Lines{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // b.go's read is under way
	r.open("c.go", Lines{})
	if f := r.shown(); f != "c.go" {
		t.Fatalf("shown %q after opening c.go", f)
	}
	close(st.release)
	time.Sleep(200 * time.Millisecond) // b.go's read lands
	if f := r.shown(); f != "c.go" {
		t.Fatalf("the older Open of b.go landed over the newer Open of c.go: shown %q", f)
	}
}

// shown is the file pane's file, read on the UI goroutine.
func (r *rig) shown() string {
	var s string
	r.sf.on(func(port.Client, port.Host) { s = r.ed.cl.ws.Load().Summary().File })
	return s
}
