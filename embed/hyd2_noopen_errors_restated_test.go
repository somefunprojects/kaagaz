package embed

// Restated by the manager (Claude Opus 5.5, 2026-12-05) from zz_hyd2_noopen_errors_test.go
// (removed: it called embed's reviewTextEarly, deleted when the no-file review text moved to
// the workspace's one pipeline). Every test is unchanged except
// TestZZHyd2NoOpenReviewTextEarlyAfterClose, which now asks through Editor.Show (the same
// path kgz takes) for the same promise: after Close, ErrClosed.

import (
	"context"
	"errors"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

func TestZZHyd2NoOpenFilesInvalidDo(t *testing.T) {
	root := localRoot(t)
	_, l1 := serveNoFile(t, Options{Root: root})
	c1, err := dial(t, l1, "ws-1", kgzWait)
	if err != nil {
		t.Fatal(err)
	}
	r2, l2 := serveNoFile(t, Options{Root: root})
	c2, err := dial(t, l2, "ws-1", kgzWait)
	if err != nil {
		t.Fatal(err)
	}
	r2.open("a.go", Lines{})

	ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
	defer cancel()
	_, earlyErr := c1.Files(ctx, wire.FilesRequest{Do: "bogus"})
	_, lateErr := c2.Files(ctx, wire.FilesRequest{Do: "bogus"})
	if !errors.Is(earlyErr, wire.ErrBadRequest) || !errors.Is(lateErr, wire.ErrBadRequest) {
		t.Fatalf("Files(Do=bogus): before = %v, after = %v (want both ErrBadRequest)", earlyErr, lateErr)
	}
}

func TestZZHyd2NoOpenShowUnknownKindDisplaySafe(t *testing.T) {
	root := localRoot(t)
	_, l1 := serveNoFile(t, Options{Root: root})
	c1, err := dial(t, l1, "ws-1", kgzWait)
	if err != nil {
		t.Fatal(err)
	}
	r2, l2 := serveNoFile(t, Options{Root: root})
	c2, err := dial(t, l2, "ws-1", kgzWait)
	if err != nil {
		t.Fatal(err)
	}
	r2.open("a.go", Lines{})

	ctx, cancel := context.WithTimeout(context.Background(), kgzWait)
	defer cancel()
	badKind := wire.ShowKind("bad\x1b[31mkind")
	_, earlyErr := c1.Show(ctx, wire.ShowRequest{Kind: badKind})
	_, lateErr := c2.Show(ctx, wire.ShowRequest{Kind: badKind})
	if earlyErr == nil || lateErr == nil || earlyErr.Error() != lateErr.Error() {
		t.Fatalf("Show(badKind) mismatch:\n  before = %v\n  after  = %v", earlyErr, lateErr)
	}
}

func TestZZHyd2NoOpenReviewTextEarlyAfterClose(t *testing.T) {
	root := localRoot(t)
	gitInit(t, root)
	r := newRig(t, Options{Root: root})
	waitFor(t, "ready", func() bool {
		select {
		case <-r.ed.ready:
			return true
		default:
			return false
		}
	})
	closeOK(t, r.ed)
	for range 20 {
		_, err := r.ed.Show(context.Background(), wire.ShowRequest{Kind: wire.ShowReview, AsText: true})
		if !errors.Is(err, wire.ErrClosed) {
			t.Fatalf("review text (no file) after Close returned err = %v, want ErrClosed", err)
		}
	}
}
