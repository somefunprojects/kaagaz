package embed

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// Review text with Options.Store (non-local host store) before any file is open
// should match Control.Show(ShowReview, AsText: true) and never read local disk.
func TestZZHydNoOpenReviewTextWithHostStore(t *testing.T) {
	root := localRoot(t)
	gitInit(t, root)
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package a\n\nvar UncommittedOnDisk = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := newMemStore(map[string]string{
		filepath.Join(root, "a.go"): sample,
	})
	r, l := serveNoFile(t, Options{Root: root, Store: st})
	c, err := dial(t, l, "ws-1", kgzWait)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
	defer cancel()
	early, earlyErr := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	r.open("a.go", Lines{})
	late, lateErr := c.Show(ctx, wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
	if earlyErr != nil || lateErr != nil || early.Text != late.Text {
		t.Fatalf("review text with Options.Store:\n  before = (%q, %v)\n  after  = (%q, %v)", early.Text, earlyErr, late.Text, lateErr)
	}
}
