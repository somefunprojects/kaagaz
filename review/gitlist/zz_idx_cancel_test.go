package gitlist

import (
	"context"
	"os"
	"testing"
)

// withPrivateIndex never checks ctx.Err() before opening and copying .git/index.
// On an already-cancelled context when .git/index is unreadable, List returns
// Failed ("the copy of the index failed") instead of Timeout ("cancelled").
func TestZZIdxCancelledContextBeforeIndexCopy(t *testing.T) {
	dir, index := touchedRepo(t, 5)
	l, err := New(context.Background(), dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	if err := os.Chmod(index, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(index, 0o644) })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = l.List(ctx, "")
	if KindOf(err) != Timeout {
		t.Fatalf("cancelled ctx returned %v (kind %v), want Timeout", err, KindOf(err))
	}
}
